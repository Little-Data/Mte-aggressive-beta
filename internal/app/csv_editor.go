package app

import (
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mte/internal/csvdoc"
	"mte/internal/loc"
)

const (
	maxCSVEditorBytes     = 32 << 20
	csvMinColWidth        = float32(56)
	csvMaxColWidth        = float32(460)
	csvDefaultColWidth    = float32(120)
	csvCellPadX           = float32(10)
	csvMinGutterWidth     = float32(44)
	csvColResizeHitRadius = float32(5)
	csvWidthSampleRows    = 5000
	csvDefaultFontSize    = float32(13)
)

// Rainbow column colors: tuned for crisp readability in both light and dark themes
// and matching the classic Rainbow CSV / Edit CSV palette.
var csvRainbowColors = [...]s.Color{
	s.LightDark(s.RGB(192, 57, 43), s.RGB(224, 108, 117)),  // coral / salmon red
	s.LightDark(s.RGB(28, 125, 73), s.RGB(126, 198, 153)),  // fresh green
	s.LightDark(s.RGB(155, 59, 102), s.RGB(229, 163, 179)), // rose pink
	s.LightDark(s.RGB(154, 103, 0), s.RGB(229, 192, 123)),  // amber / yellow
	s.LightDark(s.RGB(14, 116, 144), s.RGB(102, 194, 214)), // cyan / sky
	s.LightDark(s.RGB(124, 58, 237), s.RGB(198, 120, 221)), // violet / purple
	s.LightDark(s.RGB(194, 65, 12), s.RGB(209, 154, 102)),  // warm orange
	s.LightDark(s.RGB(29, 78, 216), s.RGB(97, 175, 239)),   // blue
}

var (
	csvHeaderBG        = s.LightDark(s.RGBA(0, 0, 0, 0.035), s.RGBA(255, 255, 255, 0.035))
	csvGutterBG        = s.LightDark(s.RGBA(0, 0, 0, 0.025), s.RGBA(255, 255, 255, 0.02))
	csvGridLineColor   = s.LightDark(s.RGBA(0, 0, 0, 0.12), s.RGBA(255, 255, 255, 0.12))
	csvHeaderLineColor = s.LightDark(s.RGBA(0, 0, 0, 0.20), s.RGBA(255, 255, 255, 0.20))
	csvHeaderSelBG     = s.LightDark(s.RGBA(37, 99, 235, 0.16), s.RGBA(96, 165, 250, 0.20))
	csvCellSelBG       = s.LightDark(s.RGBA(37, 99, 235, 0.11), s.RGBA(96, 165, 250, 0.14))
	csvCellSelBlurBG   = s.LightDark(s.RGBA(0, 0, 0, 0.06), s.RGBA(255, 255, 255, 0.07))
	csvActiveBorder    = s.LightDark(s.RGB(37, 99, 235), s.RGB(240, 173, 78))
)

func isCSVPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".csv")
}

func csvColumnColor(col int) s.Color {
	return csvRainbowColors[col%len(csvRainbowColors)]
}

type csvSelMode uint8

const (
	csvSelNone csvSelMode = iota
	csvSelCell
	csvSelRow
	csvSelCol
	csvSelAll
)

type csvHitKind uint8

const (
	csvHitEmpty csvHitKind = iota
	csvHitCorner
	csvHitColHeader
	csvHitColResize
	csvHitRowHeader
	csvHitCell
	csvHitVScroll
	csvHitHScroll
)

type csvHit struct {
	kind csvHitKind
	row  int
	col  int
}

type csvDragKind uint8

const (
	csvDragNone csvDragKind = iota
	csvDragCell
	csvDragRow
	csvDragCol
	csvDragResizeCol
	csvDragVScroll
	csvDragHScroll
)

type csvEditTarget struct {
	active   bool
	row, col int
	rect     ui.Rect
	fg       s.Color
	bold     bool
	centered bool
}

type csvEditorState struct {
	doc *document

	table         *csvdoc.Table
	parsedVersion uint64
	parsedSet     bool

	scrollX, scrollY float32
	viewW, viewH     float32
	fontSize         float32
	charWidth        float32
	charMeasuredFont float32

	colWidths    []float32
	colOffsets   []float32
	manualWidths map[int]float32
	gutterW      float32
	headerH      float32
	rowH         float32

	selMode   csvSelMode
	anchorRow int
	anchorCol int
	focusRow  int
	focusCol  int
	focused   bool

	dragKind         csvDragKind
	resizeCol        int
	resizeStartX     float32
	resizeStartW     float32
	scrollGrabOffset float32
	hoverVScroll     bool
	hoverHScroll     bool

	menuTarget csvHit

	rev       *ui.Signal[uint64]
	editing   *ui.Signal[csvEditTarget]
	editDraft *ui.Signal[string]
	gridEl    ui.Element
}

func newCSVEditorState(d *document) *csvEditorState {
	st := &csvEditorState{
		doc:          d,
		fontSize:     csvDefaultFontSize,
		charWidth:    csvDefaultFontSize * 0.62,
		manualWidths: make(map[int]float32),
		rev:          ui.NewSignal[uint64](0),
		editing:      ui.NewSignal(csvEditTarget{}),
		editDraft:    ui.NewSignal(""),
	}
	st.updateMetrics()
	st.syncFromBuffer()
	return st
}

func (st *csvEditorState) cloneFor(d *document) *csvEditorState {
	next := newCSVEditorState(d)
	if st != nil {
		next.scrollX, next.scrollY = st.scrollX, st.scrollY
		next.fontSize = st.fontSize
		next.charWidth = st.charWidth
		next.charMeasuredFont = st.charMeasuredFont
		for k, v := range st.manualWidths {
			next.manualWidths[k] = v
		}
		next.updateMetrics()
		next.recomputeWidths()
	}
	return next
}

func (d *document) ensureCSV() *csvEditorState {
	if d == nil {
		return nil
	}
	if d.csv == nil {
		d.csv = newCSVEditorState(d)
	}
	return d.csv
}

func (st *csvEditorState) focus() bool {
	if st == nil || !st.gridEl.Valid() {
		return false
	}
	st.gridEl.Focus()
	return true
}

func (st *csvEditorState) bump() {
	if st == nil || st.rev == nil {
		return
	}
	st.rev.Set(st.rev.Peek() + 1)
}

func (st *csvEditorState) setFontSize(size float32) {
	if size < 10 {
		size = 10
	} else if size > 32 {
		size = 32
	}
	if st.fontSize == size {
		return
	}
	st.fontSize = size
	st.charWidth = size * 0.62
	st.charMeasuredFont = 0
	st.updateMetrics()
	st.recomputeWidths()
	st.clampScroll()
	st.syncEditingRect()
	st.bump()
}

func (st *csvEditorState) hasPhantomRow() bool {
	return st.table != nil && (st.doc == nil || st.doc.edit == nil || !st.doc.edit.ReadOnly)
}

func (st *csvEditorState) isPhantomRow(row int) bool {
	return st.hasPhantomRow() && row == st.table.RowCount()
}

func (st *csvEditorState) displayRowCount() int {
	if st.table == nil {
		return 0
	}
	n := st.table.RowCount()
	if st.hasPhantomRow() {
		n++
	}
	return n
}

func (st *csvEditorState) displayDataRowCount() int {
	if st.table == nil {
		return 0
	}
	n := st.table.DataRowCount()
	if st.hasPhantomRow() {
		n++
	}
	return n
}

func (st *csvEditorState) updateMetrics() {
	st.headerH = max(28, float32(math.Round(float64(st.fontSize)*2.15)))
	st.rowH = max(24, float32(math.Round(float64(st.fontSize)*1.85)))
	rows := max(1, st.displayDataRowCount())
	digits := len(strconv.Itoa(rows))
	st.gutterW = max(csvMinGutterWidth, float32(digits)*st.charWidth+22)
}

func (st *csvEditorState) syncFromBuffer() {
	if st == nil || st.doc == nil || st.doc.edit == nil || st.doc.edit.Buffer == nil {
		return
	}
	buf := st.doc.edit.Buffer
	ver := buf.Version()
	if st.parsedSet && st.parsedVersion == ver && st.table != nil {
		return
	}
	st.table = csvdoc.Parse(buf.String())
	st.parsedVersion = ver
	st.parsedSet = true
	st.updateMetrics()
	st.recomputeWidths()
	st.clampSelection()
	st.clampScroll()
	if st.editing.Peek().active {
		st.cancelEdit(false)
	}
	st.bump()
}

func (st *csvEditorState) recomputeWidths() {
	if st.table == nil || st.table.Cols == 0 {
		st.colWidths = nil
		st.colOffsets = []float32{0}
		return
	}
	sample := st.table.ColumnDisplayWidths(csvWidthSampleRows)
	widths := make([]float32, st.table.Cols)
	for c := 0; c < st.table.Cols; c++ {
		if mw, ok := st.manualWidths[c]; ok && mw >= csvMinColWidth {
			widths[c] = mw
			continue
		}
		widths[c] = st.widthForDisplayChars(sample[c])
	}
	st.colWidths = widths
	st.rebuildOffsets()
}

func (st *csvEditorState) widthForDisplayChars(chars int) float32 {
	if chars <= 0 {
		return csvDefaultColWidth
	}
	w := float32(chars)*st.charWidth + csvCellPadX*2 + 6
	if w < csvMinColWidth {
		return csvMinColWidth
	}
	if w > csvMaxColWidth {
		return csvMaxColWidth
	}
	return float32(math.Ceil(float64(w)))
}

func (st *csvEditorState) rebuildOffsets() {
	offsets := make([]float32, len(st.colWidths)+1)
	var x float32
	for i, w := range st.colWidths {
		offsets[i] = x
		x += w
	}
	offsets[len(st.colWidths)] = x
	st.colOffsets = offsets
}

func (st *csvEditorState) autoFitColumn(col int) {
	if st.table == nil || col < 0 || col >= st.table.Cols {
		return
	}
	delete(st.manualWidths, col)
	chars := st.table.ColumnDisplayWidth(col, 0)
	if col < len(st.colWidths) {
		st.colWidths[col] = st.widthForDisplayChars(chars)
		st.rebuildOffsets()
		st.clampScroll()
		st.syncEditingRect()
		st.bump()
	}
}

func (st *csvEditorState) autoFitAllColumns() {
	clear(st.manualWidths)
	st.recomputeWidths()
	st.clampScroll()
	st.syncEditingRect()
	st.bump()
}

func (st *csvEditorState) contentWidth() float32 {
	if len(st.colOffsets) == 0 {
		return 0
	}
	return st.colOffsets[len(st.colOffsets)-1]
}

func (st *csvEditorState) gridHeight() float32 {
	return float32(st.displayDataRowCount()) * st.rowH
}

func (st *csvEditorState) contentHeight() float32 {
	h := st.gridHeight()
	vw, _ := st.dataViewportSize()
	if h > 0 && vw > 0 && st.contentWidth() > vw+0.5 {
		// Leave room below the last row so the horizontal scrollbar does not obscure it.
		h += 14
	}
	return h
}

func (st *csvEditorState) dataViewportSize() (w, h float32) {
	w = max(0, st.viewW-st.gutterW)
	h = max(0, st.viewH-st.headerH)
	return w, h
}

func (st *csvEditorState) maxScroll() (mx, my float32) {
	vw, vh := st.dataViewportSize()
	mx = max(0, st.contentWidth()-vw)
	my = max(0, st.contentHeight()-vh)
	return mx, my
}

func (st *csvEditorState) clampScroll() {
	mx, my := st.maxScroll()
	st.scrollX = clampFloat32(st.scrollX, 0, mx)
	st.scrollY = clampFloat32(st.scrollY, 0, my)
}

func (st *csvEditorState) setScroll(x, y float32) bool {
	mx, my := st.maxScroll()
	nx := clampFloat32(x, 0, mx)
	ny := clampFloat32(y, 0, my)
	if nx == st.scrollX && ny == st.scrollY {
		return false
	}
	st.scrollX, st.scrollY = nx, ny
	st.syncEditingRect()
	st.bump()
	return true
}

func (st *csvEditorState) scrollbars(theme *ui.Theme) (vBar, hBar ui.Scrollbar, sbStyle ui.ScrollbarStyle) {
	sbStyle = ui.ScrollbarStyle{}.Resolve(theme)
	vw, vh := st.dataViewportSize()
	cw, ch := st.contentWidth(), st.contentHeight()

	vScrolls := ch > vh+0.5
	hScrolls := cw > vw+0.5
	vBox := ui.Rect{X: st.gutterW, Y: st.headerH, W: vw, H: vh}
	hBox := ui.Rect{X: st.gutterW, Y: st.headerH, W: vw, H: vh}
	if vScrolls && hScrolls {
		vBox.H = max(0, vBox.H-sbStyle.TrackWidth)
		hBox.W = max(0, hBox.W-sbStyle.TrackWidth)
	}
	vBar = ui.Scrollbar{Box: vBox, View: vh, Content: ch, Offset: st.scrollY, Style: sbStyle}
	hBar = ui.Scrollbar{Box: hBox, Horizontal: true, View: vw, Content: cw, Offset: st.scrollX, Style: sbStyle}
	return vBar, hBar, sbStyle
}

func csvScrollbarTrackRect(bar ui.Scrollbar) ui.Rect {
	tw := bar.Style.TrackWidth
	if bar.Horizontal {
		return ui.Rect{X: bar.Box.X, Y: bar.Box.Y + bar.Box.H - tw, W: bar.Box.W, H: tw}
	}
	return ui.Rect{X: bar.Box.X + bar.Box.W - tw, Y: bar.Box.Y, W: tw, H: bar.Box.H}
}

func (st *csvEditorState) clampSelection() {
	if st.table == nil || st.table.RowCount() == 0 || st.table.Cols == 0 {
		st.selMode = csvSelNone
		return
	}
	if st.selMode == csvSelNone {
		return
	}
	maxR := st.displayRowCount() - 1
	maxC := st.table.Cols - 1
	st.anchorRow = clampInt(st.anchorRow, 0, maxR)
	st.focusRow = clampInt(st.focusRow, 0, maxR)
	st.anchorCol = clampInt(st.anchorCol, 0, maxC)
	st.focusCol = clampInt(st.focusCol, 0, maxC)
	if st.selMode == csvSelRow {
		if st.displayDataRowCount() == 0 {
			st.selMode = csvSelNone
			return
		}
		st.anchorRow = max(1, st.anchorRow)
		st.focusRow = max(1, st.focusRow)
	}
}

func (st *csvEditorState) selectionBounds() (r0, c0, r1, c1 int, ok bool) {
	if st.table == nil || st.table.RowCount() == 0 || st.table.Cols == 0 || st.selMode == csvSelNone {
		return 0, 0, 0, 0, false
	}
	realMaxR := st.table.RowCount() - 1
	dispMaxR := st.displayRowCount() - 1
	maxC := st.table.Cols - 1
	switch st.selMode {
	case csvSelAll:
		return 0, 0, realMaxR, maxC, true
	case csvSelRow:
		if st.displayDataRowCount() == 0 {
			return 0, 0, 0, 0, false
		}
		r0, r1 = min(st.anchorRow, st.focusRow), max(st.anchorRow, st.focusRow)
		r0 = clampInt(r0, 1, dispMaxR)
		r1 = clampInt(r1, 1, dispMaxR)
		return r0, 0, r1, maxC, true
	case csvSelCol:
		c0, c1 = min(st.anchorCol, st.focusCol), max(st.anchorCol, st.focusCol)
		c0 = clampInt(c0, 0, maxC)
		c1 = clampInt(c1, 0, maxC)
		return 0, c0, realMaxR, c1, true
	case csvSelCell:
		r0, r1 = min(st.anchorRow, st.focusRow), max(st.anchorRow, st.focusRow)
		c0, c1 = min(st.anchorCol, st.focusCol), max(st.anchorCol, st.focusCol)
		r0, r1 = clampInt(r0, 0, dispMaxR), clampInt(r1, 0, dispMaxR)
		c0, c1 = clampInt(c0, 0, maxC), clampInt(c1, 0, maxC)
		return r0, c0, r1, c1, true
	}
	return 0, 0, 0, 0, false
}

func (st *csvEditorState) selectCell(row, col int, extend bool) {
	if st.table == nil || st.table.RowCount() == 0 || st.table.Cols == 0 {
		return
	}
	row = clampInt(row, 0, st.displayRowCount()-1)
	col = clampInt(col, 0, st.table.Cols-1)
	if extend && st.selMode != csvSelNone {
		st.selMode = csvSelCell
		st.focusRow, st.focusCol = row, col
	} else {
		st.selMode = csvSelCell
		st.anchorRow, st.anchorCol = row, col
		st.focusRow, st.focusCol = row, col
	}
	st.ensureCellVisible(row, col)
	st.bump()
}

func (st *csvEditorState) selectRow(row int, extend bool) {
	if st.table == nil || st.displayDataRowCount() == 0 {
		return
	}
	row = clampInt(row, 1, st.displayRowCount()-1)
	if extend && st.selMode == csvSelRow {
		st.focusRow = row
	} else {
		st.selMode = csvSelRow
		st.anchorRow, st.focusRow = row, row
		st.anchorCol, st.focusCol = 0, 0
	}
	st.ensureRowVisible(row)
	st.bump()
}

func (st *csvEditorState) selectCol(col int, extend bool) {
	if st.table == nil || st.table.Cols == 0 {
		return
	}
	col = clampInt(col, 0, st.table.Cols-1)
	if extend && st.selMode == csvSelCol {
		st.focusCol = col
	} else {
		st.selMode = csvSelCol
		st.anchorCol, st.focusCol = col, col
		st.anchorRow, st.focusRow = 0, 0
	}
	st.ensureColVisible(col)
	st.bump()
}

func (st *csvEditorState) selectAll() {
	if st.table == nil || st.table.RowCount() == 0 || st.table.Cols == 0 {
		return
	}
	st.selMode = csvSelAll
	st.anchorRow, st.anchorCol = 0, 0
	if st.table.DataRowCount() > 0 {
		st.focusRow = 1
	} else {
		st.focusRow = 0
	}
	st.focusCol = 0
	st.bump()
}

func (st *csvEditorState) ensureRowVisible(row int) {
	if row <= 0 {
		return
	}
	_, vh := st.dataViewportSize()
	if vh <= 0 {
		return
	}
	top := float32(row-1) * st.rowH
	bottom := top + st.rowH
	if top < st.scrollY {
		st.scrollY = top
	} else if bottom > st.scrollY+vh {
		st.scrollY = bottom - vh
	}
	st.clampScroll()
}

func (st *csvEditorState) ensureColVisible(col int) {
	if col < 0 || col >= len(st.colWidths) {
		return
	}
	vw, _ := st.dataViewportSize()
	if vw <= 0 {
		return
	}
	left := st.colOffsets[col]
	right := left + st.colWidths[col]
	if left < st.scrollX {
		st.scrollX = left
	} else if right > st.scrollX+vw {
		st.scrollX = right - vw
	}
	st.clampScroll()
}

func (st *csvEditorState) ensureCellVisible(row, col int) {
	st.ensureRowVisible(row)
	st.ensureColVisible(col)
}

func (st *csvEditorState) colAtContentX(cx float32) int {
	if len(st.colWidths) == 0 || cx < 0 || cx >= st.contentWidth() {
		return -1
	}
	// Binary search the last offset <= cx.
	idx := sort.Search(len(st.colWidths), func(i int) bool {
		return st.colOffsets[i+1] > cx
	})
	if idx >= len(st.colWidths) {
		return -1
	}
	return idx
}

func (st *csvEditorState) colResizeAt(x float32) int {
	if len(st.colWidths) == 0 || x < st.gutterW {
		return -1
	}
	cx := x - st.gutterW + st.scrollX
	// Check dividers near cx.
	idx := sort.Search(len(st.colWidths), func(i int) bool {
		return st.colOffsets[i+1] >= cx-csvColResizeHitRadius
	})
	for c := max(0, idx-1); c <= min(len(st.colWidths)-1, idx+1); c++ {
		edge := st.colOffsets[c+1]
		if float32(math.Abs(float64(cx-edge))) <= csvColResizeHitRadius {
			return c
		}
	}
	return -1
}

func (st *csvEditorState) hitTest(x, y float32, theme *ui.Theme) csvHit {
	vBar, hBar, _ := st.scrollbars(theme)
	if vBar.Scrolls() && csvScrollbarTrackRect(vBar).Contains(ui.Point{X: x, Y: y}) {
		return csvHit{kind: csvHitVScroll}
	}
	if hBar.Scrolls() && csvScrollbarTrackRect(hBar).Contains(ui.Point{X: x, Y: y}) {
		return csvHit{kind: csvHitHScroll}
	}
	if x < 0 || y < 0 {
		return csvHit{kind: csvHitEmpty}
	}
	if x < st.gutterW && y < st.headerH {
		return csvHit{kind: csvHitCorner}
	}
	if y < st.headerH {
		if c := st.colResizeAt(x); c >= 0 {
			return csvHit{kind: csvHitColResize, col: c}
		}
		if c := st.colAtContentX(x - st.gutterW + st.scrollX); c >= 0 {
			return csvHit{kind: csvHitColHeader, row: 0, col: c}
		}
		return csvHit{kind: csvHitEmpty}
	}
	row := 1 + int((y-st.headerH+st.scrollY)/st.rowH)
	if st.table == nil || row < 1 || row >= st.displayRowCount() {
		return csvHit{kind: csvHitEmpty}
	}
	if x < st.gutterW {
		return csvHit{kind: csvHitRowHeader, row: row}
	}
	if c := st.colAtContentX(x - st.gutterW + st.scrollX); c >= 0 {
		return csvHit{kind: csvHitCell, row: row, col: c}
	}
	return csvHit{kind: csvHitEmpty}
}

func (st *csvEditorState) cellRect(row, col int) (ui.Rect, bool) {
	if st.table == nil || row < 0 || row >= st.displayRowCount() || col < 0 || col >= len(st.colWidths) {
		return ui.Rect{}, false
	}
	x := st.gutterW + st.colOffsets[col] - st.scrollX
	w := st.colWidths[col]
	var y, h float32
	if row == 0 {
		y, h = 0, st.headerH
	} else {
		y, h = st.headerH+float32(row-1)*st.rowH-st.scrollY, st.rowH
	}
	return ui.Rect{X: x, Y: y, W: w, H: h}, true
}

func (st *csvEditorState) editingOverlayRect(row, col int) (ui.Rect, bool) {
	r, ok := st.cellRect(row, col)
	if !ok {
		return ui.Rect{}, false
	}
	// Keep the editor comfortably wide for narrow columns, clamped within the viewport.
	if r.W < 120 {
		r.W = 120
	}
	if st.viewW > 0 {
		if r.X < st.gutterW {
			diff := st.gutterW - r.X
			r.X = st.gutterW
			r.W = max(60, r.W-diff)
		}
		if r.X+r.W > st.viewW {
			r.W = max(60, st.viewW-r.X)
		}
	}
	return r, true
}

func (st *csvEditorState) syncEditingRect() {
	ed := st.editing.Peek()
	if !ed.active {
		return
	}
	r, ok := st.editingOverlayRect(ed.row, ed.col)
	if !ok {
		st.cancelEdit(false)
		return
	}
	if r != ed.rect {
		ed.rect = r
		st.editing.Set(ed)
	}
}

func (st *csvEditorState) startEdit(row, col int) bool {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly || st.table == nil {
		return false
	}
	if row < 0 || row >= st.displayRowCount() || col < 0 || col >= st.table.Cols {
		return false
	}
	st.ensureCellVisible(row, col)
	r, ok := st.editingOverlayRect(row, col)
	if !ok {
		return false
	}
	st.selMode = csvSelCell
	st.anchorRow, st.anchorCol = row, col
	st.focusRow, st.focusCol = row, col
	initial := ""
	if !st.isPhantomRow(row) {
		initial = st.table.Cell(row, col)
	}
	st.editDraft.Set(initial)
	st.editing.Set(csvEditTarget{
		active:   true,
		row:      row,
		col:      col,
		rect:     r,
		fg:       csvColumnColor(col),
		bold:     row == 0,
		centered: row == 0,
	})
	st.bump()
	return true
}

func (st *csvEditorState) commitEdit(value string, refocus bool) {
	ed := st.editing.Peek()
	if !ed.active {
		return
	}
	st.editing.Set(csvEditTarget{})
	if st.table != nil {
		changed := false
		if st.isPhantomRow(ed.row) {
			if value != "" {
				st.table.InsertRow(st.table.RowCount())
				st.table.SetCell(ed.row, ed.col, value)
				st.updateMetrics()
				changed = true
			}
		} else {
			changed = st.table.SetCell(ed.row, ed.col, value)
		}
		if changed {
			if _, manual := st.manualWidths[ed.col]; !manual && ed.col < len(st.colWidths) {
				need := st.widthForDisplayChars(csvdoc.DisplayWidth(value))
				if need > st.colWidths[ed.col] {
					st.colWidths[ed.col] = need
					st.rebuildOffsets()
				}
			}
			st.writeBackToBuffer()
		}
	}
	if refocus {
		st.focus()
	}
	st.bump()
}

func (st *csvEditorState) cancelEdit(refocus bool) {
	if !st.editing.Peek().active {
		return
	}
	st.editing.Set(csvEditTarget{})
	if refocus {
		st.focus()
	}
	st.bump()
}

func (st *csvEditorState) writeBackToBuffer() {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.Buffer == nil || st.table == nil {
		return
	}
	buf := st.doc.edit.Buffer
	oldText := buf.String()
	newText := st.table.Format()
	start, end, rep, ok := csvdoc.ComputeBufferEdit(oldText, newText)
	if !ok {
		return
	}
	buf.Edit(editor.Edit{Start: start, End: end, Text: rep})
	st.parsedVersion = buf.Version()
	st.parsedSet = true
	st.doc.refreshBuffer()
}

func (st *csvEditorState) undo() bool {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly {
		return false
	}
	if !st.doc.edit.Buffer.Undo() {
		return false
	}
	st.doc.refreshBuffer()
	st.syncFromBuffer()
	return true
}

func (st *csvEditorState) redo() bool {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly {
		return false
	}
	if !st.doc.edit.Buffer.Redo() {
		return false
	}
	st.doc.refreshBuffer()
	st.syncFromBuffer()
	return true
}

func (st *csvEditorState) copy(c *ui.Context) bool {
	r0, c0, r1, c1, ok := st.selectionBounds()
	if !ok || c == nil || st.table == nil {
		return false
	}
	realR1 := min(r1, st.table.RowCount()-1)
	if r0 > realR1 {
		c.Clipboard().SetText("")
		return true
	}
	c.Clipboard().SetText(st.table.FormatClipboard(r0, c0, realR1, c1))
	return true
}

func (st *csvEditorState) clearSelection() bool {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly || st.table == nil {
		return false
	}
	r0, c0, r1, c1, ok := st.selectionBounds()
	if !ok {
		return false
	}
	realR1 := min(r1, st.table.RowCount()-1)
	if r0 > realR1 {
		return false
	}
	// Preserve header row when clearing a whole-column or select-all selection with data rows.
	if (st.selMode == csvSelCol || st.selMode == csvSelAll) && st.table.DataRowCount() > 0 && r0 == 0 {
		r0 = 1
	}
	if !st.table.ClearRange(r0, c0, realR1, c1) {
		return false
	}
	st.writeBackToBuffer()
	st.bump()
	return true
}

func (st *csvEditorState) cut(c *ui.Context) bool {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly {
		return false
	}
	if !st.copy(c) {
		return false
	}
	st.clearSelection()
	return true
}

func (st *csvEditorState) paste(c *ui.Context) bool {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly || c == nil || st.table == nil {
		return false
	}
	raw := c.Clipboard().Text()
	grid := csvdoc.ParseClipboard(raw)
	if len(grid) == 0 {
		return false
	}
	r0, c0, r1, c1, ok := st.selectionBounds()
	if !ok {
		if st.table.DataRowCount() > 0 {
			r0, c0, r1, c1 = 1, 0, 1, 0
		} else {
			r0, c0, r1, c1 = 0, 0, 0, 0
		}
	}
	startR, startC := r0, c0
	if (st.selMode == csvSelCol || st.selMode == csvSelAll) && st.table.DataRowCount() > 0 && r0 == 0 && len(grid) == 1 && len(grid[0]) == 1 {
		r0 = 1
		startR = 1
	}
	if len(grid) == 1 && len(grid[0]) == 1 && r1 >= st.table.RowCount() {
		if grid[0][0] == "" {
			if r0 >= st.table.RowCount() {
				return false
			}
			r1 = st.table.RowCount() - 1
		} else {
			for st.table.RowCount() <= r1 {
				st.table.InsertRow(st.table.RowCount())
			}
		}
	}
	endR, endC, changed := st.table.Paste(startR, startC, r0, c0, r1, c1, grid)
	if !changed {
		return false
	}
	st.updateMetrics()
	st.recomputeWidths()
	st.selMode = csvSelCell
	st.anchorRow, st.anchorCol = startR, startC
	st.focusRow, st.focusCol = endR, endC
	st.ensureCellVisible(startR, startC)
	st.writeBackToBuffer()
	st.bump()
	return true
}

func (st *csvEditorState) shiftManualWidthsOnInsert(at int) {
	if len(st.manualWidths) == 0 {
		return
	}
	next := make(map[int]float32, len(st.manualWidths))
	for k, v := range st.manualWidths {
		if k >= at {
			next[k+1] = v
		} else {
			next[k] = v
		}
	}
	st.manualWidths = next
}

func (st *csvEditorState) shiftManualWidthsOnDelete(c0, c1 int) {
	if len(st.manualWidths) == 0 {
		return
	}
	removed := c1 - c0 + 1
	next := make(map[int]float32, len(st.manualWidths))
	for k, v := range st.manualWidths {
		switch {
		case k < c0:
			next[k] = v
		case k > c1:
			next[k-removed] = v
		}
	}
	st.manualWidths = next
}

func (st *csvEditorState) insertRow(above bool) {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly || st.table == nil {
		return
	}
	at := st.table.RowCount()
	r0, _, r1, _, ok := st.selectionBounds()
	if ok {
		if above {
			at = max(1, r0)
		} else {
			at = max(1, r1+1)
		}
	} else if above {
		at = 1
	}
	inserted := st.table.InsertRow(at)
	st.updateMetrics()
	st.selectRow(inserted, false)
	st.writeBackToBuffer()
	st.bump()
}

func (st *csvEditorState) deleteSelectedRows() {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly || st.table == nil {
		return
	}
	r0, _, r1, _, ok := st.selectionBounds()
	if !ok {
		return
	}
	if r0 < 1 {
		r0 = 1
	}
	r1 = min(r1, st.table.RowCount()-1)
	if r0 > r1 || !st.table.DeleteRows(r0, r1) {
		return
	}
	st.updateMetrics()
	st.clampSelection()
	st.clampScroll()
	st.writeBackToBuffer()
	st.bump()
}

func (st *csvEditorState) insertCol(left bool) {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly || st.table == nil {
		return
	}
	at := st.table.Cols
	_, c0, _, c1, ok := st.selectionBounds()
	if ok {
		if left {
			at = c0
		} else {
			at = c1 + 1
		}
	} else if left {
		at = 0
	}
	inserted := st.table.InsertCol(at)
	st.shiftManualWidthsOnInsert(inserted)
	st.recomputeWidths()
	st.selectCol(inserted, false)
	st.writeBackToBuffer()
	st.bump()
}

func (st *csvEditorState) deleteSelectedCols() {
	if st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly || st.table == nil {
		return
	}
	_, c0, _, c1, ok := st.selectionBounds()
	if !ok {
		return
	}
	if !st.table.DeleteCols(c0, c1) {
		return
	}
	st.shiftManualWidthsOnDelete(c0, c1)
	st.recomputeWidths()
	st.clampSelection()
	st.clampScroll()
	st.writeBackToBuffer()
	st.bump()
}

func (st *csvEditorState) moveFocus(dr, dc int, extend bool) {
	if st.table == nil || st.table.RowCount() == 0 || st.table.Cols == 0 {
		return
	}
	if st.selMode == csvSelNone {
		row := 0
		if st.table.DataRowCount() > 0 {
			row = 1
		}
		st.selectCell(row, 0, false)
		return
	}
	nextR := clampInt(st.focusRow+dr, 0, st.displayRowCount()-1)
	nextC := clampInt(st.focusCol+dc, 0, st.table.Cols-1)
	st.selectCell(nextR, nextC, extend)
}

func (st *csvEditorState) moveTab(back bool) {
	if st.table == nil || st.table.RowCount() == 0 || st.table.Cols == 0 {
		return
	}
	row, col := st.focusRow, st.focusCol
	if st.selMode == csvSelNone {
		row = 0
		if st.displayDataRowCount() > 0 {
			row = 1
		}
		col = 0
		st.selectCell(row, col, false)
		return
	}
	if back {
		col--
		if col < 0 {
			col = st.table.Cols - 1
			if row > 0 {
				row--
			}
		}
	} else {
		col++
		if col >= st.table.Cols {
			col = 0
			if row+1 < st.displayRowCount() {
				row++
			}
		}
	}
	st.selectCell(row, col, false)
}

func (st *csvEditorState) handleKey(c *ui.Context, k ui.KeyEvent) bool {
	if st.editing.Peek().active {
		return false
	}
	mods := k.Mods
	if mods == ui.Cmd {
		switch k.Key {
		case ui.KeyA:
			st.selectAll()
			return true
		case ui.KeyC:
			st.copy(c)
			return true
		case ui.KeyX:
			st.cut(c)
			return true
		case ui.KeyV:
			st.paste(c)
			return true
		case ui.KeyZ:
			st.undo()
			return true
		case ui.KeyY:
			st.redo()
			return true
		}
	}
	if mods == ui.Cmd|ui.Shift && k.Key == ui.KeyZ {
		st.redo()
		return true
	}

	shift := mods == ui.Shift
	if mods == 0 || shift {
		switch k.Key {
		case ui.KeyUp:
			st.moveFocus(-1, 0, shift)
			return true
		case ui.KeyDown:
			st.moveFocus(1, 0, shift)
			return true
		case ui.KeyLeft:
			st.moveFocus(0, -1, shift)
			return true
		case ui.KeyRight:
			st.moveFocus(0, 1, shift)
			return true
		case ui.KeyTab:
			st.moveTab(shift)
			return true
		case ui.KeyPageUp:
			_, vh := st.dataViewportSize()
			page := max(1, int(vh/st.rowH)-1)
			st.moveFocus(-page, 0, shift)
			return true
		case ui.KeyPageDown:
			_, vh := st.dataViewportSize()
			page := max(1, int(vh/st.rowH)-1)
			st.moveFocus(page, 0, shift)
			return true
		case ui.KeyHome:
			st.selectCell(st.focusRow, 0, shift)
			return true
		case ui.KeyEnd:
			if st.table != nil && st.table.Cols > 0 {
				st.selectCell(st.focusRow, st.table.Cols-1, shift)
			}
			return true
		}
	}
	if mods == 0 {
		switch k.Key {
		case ui.KeyEnter, ui.KeyF2:
			if st.selMode == csvSelNone {
				if st.table != nil && st.table.DataRowCount() > 0 {
					st.selectCell(1, 0, false)
				} else {
					st.selectCell(0, 0, false)
				}
			}
			return st.startEdit(st.focusRow, st.focusCol)
		case ui.KeyBackspace, ui.KeyDelete:
			st.clearSelection()
			return true
		case ui.KeyEscape:
			if st.selMode != csvSelNone {
				st.selMode = csvSelNone
				st.bump()
				return true
			}
		}
	}
	return false
}

// csvGridClient connects the custom virtualized CSV grid to MyGo's Edit menu
// commands (Cmd+C/X/V/Z/A on macOS) and dynamic hover cursors (column resize).
type csvGridClient struct {
	st *csvEditorState
	c  *ui.Context
}

func (g *csvGridClient) InsertText(string, bool, int, int)   {}
func (g *csvGridClient) Compose(string, int, bool, int, int) {}
func (g *csvGridClient) EndComposition()                     {}
func (g *csvGridClient) RefusesComposition() bool            { return true }
func (g *csvGridClient) TextInputState() ui.TextInputState   { return ui.TextInputState{} }

func (g *csvGridClient) PointerCursor(x, y float32) s.CursorShape {
	st := g.st
	if st.dragKind == csvDragResizeCol {
		return s.CursorResizeColumn
	}
	if y >= 0 && y < st.headerH && st.colResizeAt(x) >= 0 {
		return s.CursorResizeColumn
	}
	return 0
}

func (g *csvGridClient) Command(name string, run bool) bool {
	st := g.st
	if st.editing.Peek().active {
		return false
	}
	readOnly := st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly
	switch name {
	case "copy":
		_, _, _, _, ok := st.selectionBounds()
		if !ok {
			return false
		}
		if run {
			st.copy(g.c)
		}
		return true
	case "cut":
		_, _, _, _, ok := st.selectionBounds()
		if readOnly || !ok {
			return false
		}
		if run {
			st.cut(g.c)
		}
		return true
	case "paste":
		if readOnly {
			return false
		}
		if run {
			st.paste(g.c)
		}
		return true
	case "delete":
		_, _, _, _, ok := st.selectionBounds()
		if readOnly || !ok {
			return false
		}
		if run {
			st.clearSelection()
		}
		return true
	case "selectAll":
		if st.table == nil || st.table.RowCount() == 0 {
			return false
		}
		if run {
			st.selectAll()
		}
		return true
	case "undo":
		if readOnly || !st.doc.edit.Buffer.CanUndo() {
			return false
		}
		if run {
			st.undo()
		}
		return true
	case "redo":
		if readOnly || !st.doc.edit.Buffer.CanRedo() {
			return false
		}
		if run {
			st.redo()
		}
		return true
	}
	return false
}

func (st *csvEditorState) handlePointer(ev ui.PointerEvent, theme *ui.Theme) {
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		if st.editing.Peek().active {
			st.commitEdit(st.editDraft.Peek(), false)
		}
		st.focus()
		hit := st.hitTest(ev.X, ev.Y, theme)
		switch hit.kind {
		case csvHitVScroll:
			vBar, _, _ := st.scrollbars(theme)
			thumbStart, thumbLen := vBar.Thumb()
			if ev.Y >= thumbStart && ev.Y <= thumbStart+thumbLen {
				st.scrollGrabOffset = ev.Y - thumbStart
			} else {
				st.scrollGrabOffset = thumbLen / 2
				st.setScroll(st.scrollX, vBar.OffsetAt(ev.Y-st.scrollGrabOffset))
			}
			st.dragKind = csvDragVScroll
			st.bump()
		case csvHitHScroll:
			_, hBar, _ := st.scrollbars(theme)
			thumbStart, thumbLen := hBar.Thumb()
			if ev.X >= thumbStart && ev.X <= thumbStart+thumbLen {
				st.scrollGrabOffset = ev.X - thumbStart
			} else {
				st.scrollGrabOffset = thumbLen / 2
				st.setScroll(hBar.OffsetAt(ev.X-st.scrollGrabOffset), st.scrollY)
			}
			st.dragKind = csvDragHScroll
			st.bump()
		case csvHitColResize:
			if ev.Clicks >= 2 {
				st.autoFitColumn(hit.col)
				return
			}
			st.dragKind = csvDragResizeCol
			st.resizeCol = hit.col
			st.resizeStartX = ev.X
			st.resizeStartW = st.colWidths[hit.col]
		case csvHitCorner:
			st.selectAll()
		case csvHitColHeader:
			if ev.Clicks >= 2 {
				st.startEdit(0, hit.col)
				return
			}
			st.selectCol(hit.col, ev.Mods&ui.Shift != 0)
			st.dragKind = csvDragCol
		case csvHitRowHeader:
			st.selectRow(hit.row, ev.Mods&ui.Shift != 0)
			st.dragKind = csvDragRow
		case csvHitCell:
			if ev.Clicks >= 2 {
				st.startEdit(hit.row, hit.col)
				return
			}
			st.selectCell(hit.row, hit.col, ev.Mods&ui.Shift != 0)
			st.dragKind = csvDragCell
		default:
			st.selMode = csvSelNone
			st.bump()
		}

	case ui.PointerMove:
		if st.dragKind == csvDragNone {
			vBar, hBar, _ := st.scrollbars(theme)
			pt := ui.Point{X: ev.X, Y: ev.Y}
			hv := vBar.Scrolls() && csvScrollbarTrackRect(vBar).Contains(pt)
			hh := hBar.Scrolls() && csvScrollbarTrackRect(hBar).Contains(pt)
			if hv != st.hoverVScroll || hh != st.hoverHScroll {
				st.hoverVScroll, st.hoverHScroll = hv, hh
				st.bump()
			}
			return
		}
		switch st.dragKind {
		case csvDragVScroll:
			vBar, _, _ := st.scrollbars(theme)
			st.setScroll(st.scrollX, vBar.OffsetAt(ev.Y-st.scrollGrabOffset))
		case csvDragHScroll:
			_, hBar, _ := st.scrollbars(theme)
			st.setScroll(hBar.OffsetAt(ev.X-st.scrollGrabOffset), st.scrollY)
		case csvDragResizeCol:
			if st.resizeCol >= 0 && st.resizeCol < len(st.colWidths) {
				nextW := clampFloat32(st.resizeStartW+(ev.X-st.resizeStartX), csvMinColWidth, 1200)
				if nextW != st.colWidths[st.resizeCol] {
					st.colWidths[st.resizeCol] = nextW
					st.manualWidths[st.resizeCol] = nextW
					st.rebuildOffsets()
					st.clampScroll()
					st.syncEditingRect()
					st.bump()
				}
			}
		case csvDragCell:
			if st.table != nil && st.displayDataRowCount() > 0 && st.table.Cols > 0 {
				row := clampInt(1+int((ev.Y-st.headerH+st.scrollY)/st.rowH), 1, st.displayRowCount()-1)
				col := st.nearestColAtContentX(ev.X - st.gutterW + st.scrollX)
				if col >= 0 && (row != st.focusRow || col != st.focusCol) {
					st.selectCell(row, col, true)
				}
			}
		case csvDragRow:
			if st.table != nil && st.displayDataRowCount() > 0 {
				row := clampInt(1+int((ev.Y-st.headerH+st.scrollY)/st.rowH), 1, st.displayRowCount()-1)
				if row != st.focusRow {
					st.selectRow(row, true)
				}
			}
		case csvDragCol:
			if st.table != nil && st.table.Cols > 0 {
				col := st.nearestColAtContentX(ev.X - st.gutterW + st.scrollX)
				if col >= 0 && col != st.focusCol {
					st.selectCol(col, true)
				}
			}
		}

	case ui.PointerRelease, ui.PointerCancel:
		if st.dragKind != csvDragNone {
			st.dragKind = csvDragNone
			st.bump()
		}
	}
}

func (st *csvEditorState) nearestColAtContentX(cx float32) int {
	if len(st.colWidths) == 0 {
		return -1
	}
	if cx <= 0 {
		return 0
	}
	if cx >= st.contentWidth() {
		return len(st.colWidths) - 1
	}
	return st.colAtContentX(cx)
}

func (st *csvEditorState) prepareContextMenu(at ui.Point, theme *ui.Theme) {
	if st.editing.Peek().active {
		st.commitEdit(st.editDraft.Peek(), false)
	}
	b := st.gridEl.Bounds()
	lx, ly := at.X-b.X, at.Y-b.Y
	hit := st.hitTest(lx, ly, theme)
	st.menuTarget = hit
	r0, c0, r1, c1, hasSel := st.selectionBounds()

	switch hit.kind {
	case csvHitRowHeader:
		if !(hasSel && st.selMode == csvSelRow && hit.row >= r0 && hit.row <= r1) {
			st.selectRow(hit.row, false)
		}
	case csvHitColHeader, csvHitColResize:
		if !(hasSel && st.selMode == csvSelCol && hit.col >= c0 && hit.col <= c1) {
			st.selectCol(hit.col, false)
		}
	case csvHitCell:
		if !(hasSel && hit.row >= r0 && hit.row <= r1 && hit.col >= c0 && hit.col <= c1) {
			st.selectCell(hit.row, hit.col, false)
		}
	case csvHitCorner:
		if st.selMode != csvSelAll {
			st.selectAll()
		}
	}
}

func (st *csvEditorState) buildContextMenu(a *app, c *ui.Context, m *ui.Menu) {
	a.stylePopupMenu(m)
	readOnly := st.doc == nil || st.doc.edit == nil || st.doc.edit.ReadOnly
	r0, c0, r1, c1, hasSel := st.selectionBounds()
	hit := st.menuTarget

	// Clipboard & clear section.
	hasRealSel := hasSel && st.table != nil && r0 < st.table.RowCount()
	m.Item(loc.Cut()).Disabled(readOnly || !hasRealSel).OnClick(func() { st.cut(c) })
	m.Item(loc.Copy()).Disabled(!hasSel).OnClick(func() { st.copy(c) })
	m.Item(loc.Paste()).Disabled(readOnly).OnClick(func() { st.paste(c) })
	m.Item(loc.CsvClearCells()).Disabled(readOnly || !hasRealSel).OnClick(func() { st.clearSelection() })

	// Row actions: on row header, data cell, corner, or empty area.
	if hit.kind != csvHitColHeader && hit.kind != csvHitColResize {
		m.Separator()
		m.Item(loc.CsvInsertRowAbove()).Disabled(readOnly).OnClick(func() { st.insertRow(true) })
		m.Item(loc.CsvInsertRowBelow()).Disabled(readOnly).OnClick(func() { st.insertRow(false) })
		realR1 := -1
		if st.table != nil {
			realR1 = min(r1, st.table.RowCount()-1)
		}
		canDelRow := !readOnly && st.table != nil && st.table.DataRowCount() > 0 && hasSel && r0 <= realR1 && realR1 >= 1
		delRowCount := 1
		if canDelRow {
			delRowCount = realR1 - max(1, r0) + 1
		}
		delRowLabel := loc.CsvDeleteRow()
		if delRowCount > 1 {
			delRowLabel = loc.CsvDeleteRows(strconv.Itoa(delRowCount))
		}
		m.Item(delRowLabel).Disabled(!canDelRow).OnClick(st.deleteSelectedRows)
	}

	// Column actions: on column header, data cell, or corner.
	if hit.kind != csvHitRowHeader && hit.kind != csvHitEmpty {
		m.Separator()
		m.Item(loc.CsvInsertColumnLeft()).Disabled(readOnly).OnClick(func() { st.insertCol(true) })
		m.Item(loc.CsvInsertColumnRight()).Disabled(readOnly).OnClick(func() { st.insertCol(false) })
		delColCount := 1
		if hasSel {
			delColCount = c1 - c0 + 1
		}
		delColLabel := loc.CsvDeleteColumn()
		if delColCount > 1 {
			delColLabel = loc.CsvDeleteColumns(strconv.Itoa(delColCount))
		}
		m.Item(delColLabel).Disabled(readOnly || !hasSel).OnClick(st.deleteSelectedCols)
	}

	// Column auto-fit actions on column headers or corner.
	if hit.kind == csvHitColHeader || hit.kind == csvHitColResize || hit.kind == csvHitCorner {
		m.Separator()
		if hit.kind == csvHitColHeader || hit.kind == csvHitColResize {
			col := hit.col
			m.Item(loc.CsvAutoFitColumn()).OnClick(func() { st.autoFitColumn(col) })
		}
		m.Item(loc.CsvAutoFitAllColumns()).OnClick(st.autoFitAllColumns)
	}
}

func (st *csvEditorState) draw(p *ui.Painter, box ui.Rect) {
	st.viewW, st.viewH = box.W, box.H
	if st.table == nil || st.table.RowCount() == 0 || st.table.Cols == 0 {
		return
	}

	cellFont := s.Of(s.Font("monospace"), s.FontSize(st.fontSize), s.SingleLine(true))
	headerFont := s.Of(s.Font("monospace"), s.FontSize(st.fontSize), s.FontWeight(s.Semibold), s.SingleLine(true))
	gutterFont := s.Of(s.Font("monospace"), s.FontSize(max(11, st.fontSize-1)), s.SingleLine(true))

	// Measure actual monospace character advance once per font size for accurate auto-widths.
	if st.charMeasuredFont != st.fontSize {
		sample := p.ShapeText("0123456789", cellFont, 0)
		if sample != nil && sample.Width > 0 {
			measured := sample.Width / 10
			st.charMeasuredFont = st.fontSize
			if float32(math.Abs(float64(measured-st.charWidth))) > 0.25 {
				st.charWidth = measured
				st.updateMetrics()
				st.recomputeWidths()
			}
		}
	}

	st.clampScroll()

	theme := p.Theme()
	vw, vh := st.dataViewportSize()
	totalW := st.contentWidth()
	totalH := st.gridHeight()
	displayDataRows := st.displayDataRowCount()

	// Visible column range (virtual horizontal slicing).
	firstCol := 0
	if len(st.colWidths) > 0 && st.scrollX > 0 {
		firstCol = max(0, sort.Search(len(st.colWidths), func(i int) bool {
			return st.colOffsets[i+1] > st.scrollX
		}))
	}
	lastCol := firstCol - 1
	visRight := st.scrollX + vw
	for c := firstCol; c < len(st.colWidths); c++ {
		if st.colOffsets[c] > visRight {
			break
		}
		lastCol = c
	}

	// Visible data row range (virtual vertical slicing, 1-indexed; includes trailing virtual blank row).
	firstRow := 1 + int(st.scrollY/st.rowH)
	if firstRow < 1 {
		firstRow = 1
	}
	lastRow := 1 + int((st.scrollY+vh)/st.rowH) + 1
	if lastRow > displayDataRows {
		lastRow = displayDataRows
	}

	selR0, selC0, selR1, selC1, hasSel := st.selectionBounds()
	selBG := csvCellSelBG
	if !st.focused {
		selBG = csvCellSelBlurBG
	}

	gridLine := theme.Resolve(csvGridLineColor)
	headerLine := theme.Resolve(csvHeaderLineColor)
	headerBG := theme.Resolve(csvHeaderBG)
	gutterBG := theme.Resolve(csvGutterBG)
	headerSel := theme.Resolve(csvHeaderSelBG)
	cellSel := theme.Resolve(selBG)
	activeBorder := theme.Resolve(csvActiveBorder)
	mutedText := theme.Resolve(muted)

	// 1. Data cells area (clipped to data viewport).
	dataClip := ui.Rect{X: box.X + st.gutterW, Y: box.Y + st.headerH, W: vw, H: vh}
	if vw > 0 && vh > 0 && firstRow <= lastRow && firstCol <= lastCol {
		p.Clip(dataClip, 0, func() {
			visGridRight := min(box.X+box.W, box.X+st.gutterW+totalW-st.scrollX)
			visGridBottom := min(box.Y+box.H, box.Y+st.headerH+totalH-st.scrollY)

			// Selection fill + text per visible cell.
			for r := firstRow; r <= lastRow; r++ {
				y := box.Y + st.headerH + float32(r-1)*st.rowH - st.scrollY
				var row []string
				if r < st.table.RowCount() {
					row = st.table.Rows[r]
				}
				for c := firstCol; c <= lastCol; c++ {
					x := box.X + st.gutterW + st.colOffsets[c] - st.scrollX
					w := st.colWidths[c]
					cellBox := ui.Rect{X: x, Y: y, W: w, H: st.rowH}
					if hasSel && r >= selR0 && r <= selR1 && c >= selC0 && c <= selC1 {
						p.Fill(cellBox, cellSel, 0)
					}
					if row != nil {
						raw := row[c]
						if raw != "" {
							text := csvdoc.SingleLinePreview(raw)
							innerW := max(1, w-csvCellPadX*2)
							layout := p.ShapeText(text, cellFont, innerW)
							if layout != nil {
								ty := y + (st.rowH-layout.Height)/2
								p.Clip(ui.Rect{X: x + csvCellPadX, Y: y, W: innerW, H: st.rowH}, 0, func() {
									p.Text(layout, x+csvCellPadX, ty, csvColumnColor(c))
								})
							}
						}
					}
				}
				// Horizontal hairline below row r.
				p.Fill(ui.Rect{X: box.X + st.gutterW, Y: y + st.rowH - 1, W: max(0, visGridRight-(box.X+st.gutterW)), H: 1}, gridLine, 0)
			}

			// Vertical hairlines for visible columns.
			for c := firstCol; c <= lastCol; c++ {
				vx := box.X + st.gutterW + st.colOffsets[c+1] - st.scrollX - 1
				p.Fill(ui.Rect{X: vx, Y: box.Y + st.headerH, W: 1, H: max(0, visGridBottom-(box.Y+st.headerH))}, gridLine, 0)
			}

			// Active focus cell outline when in data rows.
			if hasSel && st.selMode == csvSelCell && st.focusRow >= 1 && st.focusRow <= lastRow && st.focusRow >= firstRow && st.focusCol >= firstCol && st.focusCol <= lastCol {
				fx := box.X + st.gutterW + st.colOffsets[st.focusCol] - st.scrollX
				fy := box.Y + st.headerH + float32(st.focusRow-1)*st.rowH - st.scrollY
				fw := st.colWidths[st.focusCol]
				p.Border(ui.Rect{X: fx, Y: fy, W: fw, H: st.rowH}, activeBorder, 1.5, 1)
			}
		})
	}

	// 2. Left sticky row index gutter (clipped below header).
	gutterClip := ui.Rect{X: box.X, Y: box.Y + st.headerH, W: st.gutterW, H: vh}
	if vh > 0 && st.gutterW > 0 {
		p.Clip(gutterClip, 0, func() {
			visGridBottom := min(box.Y+box.H, box.Y+st.headerH+totalH-st.scrollY)
			gutterFillH := max(0, visGridBottom-(box.Y+st.headerH))
			if gutterFillH > 0 {
				p.Fill(ui.Rect{X: box.X, Y: box.Y + st.headerH, W: st.gutterW, H: gutterFillH}, gutterBG, 0)
			}
			for r := firstRow; r <= lastRow; r++ {
				y := box.Y + st.headerH + float32(r-1)*st.rowH - st.scrollY
				rowBox := ui.Rect{X: box.X, Y: y, W: st.gutterW, H: st.rowH}
				rowSelected := hasSel && r >= selR0 && r <= selR1 && (st.selMode == csvSelRow || st.selMode == csvSelAll)
				rowHasFocus := hasSel && r >= selR0 && r <= selR1 && st.selMode == csvSelCell
				if rowSelected {
					p.Fill(rowBox, headerSel, 0)
					p.Fill(ui.Rect{X: box.X, Y: y, W: 2, H: st.rowH}, activeBorder, 0)
					if r == st.focusRow {
						p.Border(rowBox, activeBorder, 1.5, 2)
					}
				} else if rowHasFocus {
					p.Fill(rowBox, cellSel, 0)
				}
				label := strconv.Itoa(r)
				layout := p.ShapeText(label, gutterFont, max(1, st.gutterW-12))
				if layout != nil {
					ty := y + (st.rowH-layout.Height)/2
					numColor := mutedText
					if r >= st.table.RowCount() {
						numColor = mutedText.Alpha(0.45)
					}
					p.Text(layout, box.X+10, ty, numColor)
				}
				p.Fill(ui.Rect{X: box.X, Y: y + st.rowH - 1, W: st.gutterW, H: 1}, gridLine, 0)
			}
			// Right border of row index column.
			if gutterFillH > 0 {
				p.Fill(ui.Rect{X: box.X + st.gutterW - 1, Y: box.Y + st.headerH, W: 1, H: gutterFillH}, headerLine, 0)
			}
		})
	}

	// 3. Top sticky column header bar (clipped right of gutter).
	headClip := ui.Rect{X: box.X + st.gutterW, Y: box.Y, W: vw, H: st.headerH}
	if vw > 0 && st.headerH > 0 && firstCol <= lastCol {
		p.Clip(headClip, 0, func() {
			visHeadW := min(vw, max(0, totalW-st.scrollX))
			if visHeadW > 0 {
				p.Fill(ui.Rect{X: box.X + st.gutterW, Y: box.Y, W: visHeadW, H: st.headerH}, headerBG, 0)
			}
			headerRow := st.table.Rows[0]
			for c := firstCol; c <= lastCol; c++ {
				x := box.X + st.gutterW + st.colOffsets[c] - st.scrollX
				w := st.colWidths[c]
				cellBox := ui.Rect{X: x, Y: box.Y, W: w, H: st.headerH}
				colSelected := hasSel && c >= selC0 && c <= selC1 && (st.selMode == csvSelCol || st.selMode == csvSelAll)
				colHasFocus := hasSel && c >= selC0 && c <= selC1 && st.selMode == csvSelCell
				if colSelected {
					p.Fill(cellBox, headerSel, 0)
					p.Fill(ui.Rect{X: x, Y: box.Y, W: w, H: 2}, activeBorder, 0)
				} else if colHasFocus {
					p.Fill(cellBox, cellSel, 0)
				}
				raw := headerRow[c]
				if raw != "" {
					text := csvdoc.SingleLinePreview(raw)
					innerW := max(1, w-csvCellPadX*2)
					layout := p.ShapeText(text, headerFont, innerW)
					if layout != nil {
						tx := x + max(csvCellPadX, (w-layout.Width)/2)
						ty := box.Y + (st.headerH-layout.Height)/2
						p.Clip(ui.Rect{X: x + csvCellPadX, Y: box.Y, W: innerW, H: st.headerH}, 0, func() {
							p.Text(layout, tx, ty, csvColumnColor(c))
						})
					}
				}
				p.Fill(ui.Rect{X: x + w - 1, Y: box.Y, W: 1, H: st.headerH}, gridLine, 0)
				if hasSel && st.selMode == csvSelCell && st.focusRow == 0 && st.focusCol == c {
					p.Border(cellBox, activeBorder, 1.5, 1)
				}
			}
			if visHeadW > 0 {
				p.Fill(ui.Rect{X: box.X + st.gutterW, Y: box.Y + st.headerH - 1, W: visHeadW, H: 1}, headerLine, 0)
			}
		})
	}

	// 4. Top-left corner cell.
	cornerBox := ui.Rect{X: box.X, Y: box.Y, W: st.gutterW, H: st.headerH}
	p.Fill(cornerBox, headerBG, 0)
	if st.selMode == csvSelAll {
		p.Fill(cornerBox, headerSel, 0)
	}
	p.Fill(ui.Rect{X: box.X + st.gutterW - 1, Y: box.Y, W: 1, H: st.headerH}, headerLine, 0)
	p.Fill(ui.Rect{X: box.X, Y: box.Y + st.headerH - 1, W: st.gutterW, H: 1}, headerLine, 0)
	// Outer top border of the table for crisp framing.
	outerW := min(box.W, st.gutterW+max(0, totalW-st.scrollX))
	if outerW > 0 {
		p.Fill(ui.Rect{X: box.X, Y: box.Y, W: outerW, H: 1}, gridLine, 0)
	}

	// 5. Scrollbars (vertical & horizontal) matching MyGo's native theme.
	vBar, hBar, _ := st.scrollbars(theme)
	vBar.Box.X += box.X
	vBar.Box.Y += box.Y
	hBar.Box.X += box.X
	hBar.Box.Y += box.Y
	if vBar.Scrolls() {
		p.Scrollbar(vBar, ui.ScrollbarState{
			Hovered:  st.hoverVScroll,
			Dragging: st.dragKind == csvDragVScroll,
		})
	}
	if hBar.Scrolls() {
		p.Scrollbar(hBar, ui.ScrollbarState{
			Hovered:  st.hoverHScroll,
			Dragging: st.dragKind == csvDragHScroll,
		})
	}
}

func (a *app) csvEditorPage(g *editorGroup, d *document) {
	if d == nil || d.edit == nil {
		return
	}
	c := ui.Current()
	st := d.ensureCSV()
	st.syncFromBuffer()

	// Follow editor font size preference reactively.
	resolveFontSize := func() float32 {
		raw := a.prefs.get(fontSize, workspaceScope)
		sz, err := strconv.Atoi(raw)
		if err != nil || sz <= 0 {
			return csvDefaultFontSize
		}
		return float32(sz)
	}
	st.setFontSize(ui.Untrack(resolveFontSize))
	ui.Watch(resolveFontSize, func(sz, _ float32) {
		st.setFontSize(sz)
	})

	// Follow external text buffer changes (undo/redo, split text view, disk reload).
	ui.Watch(d.contentVersion, func(_, _ uint64) {
		st.syncFromBuffer()
	})

	// Repaint whenever theme palette changes.
	ui.Watch(a.theme.sig.Get, func(_, _ *themePalette) {
		if st.gridEl.Valid() {
			st.gridEl.Repaint()
		}
	})

	root := ui.Box().Style(fill, s.Height(0), s.Overflow(s.Clip), s.Background(canvas))
	root.Children(func() {
		client := &csvGridClient{st: st, c: c}
		grid := ui.Box().
			Label(loc.EditorCSVName()).
			Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).
			TextClient(client).
			OnFocus(func(in bool) {
				st.focused = in
				st.bump()
			}).
			OnHover(func(in bool) {
				if !in && (st.hoverVScroll || st.hoverHScroll) {
					st.hoverVScroll, st.hoverHScroll = false, false
					st.bump()
				}
			}).
			OnScroll(func(ev ui.ScrollEvent) bool {
				dx, dy := ev.Distance()
				if c.Modifiers()&ui.Shift != 0 && dx == 0 {
					dx, dy = dy, 0
				}
				if dx == 0 && dy == 0 {
					return false
				}
				return st.setScroll(st.scrollX+dx, st.scrollY+dy)
			}).
			OnPointer(func(ev ui.PointerEvent) {
				a.selectGroup(g)
				st.handlePointer(ev, c.Theme())
			}).
			OnMenuPress(func(at ui.Point) {
				a.selectGroup(g)
				st.prepareContextMenu(at, c.Theme())
			}).
			ContextMenu(func(m *ui.Menu) {
				st.buildContextMenu(a, c, m)
			}).
			OnKey(func(k ui.KeyEvent) bool {
				return st.handleKey(c, k)
			}).
			Draw(func(p *ui.Painter, r ui.Rect) {
				st.draw(p, r)
			})
		st.gridEl = grid
		a.bindEditorFileDrop(grid, g, d)

		ui.Effect(func() {
			st.rev.Get()
			if grid.Valid() {
				grid.Repaint()
			}
		})

		// Floating inline cell editor (mounted only while editing a cell).
		ui.Show(func() bool { return st.editing.Get().active }, func() {
			ed0 := st.editing.Peek()
			textAlign := s.Start
			if ed0.centered {
				textAlign = s.Center
			}
			input := ui.TextInputBase(st.editDraft)
			weightAttr := s.Attr{}
			if ed0.bold {
				weightAttr = s.FontWeight(s.Semibold)
			}
			input.Label(loc.EditorCSVName()).
				Style(
					s.Position(s.Absolute),
					s.Dynamic(func() s.Attr {
						r := st.editing.Get().rect
						return s.Of(s.Left(s.Length(r.X)), s.Top(s.Length(r.Y)), s.Width(s.Length(r.W)), s.Height(s.Length(r.H)))
					}),
					s.Padding(0, csvCellPadX-2),
					s.Align(s.Center),
					s.Background(canvas),
					s.BorderWidth(2),
					s.BorderColor(csvActiveBorder),
					s.Radius(1),
					s.Font("monospace"),
					s.FontSize(st.fontSize),
					weightAttr,
					s.TextColor(ed0.fg),
					s.TextAlign(textAlign),
					s.Overflow(s.Clip),
				).
				OnFocus(func(in bool) {
					if !in && st.editing.Peek().active {
						st.commitEdit(st.editDraft.Peek(), false)
					}
				})
			input.OnTextKey(func(k ui.TextKey) bool {
				switch k.Key {
				case ui.KeyEscape:
					if k.Mods == 0 {
						st.cancelEdit(true)
						return true
					}
				case ui.KeyEnter:
					if k.Mods == 0 || k.Mods == ui.Shift {
						cur := st.editing.Peek()
						st.commitEdit(k.Text(), true)
						if k.Mods == ui.Shift {
							st.selectCell(max(0, cur.row-1), cur.col, false)
						} else if st.table != nil && cur.row+1 < st.displayRowCount() {
							st.selectCell(cur.row+1, cur.col, false)
						}
						return true
					}
				case ui.KeyTab:
					if k.Mods == 0 || k.Mods == ui.Shift {
						st.commitEdit(k.Text(), true)
						st.moveTab(k.Mods == ui.Shift)
						return true
					}
				}
				return false
			})
			input.Focus()
			input.SetTextSelection(0, utf8.RuneCountInString(st.editDraft.Peek()))
		})
	})

	if a.tabs.active.Peek() == g {
		st.focus()
	}
}

func (a *app) csvStatusText(d *document) string {
	if d == nil {
		return ""
	}
	st := d.ensureCSV()
	st.rev.Get()
	if st.table == nil {
		return ""
	}
	r0, c0, r1, c1, ok := st.selectionBounds()
	if !ok {
		return loc.CsvStatusSummary(strconv.Itoa(st.table.DataRowCount()), strconv.Itoa(st.table.Cols))
	}
	rows := r1 - r0 + 1
	cols := c1 - c0 + 1
	if rows > 1 || cols > 1 {
		return loc.CsvStatusSelection(strconv.Itoa(rows), strconv.Itoa(cols))
	}
	if r0 == 0 {
		return loc.CsvStatusHeaderCell(strconv.Itoa(c0 + 1))
	}
	return loc.CsvStatusCell(strconv.Itoa(r0), strconv.Itoa(c0+1))
}
