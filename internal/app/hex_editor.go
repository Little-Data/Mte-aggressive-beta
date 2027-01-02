package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/filesearch"
	"mte/internal/hexdoc"
	"mte/internal/loc"
	"mte/internal/pagedfile"
	"mte/internal/pathutil"
)

const (
	hexDefaultFontSize      = float32(13)
	hexDefaultBytesPerRow   = 16
	hexMinBytesPerRow       = 1
	hexMaxBytesPerRow       = 512
	hexDefaultBytesPerGroup = 8
	hexMaxClipboardBytes    = 16 << 20 // 16 MiB clipboard guard for huge files
	hexMaxCachedMatches     = 10_000
	hexSectionGap           = float32(18)
	hexGutterPadX           = float32(12)
	hexCornerGearWidth      = float32(26)
	hexInspectorPanelWidth  = float32(268)
)

type hexColorPair struct {
	light s.Color
	dark  s.Color
}

func (c hexColorPair) pick(dark bool) s.Color {
	if dark {
		return c.dark
	}
	return c.light
}

// Semantic byte color palette (inspired by VS Code's "Hex Editor with Colors"),
// tuned for strong legibility in both light and dark themes without consuming
// MyGo's bounded global style.LightDark token table.
var hexByteClassColors = [...]hexColorPair{
	hexdoc.ByteNull:       {s.RGBA(120, 126, 138, 0.52), s.RGBA(140, 148, 162, 0.45)}, // muted null
	hexdoc.ByteWhitespace: {s.RGB(14, 116, 144), s.RGB(102, 194, 214)},                // cyan
	hexdoc.ByteControl:    {s.RGB(192, 57, 43), s.RGB(224, 108, 117)},                 // coral red
	hexdoc.ByteDigit:      {s.RGB(154, 103, 0), s.RGB(229, 192, 123)},                 // amber gold
	hexdoc.ByteAlpha:      {s.RGB(28, 125, 73), s.RGB(152, 195, 121)},                 // green
	hexdoc.BytePunct:      {s.RGB(29, 78, 216), s.RGB(97, 175, 239)},                  // blue
	hexdoc.ByteHigh:       {s.RGB(124, 58, 237), s.RGB(198, 120, 221)},                // violet
	hexdoc.ByteFF:         {s.RGB(194, 65, 12), s.RGB(209, 154, 102)},                 // warm orange
}

// 16-color rainbow palette indexed by high nibble (0x0_ .. 0xF_), matching
// "Hex Editor with Colors" rainbow mode.
var hexRainbowColors = [16]hexColorPair{
	{s.RGB(115, 121, 132), s.RGB(148, 156, 170)}, // 0x
	{s.RGB(185, 52, 52), s.RGB(229, 115, 115)},   // 1x
	{s.RGB(194, 65, 12), s.RGB(239, 138, 98)},    // 2x
	{s.RGB(180, 96, 0), s.RGB(236, 176, 98)},     // 3x
	{s.RGB(148, 114, 0), s.RGB(229, 199, 112)},   // 4x
	{s.RGB(92, 130, 18), s.RGB(180, 212, 114)},   // 5x
	{s.RGB(28, 128, 68), s.RGB(134, 206, 148)},   // 6x
	{s.RGB(15, 126, 112), s.RGB(102, 204, 188)},  // 7x
	{s.RGB(14, 116, 144), s.RGB(102, 194, 224)},  // 8x
	{s.RGB(29, 98, 202), s.RGB(114, 175, 245)},   // 9x
	{s.RGB(67, 78, 214), s.RGB(146, 158, 248)},   // Ax
	{s.RGB(114, 58, 214), s.RGB(184, 142, 246)},  // Bx
	{s.RGB(156, 46, 186), s.RGB(214, 132, 228)},  // Cx
	{s.RGB(186, 44, 136), s.RGB(234, 126, 190)},  // Dx
	{s.RGB(190, 44, 88), s.RGB(236, 118, 148)},   // Ex
	{s.RGB(172, 48, 36), s.RGB(240, 142, 108)},   // Fx
}

// Precomputed 256-step gradient palette (cool blue -> cyan -> green -> amber -> coral).
var hexGradientColors = func() [256]hexColorPair {
	type stop struct {
		pos        float64
		lr, lg, lb float64
		dr, dg, db float64
	}
	stops := []stop{
		{0.00, 110, 118, 134, 138, 146, 162},
		{0.20, 29, 96, 196, 102, 178, 244},
		{0.45, 16, 128, 126, 98, 206, 196},
		{0.68, 42, 134, 58, 152, 206, 124},
		{0.85, 176, 108, 8, 234, 190, 110},
		{1.00, 192, 52, 42, 234, 114, 118},
	}
	lerp := func(a, b, t float64) uint8 {
		return uint8(math.Round(a + (b-a)*t))
	}
	var out [256]hexColorPair
	for i := range 256 {
		p := float64(i) / 255.0
		st0, st1 := stops[0], stops[len(stops)-1]
		for k := 0; k+1 < len(stops); k++ {
			if p >= stops[k].pos && p <= stops[k+1].pos {
				st0, st1 = stops[k], stops[k+1]
				break
			}
		}
		t := 0.0
		if st1.pos > st0.pos {
			t = (p - st0.pos) / (st1.pos - st0.pos)
		}
		out[i] = hexColorPair{
			light: s.RGB(lerp(st0.lr, st1.lr, t), lerp(st0.lg, st1.lg, t), lerp(st0.lb, st1.lb, t)),
			dark:  s.RGB(lerp(st0.dr, st1.dr, t), lerp(st0.dg, st1.dg, t), lerp(st0.db, st1.db, t)),
		}
	}
	return out
}()

var (
	hexHeaderBG          = s.LightDark(s.RGBA(0, 0, 0, 0.035), s.RGBA(255, 255, 255, 0.035))
	hexGutterBG          = s.LightDark(s.RGBA(0, 0, 0, 0.025), s.RGBA(255, 255, 255, 0.02))
	hexSeparatorColor    = s.LightDark(s.RGBA(0, 0, 0, 0.13), s.RGBA(255, 255, 255, 0.12))
	hexHeaderLineColor   = s.LightDark(s.RGBA(0, 0, 0, 0.20), s.RGBA(255, 255, 255, 0.20))
	hexActiveRowBG       = s.LightDark(s.RGBA(0, 0, 0, 0.032), s.RGBA(255, 255, 255, 0.035))
	hexHeaderActiveBG    = s.LightDark(s.RGBA(37, 99, 235, 0.14), s.RGBA(96, 165, 250, 0.18))
	hexSelBG             = s.LightDark(s.RGBA(37, 99, 235, 0.20), s.RGBA(96, 165, 250, 0.24))
	hexSelPairBG         = s.LightDark(s.RGBA(37, 99, 235, 0.11), s.RGBA(96, 165, 250, 0.13))
	hexSelBlurBG         = s.LightDark(s.RGBA(0, 0, 0, 0.08), s.RGBA(255, 255, 255, 0.09))
	hexCursorBorder      = s.LightDark(s.RGB(37, 99, 235), s.RGB(96, 165, 250))
	hexPendingBG         = s.LightDark(s.RGBA(217, 119, 6, 0.25), s.RGBA(245, 158, 11, 0.30))
	hexPendingBorder     = s.LightDark(s.RGB(180, 83, 9), s.RGB(251, 191, 36))
	hexMatchBG           = s.LightDark(s.RGBA(234, 179, 8, 0.26), s.RGBA(234, 179, 8, 0.25))
	hexCurrentMatchBG    = s.LightDark(s.RGBA(234, 88, 12, 0.34), s.RGBA(249, 115, 22, 0.42))
	hexCurrentMatchEdge  = s.LightDark(s.RGB(194, 65, 12), s.RGB(251, 146, 60))
	hexInspectorHeaderBG = s.LightDark(s.RGBA(0, 0, 0, 0.03), s.RGBA(255, 255, 255, 0.03))

	// Zero-token color pairs (do not consume style.LightDark global slots).
	hexHoverPair      = hexColorPair{s.RGBA(0, 0, 0, 0.07), s.RGBA(255, 255, 255, 0.09)}
	hexUnsavedBGPair  = hexColorPair{s.RGBA(217, 119, 6, 0.14), s.RGBA(245, 158, 11, 0.18)}
	hexUnsavedBarPair = hexColorPair{s.RGB(217, 119, 6), s.RGB(251, 191, 36)}
)

// hexModel is the shared byte-level document backing one or more split hex
// editor views of the same file. It owns the pagedfile.Document lifecycle via
// reference counting so the underlying OS handle is released once the last
// view closes.
type hexModel struct {
	doc      *pagedfile.Document
	path     string
	version  *ui.Signal[uint64]
	saving   *ui.Signal[bool]
	diverged bool
	refs     int
}

func newHexModel(path string, doc *pagedfile.Document) *hexModel {
	return &hexModel{
		doc:     doc,
		path:    path,
		version: ui.NewSignal(doc.Version()),
		saving:  ui.NewSignal(false),
		refs:    1,
	}
}

func (m *hexModel) retain() {
	if m != nil {
		m.refs++
	}
}

func (m *hexModel) release() {
	if m == nil {
		return
	}
	m.refs--
	if m.refs <= 0 && m.doc != nil {
		_ = m.doc.Close()
		m.doc = nil
	}
}

func (m *hexModel) size() int64 {
	if m == nil || m.doc == nil {
		return 0
	}
	return m.doc.Len()
}

func (m *hexModel) modified() bool {
	return m != nil && m.doc != nil && (m.diverged || m.doc.Modified())
}

func (m *hexModel) canUndo() bool {
	return m != nil && m.doc != nil && m.doc.CanUndo()
}

func (m *hexModel) canRedo() bool {
	return m != nil && m.doc != nil && m.doc.CanRedo()
}

func (m *hexModel) bumpVersion() {
	if m == nil || m.version == nil {
		return
	}
	if m.doc != nil {
		m.version.Set(m.doc.Version())
	}
	m.version.Notify()
}

func loadHexDocument(ctx context.Context, _ *app, req fileLoadRequest) (*document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pdoc, err := pagedfile.OpenDocument(req.path, pagedfile.DocumentOptions{
		Encoding: pagedfile.EncodingUTF8,
	})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		_ = pdoc.Close()
		return nil, err
	}
	model := newHexModel(req.path, pdoc)
	doc := &document{
		path:       req.path,
		hexModel:   model,
		editorKind: ui.NewSignal(editorHex),
		rendered:   ui.NewSignal(false),
	}
	doc.hex = newHexEditorState(doc, model)
	return doc, nil
}

type hexPaneKind uint8

const (
	hexPaneHex hexPaneKind = iota
	hexPaneASCII
)

type hexHitKind uint8

const (
	hexHitEmpty hexHitKind = iota
	hexHitCorner
	hexHitHeader
	hexHitOffset
	hexHitHexByte
	hexHitASCIIByte
	hexHitVScroll
	hexHitHScroll
)

type hexHit struct {
	kind   hexHitKind
	offset int64
	row    int64
	col    int
}

type hexDragKind uint8

const (
	hexDragNone hexDragKind = iota
	hexDragHex
	hexDragASCII
	hexDragVScroll
	hexDragHScroll
)

type hexMatch struct {
	start int64
	end   int64
}

type hexEditorState struct {
	doc   *document
	model *hexModel

	cursor   int64
	anchor   int64
	hasRange bool
	pane     hexPaneKind

	nibblePending bool
	nibbleHigh    byte
	nibbleOffset  int64

	insertMode         *ui.Signal[bool]
	bytesPerRow        *ui.Signal[int]
	bytesPerGroup      *ui.Signal[int]
	showDecodedText    *ui.Signal[bool]
	decodedEncoding    *ui.Signal[hexdoc.DecodedEncoding]
	renderControlChars *ui.Signal[bool]
	defaultCopyType    *ui.Signal[hexdoc.CopyFormat]
	offsetDecimal      *ui.Signal[bool]
	colorScheme        *ui.Signal[hexdoc.ColorScheme]
	showInspector      *ui.Signal[bool]
	bigEndian          *ui.Signal[bool]

	scrollRow float64
	scrollX   float32
	viewW     float32
	viewH     float32

	fontSize         float32
	charW            float32
	charMeasuredFont float32
	rowH             float32
	headerH          float32

	focused          bool
	dragKind         hexDragKind
	scrollGrabOffset float32
	hoverVScroll     bool
	hoverHScroll     bool
	hoverActive      bool
	hoverOffset      int64

	rev    *ui.Signal[uint64]
	gridEl ui.Element
	appRef *app
	ctx    *ui.Context

	// Built-in streaming Find & Replace bar state.
	findOpen           *ui.Signal[bool]
	findReplacing      *ui.Signal[bool]
	findQuery          *ui.Signal[string]
	findReplacement    *ui.Signal[string]
	findModeHex        *ui.Signal[bool]
	findCase           *ui.Signal[bool]
	findRegex          *ui.Signal[bool]
	findInvalid        *ui.Signal[bool]
	findReplaceInvalid *ui.Signal[bool]
	findSearching      *ui.Signal[bool]
	findStatus         *ui.Signal[string]
	findMatches        []hexMatch
	findTruncated      bool
	findCurrent        int
	findGen            uint64
	findCancel         context.CancelFunc
	findHistory        []string
	findHistoryIdx     int
	findInput          *ui.TextInputElement
	replaceInput       *ui.TextInputElement

	// Non-zero byte scanner cancellation.
	nonZeroGen    uint64
	nonZeroCancel context.CancelFunc

	// Go-to-offset bar state.
	gotoOpen  *ui.Signal[bool]
	gotoDraft *ui.Signal[string]
	gotoError *ui.Signal[string]
	gotoInput *ui.TextInputElement

	// Select-between-offsets bar state.
	selectOpen  *ui.Signal[bool]
	selectDraft *ui.Signal[string]
	selectError *ui.Signal[string]
	selectInput *ui.TextInputElement

	// Fill-selection bar state.
	fillOpen  *ui.Signal[bool]
	fillDraft *ui.Signal[string]
	fillError *ui.Signal[string]
	fillInput *ui.TextInputElement

	// Quick view settings popover state (top-left gear icon, matching VS Code).
	settingsOpen     *ui.Signal[bool]
	settingsBPRDraft *ui.Signal[string]
	settingsBPRError *ui.Signal[bool]

	// Data Inspector bidirectional inline editing state.
	inspectEditField *ui.Signal[hexdoc.InspectorField]
	inspectEditDraft *ui.Signal[string]
	inspectEditError *ui.Signal[string]

	// Reusable scratch buffer for viewport drawing (avoids per-frame allocs).
	drawBuf []byte
}

func newHexEditorState(d *document, m *hexModel) *hexEditorState {
	st := &hexEditorState{
		doc:                d,
		model:              m,
		insertMode:         ui.NewSignal(false),
		bytesPerRow:        ui.NewSignal(hexDefaultBytesPerRow),
		bytesPerGroup:      ui.NewSignal(hexDefaultBytesPerGroup),
		showDecodedText:    ui.NewSignal(true),
		decodedEncoding:    ui.NewSignal(hexdoc.DecodedASCII),
		renderControlChars: ui.NewSignal(false),
		defaultCopyType:    ui.NewSignal(hexdoc.CopyHex),
		offsetDecimal:      ui.NewSignal(false),
		colorScheme:        ui.NewSignal(hexdoc.ColorSchemeCategories),
		showInspector:      ui.NewSignal(true),
		bigEndian:          ui.NewSignal(false),
		fontSize:           hexDefaultFontSize,
		charW:              hexDefaultFontSize * 0.62,
		rev:                ui.NewSignal[uint64](0),
		findOpen:           ui.NewSignal(false),
		findReplacing:      ui.NewSignal(false),
		findQuery:          ui.NewSignal(""),
		findReplacement:    ui.NewSignal(""),
		findModeHex:        ui.NewSignal(true),
		findCase:           ui.NewSignal(false),
		findRegex:          ui.NewSignal(false),
		findInvalid:        ui.NewSignal(false),
		findReplaceInvalid: ui.NewSignal(false),
		findSearching:      ui.NewSignal(false),
		findStatus:         ui.NewSignal(""),
		findCurrent:        -1,
		findHistoryIdx:     -1,
		gotoOpen:           ui.NewSignal(false),
		gotoDraft:          ui.NewSignal(""),
		gotoError:          ui.NewSignal(""),
		selectOpen:         ui.NewSignal(false),
		selectDraft:        ui.NewSignal(""),
		selectError:        ui.NewSignal(""),
		fillOpen:           ui.NewSignal(false),
		fillDraft:          ui.NewSignal("00"),
		fillError:          ui.NewSignal(""),
		settingsOpen:       ui.NewSignal(false),
		settingsBPRDraft:   ui.NewSignal(strconv.Itoa(hexDefaultBytesPerRow)),
		settingsBPRError:   ui.NewSignal(false),
		inspectEditField:   ui.NewSignal(hexdoc.FieldNone),
		inspectEditDraft:   ui.NewSignal(""),
		inspectEditError:   ui.NewSignal(""),
	}
	st.updateMetrics()
	return st
}

func (st *hexEditorState) cloneFor(d *document) *hexEditorState {
	next := newHexEditorState(d, st.model)
	next.cursor = st.cursor
	next.anchor = st.anchor
	next.hasRange = st.hasRange
	next.pane = st.pane
	next.insertMode.Set(st.insertMode.Peek())
	next.bytesPerRow.Set(st.bytesPerRow.Peek())
	next.settingsBPRDraft.Set(strconv.Itoa(st.bpr()))
	next.bytesPerGroup.Set(st.bytesPerGroup.Peek())
	next.showDecodedText.Set(st.showDecodedText.Peek())
	next.decodedEncoding.Set(st.decodedEncoding.Peek())
	next.renderControlChars.Set(st.renderControlChars.Peek())
	next.defaultCopyType.Set(st.defaultCopyType.Peek())
	next.offsetDecimal.Set(st.offsetDecimal.Peek())
	next.colorScheme.Set(st.colorScheme.Peek())
	next.showInspector.Set(st.showInspector.Peek())
	next.bigEndian.Set(st.bigEndian.Peek())
	next.scrollRow = st.scrollRow
	next.scrollX = st.scrollX
	next.fontSize = st.fontSize
	next.charW = st.charW
	next.charMeasuredFont = st.charMeasuredFont
	next.updateMetrics()
	return next
}

func (st *hexEditorState) dispose() {
	if st == nil {
		return
	}
	st.cancelSearch()
	if st.nonZeroCancel != nil {
		st.nonZeroCancel()
		st.nonZeroCancel = nil
	}
}

func (st *hexEditorState) bump() {
	if st == nil || st.rev == nil {
		return
	}
	st.rev.Set(st.rev.Peek() + 1)
}

func (st *hexEditorState) focus() bool {
	if st == nil || !st.gridEl.Valid() {
		return false
	}
	st.gridEl.Focus()
	return true
}

func (st *hexEditorState) setFontSize(size float32) {
	if size < 10 {
		size = 10
	} else if size > 32 {
		size = 32
	}
	if st.fontSize == size {
		return
	}
	st.fontSize = size
	st.charW = size * 0.62
	st.charMeasuredFont = 0
	st.updateMetrics()
	st.clampScroll()
	st.bump()
}

func (st *hexEditorState) updateMetrics() {
	st.rowH = max(20, float32(math.Round(float64(st.fontSize*1.65))))
	st.headerH = max(24, st.rowH+4)
}

func (st *hexEditorState) bpr() int {
	if st == nil || st.bytesPerRow == nil {
		return hexDefaultBytesPerRow
	}
	v := st.bytesPerRow.Peek()
	if v < hexMinBytesPerRow || v > hexMaxBytesPerRow {
		return hexDefaultBytesPerRow
	}
	return v
}

func (st *hexEditorState) bpg() int {
	if st == nil || st.bytesPerGroup == nil {
		return hexDefaultBytesPerGroup
	}
	v := st.bytesPerGroup.Peek()
	if v != 1 && v != 2 && v != 4 && v != 8 && v != 16 {
		return hexDefaultBytesPerGroup
	}
	return v
}

func (st *hexEditorState) size() int64 {
	if st == nil || st.model == nil {
		return 0
	}
	return st.model.size()
}

func (st *hexEditorState) maxCursorOffset() int64 {
	sz := st.size()
	if sz == 0 {
		return 0
	}
	if st.insertMode.Peek() {
		return sz
	}
	return sz - 1
}

func (st *hexEditorState) totalRows() int64 {
	bpr := int64(st.bpr())
	sz := st.size()
	if sz == 0 {
		return 1
	}
	rows := (sz + bpr - 1) / bpr
	if st.insertMode.Peek() && sz%bpr == 0 {
		rows++
	}
	return max(int64(1), rows)
}

func (st *hexEditorState) offsetDigits() int {
	return hexdoc.OffsetDigits(st.size())
}

// Geometry helpers (all X coordinates are in content space before scrollX,
// except gutterW which stays pinned on the left).
type hexLayoutMetrics struct {
	gutterW     float32
	hexStartX   float32 // relative to content left (after gutter)
	byteStepX   float32 // pitch per byte in hex area
	groupExtraX float32 // extra gap between visual byte groups
	groupSize   int
	hexWidth    float32
	showASCII   bool
	asciiStartX float32 // relative to content left (after gutter)
	asciiWidth  float32
	contentW    float32
	digits      int
	bpr         int
}

func (st *hexEditorState) layout() hexLayoutMetrics {
	bpr := st.bpr()
	bpg := st.bpg()
	digits := st.offsetDigits()
	gutterChars := digits
	if st.offsetDecimal.Peek() {
		gutterChars = max(10, digits+2)
	}
	cw := max(float32(6), st.charW)
	gutterW := max(float32(gutterChars)*cw+hexGutterPadX*2, hexCornerGearWidth+cw*6+hexGutterPadX)

	// Grouping layout:
	// - When bpg == 1, bytes are evenly spaced with an optional 8-byte visual hairline.
	// - When bpg > 1 (2, 4, 8, 16), intra-group spacing is tight and each group gets extra separation.
	byteStepX := cw * 2.8
	groupExtraX := cw * 1.0
	effectiveGroup := bpg
	if bpg == 1 {
		byteStepX = cw * 3.0
		groupExtraX = 0
		effectiveGroup = 1
	} else if bpg >= bpr {
		groupExtraX = 0
	}
	groups := 0
	if effectiveGroup > 1 && groupExtraX > 0 {
		groups = (bpr - 1) / effectiveGroup
	}
	hexStartX := hexGutterPadX
	hexWidth := float32(bpr-1)*byteStepX + cw*2 + float32(groups)*groupExtraX

	showASCII := st.showDecodedText.Peek()
	asciiStartX := hexStartX + hexWidth + hexSectionGap
	asciiWidth := float32(0)
	contentW := hexStartX + hexWidth + hexGutterPadX
	if showASCII {
		asciiWidth = float32(bpr) * cw
		contentW = asciiStartX + asciiWidth + hexGutterPadX
	}
	return hexLayoutMetrics{
		gutterW:     gutterW,
		hexStartX:   hexStartX,
		byteStepX:   byteStepX,
		groupExtraX: groupExtraX,
		groupSize:   effectiveGroup,
		hexWidth:    hexWidth,
		showASCII:   showASCII,
		asciiStartX: asciiStartX,
		asciiWidth:  asciiWidth,
		contentW:    contentW,
		digits:      digits,
		bpr:         bpr,
	}
}

func (m hexLayoutMetrics) hexByteX(col int) float32 {
	extra := float32(0)
	if m.groupSize > 1 && m.groupExtraX > 0 {
		extra = float32(col/m.groupSize) * m.groupExtraX
	}
	return m.hexStartX + float32(col)*m.byteStepX + extra
}

func (m hexLayoutMetrics) asciiByteX(col int) float32 {
	if !m.showASCII || m.bpr <= 0 {
		return m.asciiStartX
	}
	return m.asciiStartX + float32(col)*max(float32(6), m.asciiWidth/float32(m.bpr))
}

func (st *hexEditorState) viewportSize() (vw, vh float32) {
	m := st.layout()
	vw = max(0, st.viewW-m.gutterW)
	vh = max(0, st.viewH-st.headerH)
	return vw, vh
}

func (st *hexEditorState) visibleRows() float64 {
	_, vh := st.viewportSize()
	if vh <= 0 || st.rowH <= 0 {
		return 1
	}
	return float64(vh) / float64(st.rowH)
}

func (st *hexEditorState) maxScrollRow() float64 {
	maxRow := float64(st.totalRows()) - st.visibleRows()
	if maxRow < 0 {
		return 0
	}
	return maxRow
}

func (st *hexEditorState) maxScrollX() float32 {
	vw, _ := st.viewportSize()
	m := st.layout()
	return max(0, m.contentW-vw)
}

func (st *hexEditorState) clampScroll() {
	maxR := st.maxScrollRow()
	if st.scrollRow < 0 {
		st.scrollRow = 0
	} else if st.scrollRow > maxR {
		st.scrollRow = maxR
	}
	maxX := st.maxScrollX()
	if st.scrollX < 0 {
		st.scrollX = 0
	} else if st.scrollX > maxX {
		st.scrollX = maxX
	}
}

func (st *hexEditorState) setScroll(x float32, row float64) bool {
	prevX, prevR := st.scrollX, st.scrollRow
	st.scrollX = x
	st.scrollRow = row
	st.clampScroll()
	if st.scrollX == prevX && st.scrollRow == prevR {
		return false
	}
	st.bump()
	return true
}

func (st *hexEditorState) clampCursor() {
	maxOff := st.maxCursorOffset()
	if st.cursor < 0 {
		st.cursor = 0
	} else if st.cursor > maxOff {
		st.cursor = maxOff
	}
	if st.anchor < 0 {
		st.anchor = 0
	} else if st.anchor > maxOff {
		st.anchor = maxOff
	}
	if st.size() == 0 {
		st.hasRange = false
	}
	if !st.showDecodedText.Peek() && st.pane == hexPaneASCII {
		st.pane = hexPaneHex
	}
}

func (st *hexEditorState) clearNibble() {
	st.nibblePending = false
	st.nibbleHigh = 0
	st.nibbleOffset = 0
}

func (st *hexEditorState) ensureOffsetVisible(off int64) {
	if off < 0 {
		off = 0
	}
	row := float64(off / int64(st.bpr()))
	vis := st.visibleRows()
	if vis < 1 {
		vis = 1
	}
	if row < st.scrollRow {
		st.scrollRow = row
	} else if row+1 > st.scrollRow+vis {
		st.scrollRow = row + 1 - vis
	}
	st.clampScroll()
}

func (st *hexEditorState) centerOffset(off int64) {
	if off < 0 {
		off = 0
	}
	row := float64(off / int64(st.bpr()))
	vis := st.visibleRows()
	st.scrollRow = row - vis/2 + 0.5
	st.clampScroll()
}

func (st *hexEditorState) moveCursor(off int64, extend bool) {
	st.clearNibble()
	st.cancelInspectorEdit()
	maxOff := st.maxCursorOffset()
	if off < 0 {
		off = 0
	} else if off > maxOff {
		off = maxOff
	}
	if extend {
		if !st.hasRange {
			st.anchor = st.cursor
			st.hasRange = true
		}
		st.cursor = off
		if st.anchor == st.cursor {
			st.hasRange = false
		}
	} else {
		st.cursor = off
		st.anchor = off
		st.hasRange = false
	}
	st.ensureOffsetVisible(st.cursor)
	st.bump()
}

func (st *hexEditorState) selectRange(start, end int64) {
	st.clearNibble()
	st.cancelInspectorEdit()
	sz := st.size()
	if sz == 0 {
		st.cursor, st.anchor, st.hasRange = 0, 0, false
		st.bump()
		return
	}
	start = max(int64(0), min(start, sz-1))
	end = max(int64(0), min(end, sz-1))
	st.anchor = start
	st.cursor = end
	st.hasRange = start != end
	st.ensureOffsetVisible(start)
	st.bump()
}

func (st *hexEditorState) selectAll() {
	sz := st.size()
	if sz == 0 {
		return
	}
	st.clearNibble()
	st.cancelInspectorEdit()
	st.anchor = 0
	st.cursor = sz - 1
	st.hasRange = sz > 1
	st.bump()
}

// selectionRange returns the inclusive byte range [start, end] currently
// selected (or the single byte under the cursor when no multi-byte selection
// is active). ok is false only when the file is empty or cursor is at EOF.
func (st *hexEditorState) selectionRange() (start, end int64, ok bool) {
	sz := st.size()
	if sz == 0 {
		return 0, 0, false
	}
	if st.hasRange {
		a, b := st.anchor, st.cursor
		if a > b {
			a, b = b, a
		}
		if a >= sz {
			return 0, 0, false
		}
		if b >= sz {
			b = sz - 1
		}
		return a, b, true
	}
	if st.cursor < 0 || st.cursor >= sz {
		return 0, 0, false
	}
	return st.cursor, st.cursor, true
}

func (st *hexEditorState) inspectBytes() []byte {
	sz := st.size()
	if sz == 0 || st.model == nil || st.model.doc == nil {
		return nil
	}
	// Align with VS Code Hex Editor: when a multi-byte selection is active,
	// inspect the selected bytes (capped at 16 bytes for GUID/64-bit types);
	// otherwise inspect up to 16 bytes starting at the active cursor offset.
	off := st.cursor
	maxLen := int64(16)
	if st.hasRange {
		start, end, ok := st.selectionRange()
		if !ok {
			return nil
		}
		off = start
		maxLen = min(int64(16), end-start+1)
	}
	if off >= sz {
		return nil
	}
	n := int(min(maxLen, sz-off))
	buf := make([]byte, n)
	got, err := st.model.doc.ReadAt(buf, off)
	if err != nil && err != io.EOF {
		return nil
	}
	return buf[:got]
}

// --- Data Inspector Bidirectional Editing ---

func (st *hexEditorState) startInspectorEdit(field hexdoc.InspectorField, currentValue string) {
	if !field.Editable() || st.model == nil || st.model.saving.Peek() || st.size() == 0 {
		return
	}
	st.inspectEditError.Set("")
	st.inspectEditDraft.Set(currentValue)
	st.inspectEditField.Set(field)
}

func (st *hexEditorState) cancelInspectorEdit() {
	if st.inspectEditField == nil || st.inspectEditField.Peek() == hexdoc.FieldNone {
		return
	}
	st.inspectEditField.Set(hexdoc.FieldNone)
	st.inspectEditError.Set("")
}

func (st *hexEditorState) commitInspectorEdit() bool {
	field := st.inspectEditField.Peek()
	if field == hexdoc.FieldNone || st.model == nil || st.model.doc == nil || st.model.saving.Peek() {
		return false
	}
	encoded, err := hexdoc.EncodeInspectorValue(field, st.inspectEditDraft.Peek(), st.bigEndian.Peek())
	if err != nil {
		st.inspectEditError.Set(loc.HexInspectorEditInvalid())
		return false
	}
	doc := st.model.doc
	off := st.cursor
	if st.hasRange {
		start, _, ok := st.selectionRange()
		if !ok {
			return false
		}
		off = start
	}
	if off < 0 {
		off = 0
	}
	sz := doc.Len()
	if off+int64(len(encoded)) > sz {
		// Overwrite available bytes and append remaining if editing near EOF.
		pt := doc.PieceTable()
		pt.BeginUndoGroup()
		avail := max(int64(0), sz-off)
		if avail > 0 {
			if err := doc.Overwrite(off, encoded[:avail]); err != nil {
				pt.EndUndoGroup()
				st.inspectEditError.Set(err.Error())
				return false
			}
		}
		if err := doc.Insert(sz, encoded[avail:]); err != nil {
			pt.EndUndoGroup()
			st.inspectEditError.Set(err.Error())
			return false
		}
		pt.EndUndoGroup()
	} else {
		if err := doc.Overwrite(off, encoded); err != nil {
			st.inspectEditError.Set(err.Error())
			return false
		}
	}
	st.inspectEditField.Set(hexdoc.FieldNone)
	st.inspectEditError.Set("")
	st.afterModelMutation(off)
	return true
}

// --- Byte-level Editing Operations ---

func (st *hexEditorState) afterModelMutation(nextCursor int64) {
	st.clearNibble()
	if st.model != nil {
		st.model.bumpVersion()
	}
	st.cursor = nextCursor
	st.anchor = nextCursor
	st.hasRange = false
	st.clampCursor()
	st.ensureOffsetVisible(st.cursor)
	st.clampScroll()
	st.bump()
	if st.findOpen.Peek() && st.findQuery.Peek() != "" {
		st.rerunSearchLater()
	}
}

func (st *hexEditorState) setBytesPerRow(n int) {
	if n < hexMinBytesPerRow || n > hexMaxBytesPerRow {
		return
	}
	if st.settingsBPRDraft != nil {
		st.settingsBPRDraft.Set(strconv.Itoa(n))
	}
	if st.settingsBPRError != nil {
		st.settingsBPRError.Set(false)
	}
	if st.bytesPerRow.Peek() == n {
		return
	}
	st.bytesPerRow.Set(n)
	st.ensureOffsetVisible(st.cursor)
	st.clampScroll()
	st.bump()
}

func (st *hexEditorState) toggleQuickSettings() {
	if st.settingsOpen.Peek() {
		st.closeQuickSettings()
		return
	}
	st.findOpen.Set(false)
	st.gotoOpen.Set(false)
	st.selectOpen.Set(false)
	st.fillOpen.Set(false)
	st.settingsBPRDraft.Set(strconv.Itoa(st.bpr()))
	st.settingsBPRError.Set(false)
	st.settingsOpen.Set(true)
}

func (st *hexEditorState) closeQuickSettings() {
	if st.settingsOpen == nil || !st.settingsOpen.Peek() {
		return
	}
	st.settingsOpen.Set(false)
	st.settingsBPRError.Set(false)
	st.focus()
}

func (st *hexEditorState) commitQuickSettingsBPR() bool {
	raw := strings.TrimSpace(st.settingsBPRDraft.Peek())
	n, err := strconv.Atoi(raw)
	if err != nil || n < hexMinBytesPerRow || n > hexMaxBytesPerRow {
		st.settingsBPRError.Set(true)
		return false
	}
	st.settingsBPRError.Set(false)
	st.setBytesPerRow(n)
	return true
}

func (st *hexEditorState) setBytesPerGroup(n int) {
	if n != 1 && n != 2 && n != 4 && n != 8 && n != 16 {
		return
	}
	if st.bytesPerGroup.Peek() == n {
		return
	}
	st.bytesPerGroup.Set(n)
	st.clampScroll()
	st.bump()
}

func (st *hexEditorState) toggleDecodedText() {
	next := !st.showDecodedText.Peek()
	st.showDecodedText.Set(next)
	if !next && st.pane == hexPaneASCII {
		st.pane = hexPaneHex
	}
	st.clampScroll()
	st.bump()
}

func (st *hexEditorState) toggleOffsetRadix() {
	st.offsetDecimal.Set(!st.offsetDecimal.Peek())
	st.clampScroll()
	st.bump()
}

func (st *hexEditorState) setColorScheme(scheme hexdoc.ColorScheme) {
	norm := hexdoc.NormalizeColorScheme(string(scheme))
	if st.colorScheme.Peek() == norm {
		return
	}
	st.colorScheme.Set(norm)
	st.bump()
}

func (st *hexEditorState) setDecodedEncoding(enc hexdoc.DecodedEncoding) {
	norm := hexdoc.NormalizeDecodedEncoding(string(enc))
	if st.decodedEncoding.Peek() == norm {
		return
	}
	st.decodedEncoding.Set(norm)
	st.bump()
}

func (st *hexEditorState) toggleRenderControlChars() {
	st.renderControlChars.Set(!st.renderControlChars.Peek())
	st.bump()
}

func (st *hexEditorState) cycleColorScheme() {
	switch st.colorScheme.Peek() {
	case hexdoc.ColorSchemeCategories:
		st.setColorScheme(hexdoc.ColorSchemeDimZeros)
	case hexdoc.ColorSchemeDimZeros:
		st.setColorScheme(hexdoc.ColorSchemeRainbow)
	case hexdoc.ColorSchemeRainbow:
		st.setColorScheme(hexdoc.ColorSchemeGradient)
	case hexdoc.ColorSchemeGradient:
		st.setColorScheme(hexdoc.ColorSchemeNone)
	default:
		st.setColorScheme(hexdoc.ColorSchemeCategories)
	}
}

func (st *hexEditorState) toggleInsertMode() {
	st.clearNibble()
	st.insertMode.Set(!st.insertMode.Peek())
	st.clampCursor()
	st.clampScroll()
	st.bump()
}

func (st *hexEditorState) toggleInspector() {
	st.showInspector.Set(!st.showInspector.Peek())
	st.bump()
}

func (st *hexEditorState) toggleEndian() {
	st.bigEndian.Set(!st.bigEndian.Peek())
	st.bump()
}

func parseHexDigit(r rune) (byte, bool) {
	switch {
	case r >= '0' && r <= '9':
		return byte(r - '0'), true
	case r >= 'a' && r <= 'f':
		return byte(r-'a') + 10, true
	case r >= 'A' && r <= 'F':
		return byte(r-'A') + 10, true
	default:
		return 0, false
	}
}

func (st *hexEditorState) typeText(text string) {
	if text == "" || st.model == nil || st.model.doc == nil || st.model.saving.Peek() {
		return
	}
	if st.pane == hexPaneASCII {
		var payload []byte
		for _, r := range text {
			if r >= 0x20 && r <= 0x7E {
				payload = append(payload, byte(r))
			}
		}
		if len(payload) == 0 {
			return
		}
		st.applyByteInput(payload, st.insertMode.Peek())
		return
	}
	// Hex pane: consume hex digits two nibbles at a time.
	for _, r := range text {
		nib, ok := parseHexDigit(r)
		if !ok {
			continue
		}
		st.typeHexNibble(nib)
	}
}

func (st *hexEditorState) typeHexNibble(nib byte) {
	if st.model == nil || st.model.doc == nil || st.model.saving.Peek() {
		return
	}
	doc := st.model.doc
	sz := doc.Len()
	ins := st.insertMode.Peek()

	if !st.nibblePending || st.nibbleOffset != st.cursor {
		// First (high) nibble.
		if st.hasRange {
			start, end, ok := st.selectionRange()
			if ok && end > start {
				pt := doc.PieceTable()
				pt.BeginUndoGroup()
				if err := doc.Delete(start, end-start+1); err != nil {
					pt.EndUndoGroup()
					return
				}
				if err := doc.Insert(start, []byte{nib << 4}); err != nil {
					pt.EndUndoGroup()
					return
				}
				pt.EndUndoGroup()
				st.model.bumpVersion()
				st.cursor = start
				st.anchor = start
				st.hasRange = false
				st.nibblePending = true
				st.nibbleHigh = nib
				st.nibbleOffset = start
				st.ensureOffsetVisible(st.cursor)
				st.bump()
				return
			}
		}
		off := st.cursor
		if ins || off >= sz {
			if off > sz {
				off = sz
			}
			if err := doc.Insert(off, []byte{nib << 4}); err != nil {
				return
			}
		} else {
			var cur [1]byte
			_, _ = doc.ReadAt(cur[:], off)
			nextByte := (nib << 4) | (cur[0] & 0x0F)
			if err := doc.Overwrite(off, []byte{nextByte}); err != nil {
				return
			}
		}
		st.model.bumpVersion()
		st.cursor = off
		st.anchor = off
		st.hasRange = false
		st.nibblePending = true
		st.nibbleHigh = nib
		st.nibbleOffset = off
		st.ensureOffsetVisible(st.cursor)
		st.bump()
		return
	}

	// Second (low) nibble completes the byte and advances cursor.
	off := st.nibbleOffset
	finalByte := (st.nibbleHigh << 4) | (nib & 0x0F)
	if off < doc.Len() {
		if err := doc.Overwrite(off, []byte{finalByte}); err != nil {
			return
		}
		doc.PieceTable().MergeLastUndoSteps()
	}
	nextOff := off + 1
	if !ins && nextOff >= doc.Len() {
		nextOff = max(int64(0), doc.Len()-1)
	}
	st.afterModelMutation(nextOff)
}

func (st *hexEditorState) applyByteInput(payload []byte, ins bool) {
	if len(payload) == 0 || st.model == nil || st.model.doc == nil || st.model.saving.Peek() {
		return
	}
	doc := st.model.doc
	sz := doc.Len()

	if st.hasRange {
		start, end, ok := st.selectionRange()
		if ok {
			pt := doc.PieceTable()
			pt.BeginUndoGroup()
			if err := doc.Delete(start, end-start+1); err != nil {
				pt.EndUndoGroup()
				return
			}
			if err := doc.Insert(start, payload); err != nil {
				pt.EndUndoGroup()
				return
			}
			pt.EndUndoGroup()
			nextOff := start + int64(len(payload))
			if !ins && nextOff >= doc.Len() {
				nextOff = max(int64(0), doc.Len()-1)
			}
			st.afterModelMutation(nextOff)
			return
		}
	}

	off := st.cursor
	if ins || off >= sz {
		if off > sz {
			off = sz
		}
		if err := doc.Insert(off, payload); err != nil {
			return
		}
		nextOff := off + int64(len(payload))
		if !ins && nextOff >= doc.Len() {
			nextOff = max(int64(0), doc.Len()-1)
		}
		st.afterModelMutation(nextOff)
		return
	}

	// Overwrite mode: overwrite existing bytes and append any overflow past EOF.
	avail := sz - off
	if int64(len(payload)) <= avail {
		if err := doc.Overwrite(off, payload); err != nil {
			return
		}
	} else {
		pt := doc.PieceTable()
		pt.BeginUndoGroup()
		if avail > 0 {
			if err := doc.Overwrite(off, payload[:avail]); err != nil {
				pt.EndUndoGroup()
				return
			}
		}
		if err := doc.Insert(sz, payload[avail:]); err != nil {
			pt.EndUndoGroup()
			return
		}
		pt.EndUndoGroup()
	}
	nextOff := off + int64(len(payload))
	if nextOff >= doc.Len() {
		nextOff = max(int64(0), doc.Len()-1)
	}
	st.afterModelMutation(nextOff)
}

func (st *hexEditorState) deleteSelectionOrByte(backward bool) bool {
	if st.model == nil || st.model.doc == nil || st.model.saving.Peek() {
		return false
	}
	doc := st.model.doc
	sz := doc.Len()
	if sz == 0 {
		return false
	}
	if st.nibblePending {
		st.clearNibble()
		st.bump()
		return true
	}
	if st.hasRange {
		start, end, ok := st.selectionRange()
		if !ok {
			return false
		}
		if err := doc.Delete(start, end-start+1); err != nil {
			return false
		}
		st.afterModelMutation(start)
		return true
	}
	if backward {
		if st.cursor <= 0 {
			return false
		}
		delOff := st.cursor - 1
		if err := doc.Delete(delOff, 1); err != nil {
			return false
		}
		st.afterModelMutation(delOff)
		return true
	}
	if st.cursor >= sz {
		return false
	}
	if err := doc.Delete(st.cursor, 1); err != nil {
		return false
	}
	st.afterModelMutation(st.cursor)
	return true
}

func (st *hexEditorState) fillSelection(b byte) bool {
	if st.model == nil || st.model.doc == nil || st.model.saving.Peek() {
		return false
	}
	start, end, ok := st.selectionRange()
	if !ok {
		return false
	}
	count := end - start + 1
	if count > hexMaxClipboardBytes {
		if st.appRef != nil {
			st.appRef.notifyWarn("", loc.HexCopyTooLarge(formatSize64(hexMaxClipboardBytes)))
		}
		return false
	}
	buf := make([]byte, count)
	if b != 0 {
		for i := range buf {
			buf[i] = b
		}
	}
	if err := st.model.doc.Overwrite(start, buf); err != nil {
		return false
	}
	st.afterModelMutation(start)
	return true
}

func (st *hexEditorState) openFillSelection() {
	st.findOpen.Set(false)
	st.gotoOpen.Set(false)
	st.selectOpen.Set(false)
	st.settingsOpen.Set(false)
	st.fillError.Set("")
	if st.fillDraft.Peek() == "" {
		st.fillDraft.Set("00")
	}
	st.fillOpen.Set(true)
	if st.fillInput != nil && st.fillInput.Valid() {
		st.fillInput.Focus()
		q := st.fillDraft.Peek()
		st.fillInput.SetTextSelection(0, len([]rune(q)))
	}
}

func (st *hexEditorState) closeFillSelection() {
	st.fillOpen.Set(false)
	st.fillError.Set("")
	st.focus()
}

func (st *hexEditorState) submitFillSelection() {
	b, err := hexdoc.ParseSingleByte(st.fillDraft.Peek())
	if err != nil {
		st.fillError.Set(loc.HexFillInvalid())
		return
	}
	st.fillOpen.Set(false)
	st.fillError.Set("")
	st.fillSelection(b)
	st.focus()
}

func (st *hexEditorState) insertZeroByte() bool {
	if st.model == nil || st.model.doc == nil || st.model.saving.Peek() {
		return false
	}
	off := min(max(int64(0), st.cursor), st.model.doc.Len())
	if err := st.model.doc.Insert(off, []byte{0x00}); err != nil {
		return false
	}
	st.afterModelMutation(off)
	return true
}

func (st *hexEditorState) undo() bool {
	if st.model == nil || st.model.doc == nil || st.model.saving.Peek() || !st.model.doc.CanUndo() {
		return false
	}
	span, ok := st.model.doc.PieceTable().UndoSpan()
	if !ok {
		return false
	}
	st.afterModelMutation(span.Offset)
	return true
}

func (st *hexEditorState) redo() bool {
	if st.model == nil || st.model.doc == nil || st.model.saving.Peek() || !st.model.doc.CanRedo() {
		return false
	}
	span, ok := st.model.doc.PieceTable().RedoSpan()
	if !ok {
		return false
	}
	st.afterModelMutation(span.Offset)
	return true
}

// --- Clipboard Operations (Copy As / Paste Overwrite / Paste Insert) ---

func (st *hexEditorState) readSelectionBytes() ([]byte, bool) {
	if st.model == nil || st.model.doc == nil {
		return nil, false
	}
	start, end, ok := st.selectionRange()
	if !ok {
		return nil, false
	}
	count := end - start + 1
	if count > hexMaxClipboardBytes {
		if st.appRef != nil {
			st.appRef.notifyWarn("", loc.HexCopyTooLarge(formatSize64(hexMaxClipboardBytes)))
		}
		return nil, false
	}
	data, err := st.model.doc.Slice(start, int(count))
	if err != nil {
		return nil, false
	}
	return data, true
}

func (st *hexEditorState) copy(c *ui.Context) bool {
	if st.pane == hexPaneASCII {
		return st.copyAs(c, hexdoc.CopyUTF8)
	}
	return st.copyAs(c, st.defaultCopyType.Peek())
}

func (st *hexEditorState) copyAs(c *ui.Context, format hexdoc.CopyFormat) bool {
	if c == nil {
		return false
	}
	start, _, ok := st.selectionRange()
	if !ok {
		return false
	}
	data, ok := st.readSelectionBytes()
	if !ok {
		return false
	}
	varName := "data"
	if st.doc != nil && st.doc.path != "" {
		base := filepath.Base(st.doc.path)
		if stem := strings.TrimSuffix(base, filepath.Ext(base)); stem != "" {
			varName = stem
		}
	}
	c.Clipboard().SetText(hexdoc.FormatBytesAt(data, start, varName, format))
	return true
}

func (st *hexEditorState) copyOffset(c *ui.Context, decimal bool) bool {
	if c == nil {
		return false
	}
	if decimal {
		c.Clipboard().SetText(strconv.FormatInt(st.cursor, 10))
	} else {
		c.Clipboard().SetText("0x" + hexdoc.FormatOffset(st.cursor, st.offsetDigits()))
	}
	return true
}

func (st *hexEditorState) cut(c *ui.Context) bool {
	if !st.copy(c) {
		return false
	}
	return st.deleteSelectionOrByte(false)
}

func (st *hexEditorState) paste(c *ui.Context) bool {
	return st.pasteWithMode(c, st.insertMode.Peek())
}

func (st *hexEditorState) pasteWithMode(c *ui.Context, insert bool) bool {
	if c == nil || st.model == nil || st.model.doc == nil || st.model.saving.Peek() {
		return false
	}
	raw := c.Clipboard().Text()
	data := hexdoc.ParsePasteBytes(raw, st.pane == hexPaneASCII)
	if len(data) == 0 {
		return false
	}
	st.applyByteInput(data, insert)
	return true
}

// --- Built-in Streaming Find & Replace (with Hex ?? Wildcards) ---

func (st *hexEditorState) cancelSearch() {
	if st.findCancel != nil {
		st.findCancel()
		st.findCancel = nil
	}
}

func (st *hexEditorState) openFind() {
	st.gotoOpen.Set(false)
	st.selectOpen.Set(false)
	st.fillOpen.Set(false)
	st.settingsOpen.Set(false)
	st.findOpen.Set(true)
	if st.findInput != nil && st.findInput.Valid() {
		st.findInput.Focus()
		q := st.findQuery.Peek()
		st.findInput.SetTextSelection(0, len([]rune(q)))
	}
}

func (st *hexEditorState) openReplace() {
	st.gotoOpen.Set(false)
	st.selectOpen.Set(false)
	st.fillOpen.Set(false)
	st.settingsOpen.Set(false)
	st.findReplacing.Set(true)
	st.findOpen.Set(true)
	if st.findQuery.Peek() != "" && st.replaceInput != nil && st.replaceInput.Valid() {
		st.replaceInput.Focus()
		r := st.findReplacement.Peek()
		st.replaceInput.SetTextSelection(0, len([]rune(r)))
		return
	}
	if st.findInput != nil && st.findInput.Valid() {
		st.findInput.Focus()
		q := st.findQuery.Peek()
		st.findInput.SetTextSelection(0, len([]rune(q)))
	}
}

func (st *hexEditorState) recordFindHistory(q string) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	if idx := slices.Index(st.findHistory, q); idx >= 0 {
		st.findHistory = slices.Delete(st.findHistory, idx, idx+1)
	}
	st.findHistory = append(st.findHistory, q)
	if len(st.findHistory) > 32 {
		st.findHistory = st.findHistory[len(st.findHistory)-32:]
	}
	st.findHistoryIdx = len(st.findHistory)
}

func (st *hexEditorState) stepFindHistory(delta int) bool {
	if len(st.findHistory) == 0 {
		return false
	}
	if st.findHistoryIdx < 0 || st.findHistoryIdx > len(st.findHistory) {
		st.findHistoryIdx = len(st.findHistory)
	}
	next := st.findHistoryIdx + delta
	if next < 0 {
		next = 0
	}
	if next >= len(st.findHistory) {
		st.findHistoryIdx = len(st.findHistory)
		st.findQuery.Set("")
		return true
	}
	st.findHistoryIdx = next
	st.findQuery.Set(st.findHistory[next])
	return true
}

func (st *hexEditorState) closeFind() {
	st.cancelSearch()
	st.findOpen.Set(false)
	st.findSearching.Set(false)
	st.findMatches = nil
	st.findCurrent = -1
	st.findTruncated = false
	st.findStatus.Set("")
	st.findInvalid.Set(false)
	st.findReplaceInvalid.Set(false)
	st.bump()
	st.focus()
}

func (st *hexEditorState) rerunSearchLater() {
	c := st.ctx
	if c == nil {
		return
	}
	st.runSearch(c, false)
}

func (st *hexEditorState) runSearch(c *ui.Context, jump bool) {
	st.cancelSearch()
	st.findGen++
	gen := st.findGen

	raw := st.findQuery.Peek()
	if strings.TrimSpace(raw) == "" {
		st.findInvalid.Set(false)
		st.findSearching.Set(false)
		st.findMatches = nil
		st.findCurrent = -1
		st.findTruncated = false
		st.findStatus.Set("")
		st.bump()
		return
	}

	var (
		matcher    *filesearch.Matcher
		hexPat     hexdoc.HexPattern
		useWildHex bool
		compileErr error
	)
	if st.findModeHex.Peek() {
		hexPat, compileErr = hexdoc.ParseHexPatternWithWildcards(raw)
		if compileErr == nil {
			if hexPat.HasWildcards() {
				useWildHex = true
			} else {
				matcher, compileErr = filesearch.Compile(filesearch.Query{
					Mode:  filesearch.ModeBytes,
					Bytes: hexPat.ExactBytes(),
				})
			}
		}
	} else {
		mode := filesearch.ModeLiteral
		if st.findRegex.Peek() {
			mode = filesearch.ModeRegex
		}
		matcher, compileErr = filesearch.Compile(filesearch.Query{
			Mode:          mode,
			Pattern:       raw,
			CaseSensitive: st.findCase.Peek(),
			Encoding:      pagedfile.EncodingUTF8,
		})
	}

	if compileErr != nil {
		st.findInvalid.Set(true)
		st.findSearching.Set(false)
		st.findMatches = nil
		st.findCurrent = -1
		st.findTruncated = false
		st.findStatus.Set(loc.HexFindInvalid())
		st.bump()
		return
	}

	st.findInvalid.Set(false)
	st.findSearching.Set(true)
	st.findStatus.Set(loc.HexFindSearching())
	st.bump()

	if st.model == nil || st.model.doc == nil {
		st.findSearching.Set(false)
		st.findStatus.Set(loc.EditorFindEmpty())
		return
	}
	doc := st.model.doc
	ctx, cancel := context.WithCancel(context.Background())
	st.findCancel = cancel
	cursorAtStart := st.cursor

	go func() {
		var (
			matches []hexMatch
			capped  bool
			scanErr error
		)
		if useWildHex {
			var spans []hexdoc.MatchSpan
			spans, capped, scanErr = hexdoc.ScanHexPattern(ctx, doc, hexPat, hexMaxCachedMatches)
			if scanErr == nil {
				matches = make([]hexMatch, len(spans))
				for i, sp := range spans {
					matches[i] = hexMatch{start: sp.Start, end: sp.End}
				}
			}
		} else {
			summary, err := filesearch.ScanAll(ctx, filesearch.DocumentSource(doc), matcher, filesearch.ScanOptions{
				MaxMatches:       hexMaxCachedMatches,
				HistogramBuckets: -1,
			}, nil)
			scanErr = err
			capped = summary.Capped
			if scanErr == nil {
				matches = make([]hexMatch, 0, len(summary.Matches))
				for _, m := range summary.Matches {
					if m.End <= m.Start {
						continue
					}
					matches = append(matches, hexMatch{start: m.Start, end: m.End})
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		c.Post(func() {
			if st.findGen != gen {
				return
			}
			st.findSearching.Set(false)
			if scanErr != nil {
				st.findMatches = nil
				st.findCurrent = -1
				st.findTruncated = false
				st.findStatus.Set(loc.EditorFindEmpty())
				st.bump()
				return
			}
			st.findMatches = matches
			st.findTruncated = capped
			if len(matches) == 0 {
				st.findCurrent = -1
				st.findStatus.Set(loc.EditorFindEmpty())
				st.bump()
				return
			}
			idx := sort.Search(len(matches), func(i int) bool {
				return matches[i].start >= cursorAtStart
			})
			if idx >= len(matches) {
				idx = 0
			}
			st.findCurrent = idx
			st.updateFindStatus()
			if jump {
				st.jumpToMatch(idx)
			} else {
				st.bump()
			}
		})
	}()
}

func (st *hexEditorState) parseReplacementBytes() ([]byte, error) {
	raw := st.findReplacement.Peek()
	if st.findModeHex.Peek() {
		if strings.TrimSpace(raw) == "" {
			return nil, nil // Empty replacement deletes matched bytes.
		}
		return filesearch.ParseHexPattern(raw)
	}
	return []byte(raw), nil
}

func (st *hexEditorState) replaceOne() bool {
	if st.model == nil || st.model.doc == nil || st.model.saving.Peek() {
		return false
	}
	if len(st.findMatches) == 0 || st.findCurrent < 0 || st.findCurrent >= len(st.findMatches) {
		return false
	}
	repl, err := st.parseReplacementBytes()
	if err != nil {
		st.findReplaceInvalid.Set(true)
		return false
	}
	st.findReplaceInvalid.Set(false)
	m := st.findMatches[st.findCurrent]
	matchLen := m.end - m.start
	if matchLen <= 0 {
		return false
	}
	doc := st.model.doc

	if int64(len(repl)) == matchLen {
		if err := doc.Overwrite(m.start, repl); err != nil {
			return false
		}
	} else {
		pt := doc.PieceTable()
		pt.BeginUndoGroup()
		if err := doc.Delete(m.start, matchLen); err != nil {
			pt.EndUndoGroup()
			return false
		}
		if len(repl) > 0 {
			if err := doc.Insert(m.start, repl); err != nil {
				pt.EndUndoGroup()
				return false
			}
		}
		pt.EndUndoGroup()
	}
	nextOff := m.start + int64(len(repl))
	st.clearNibble()
	st.model.bumpVersion()
	st.cursor = nextOff
	st.anchor = nextOff
	st.hasRange = false
	st.clampCursor()
	st.ensureOffsetVisible(st.cursor)
	st.bump()
	if st.ctx != nil {
		st.runSearch(st.ctx, true)
	}
	return true
}

func (st *hexEditorState) replaceAll() int {
	if st.model == nil || st.model.doc == nil || st.model.saving.Peek() || len(st.findMatches) == 0 {
		return 0
	}
	repl, err := st.parseReplacementBytes()
	if err != nil {
		st.findReplaceInvalid.Set(true)
		return 0
	}
	st.findReplaceInvalid.Set(false)
	doc := st.model.doc
	matches := slices.Clone(st.findMatches)
	replaced := 0
	var firstStart int64
	pt := doc.PieceTable()
	pt.BeginUndoGroup()
	// Apply from highest offset to lowest so earlier offsets remain valid.
	for i := len(matches) - 1; i >= 0; i-- {
		m := matches[i]
		matchLen := m.end - m.start
		if matchLen <= 0 {
			continue
		}
		if int64(len(repl)) == matchLen {
			if err := doc.Overwrite(m.start, repl); err != nil {
				break
			}
		} else {
			if err := doc.Delete(m.start, matchLen); err != nil {
				break
			}
			if len(repl) > 0 {
				if err := doc.Insert(m.start, repl); err != nil {
					break
				}
			}
		}
		firstStart = m.start
		replaced++
	}
	pt.EndUndoGroup()
	if replaced > 0 {
		st.afterModelMutation(firstStart)
		if st.appRef != nil {
			st.appRef.notifyInfo("", loc.HexReplacedCount(strconv.Itoa(replaced)))
		}
	}
	return replaced
}

func (st *hexEditorState) updateFindStatus() {
	n := len(st.findMatches)
	if n == 0 {
		st.findStatus.Set(loc.EditorFindEmpty())
		return
	}
	cur := st.findCurrent + 1
	if cur < 1 {
		cur = 1
	}
	if st.findTruncated {
		st.findStatus.Set(loc.HexFindMoreMatches(strconv.Itoa(cur), strconv.Itoa(n)))
	} else {
		st.findStatus.Set(loc.EditorFindCount(strconv.Itoa(cur), strconv.Itoa(n)))
	}
}

func (st *hexEditorState) jumpToMatch(idx int) {
	if idx < 0 || idx >= len(st.findMatches) {
		return
	}
	st.findCurrent = idx
	m := st.findMatches[idx]
	st.clearNibble()
	st.anchor = m.start
	if m.end > m.start {
		st.cursor = m.end - 1
		st.hasRange = m.end-1 != m.start
	} else {
		st.cursor = m.start
		st.hasRange = false
	}
	st.centerOffset(m.start)
	st.updateFindStatus()
	st.bump()
}

func (st *hexEditorState) nextMatch() {
	st.recordFindHistory(st.findQuery.Peek())
	if len(st.findMatches) == 0 {
		return
	}
	next := (st.findCurrent + 1) % len(st.findMatches)
	st.jumpToMatch(next)
}

func (st *hexEditorState) prevMatch() {
	st.recordFindHistory(st.findQuery.Peek())
	if len(st.findMatches) == 0 {
		return
	}
	prev := st.findCurrent - 1
	if prev < 0 {
		prev = len(st.findMatches) - 1
	}
	st.jumpToMatch(prev)
}

// --- Go To Offset, Select Between Offsets & Non-Zero Byte Navigation ---

func (st *hexEditorState) openGoToOffset() {
	st.findOpen.Set(false)
	st.selectOpen.Set(false)
	st.fillOpen.Set(false)
	st.settingsOpen.Set(false)
	st.gotoError.Set("")
	if st.offsetDecimal.Peek() {
		st.gotoDraft.Set(strconv.FormatInt(st.cursor, 10))
	} else {
		st.gotoDraft.Set("0x" + hexdoc.FormatOffset(st.cursor, st.offsetDigits()))
	}
	st.gotoOpen.Set(true)
	if st.gotoInput != nil && st.gotoInput.Valid() {
		st.gotoInput.Focus()
		q := st.gotoDraft.Peek()
		st.gotoInput.SetTextSelection(0, len([]rune(q)))
	}
}

func (st *hexEditorState) closeGoToOffset() {
	st.gotoOpen.Set(false)
	st.gotoError.Set("")
	st.focus()
}

func (st *hexEditorState) submitGoToOffset() {
	off, err := hexdoc.ParseOffset(st.gotoDraft.Peek(), st.cursor, st.size())
	if err != nil {
		if errors.Is(err, hexdoc.ErrOffsetRange) {
			st.gotoError.Set(loc.HexGoToOffsetOutOfRange())
		} else {
			st.gotoError.Set(loc.HexGoToOffsetInvalid())
		}
		return
	}
	st.gotoOpen.Set(false)
	st.gotoError.Set("")
	st.moveCursor(off, false)
	st.centerOffset(off)
	st.bump()
	st.focus()
}

func (st *hexEditorState) openSelectBetween() {
	st.findOpen.Set(false)
	st.gotoOpen.Set(false)
	st.fillOpen.Set(false)
	st.settingsOpen.Set(false)
	st.selectError.Set("")
	digits := st.offsetDigits()
	start, end, ok := st.selectionRange()
	if ok {
		st.selectDraft.Set("0x" + hexdoc.FormatOffset(start, digits) + "..0x" + hexdoc.FormatOffset(end, digits))
	} else {
		st.selectDraft.Set("0x00000000..0x0000000F")
	}
	st.selectOpen.Set(true)
	if st.selectInput != nil && st.selectInput.Valid() {
		st.selectInput.Focus()
		q := st.selectDraft.Peek()
		st.selectInput.SetTextSelection(0, len([]rune(q)))
	}
}

func (st *hexEditorState) closeSelectBetween() {
	st.selectOpen.Set(false)
	st.selectError.Set("")
	st.focus()
}

func (st *hexEditorState) submitSelectBetween() {
	start, end, err := hexdoc.ParseOffsetRange(st.selectDraft.Peek(), st.cursor, st.size())
	if err != nil {
		if errors.Is(err, hexdoc.ErrOffsetRange) {
			st.selectError.Set(loc.HexGoToOffsetOutOfRange())
		} else {
			st.selectError.Set(loc.HexGoToOffsetInvalid())
		}
		return
	}
	st.selectOpen.Set(false)
	st.selectError.Set("")
	st.selectRange(start, end)
	st.centerOffset(start)
	st.bump()
	st.focus()
}

func (st *hexEditorState) goToNonZeroByte(forward bool) {
	if st.model == nil || st.model.doc == nil || st.size() == 0 {
		return
	}
	if st.nonZeroCancel != nil {
		st.nonZeroCancel()
		st.nonZeroCancel = nil
	}
	st.nonZeroGen++
	gen := st.nonZeroGen
	doc := st.model.doc
	from := st.cursor
	c := st.ctx
	if c == nil {
		off, found, err := hexdoc.FindNonZeroByte(context.Background(), doc, from, forward)
		if err == nil && found {
			st.moveCursor(off, false)
			st.centerOffset(off)
			st.bump()
		}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.nonZeroCancel = cancel
	go func() {
		off, found, err := hexdoc.FindNonZeroByte(ctx, doc, from, forward)
		if ctx.Err() != nil {
			return
		}
		c.Post(func() {
			if st.nonZeroGen != gen {
				return
			}
			if err != nil || !found {
				if st.appRef != nil {
					st.appRef.notifyInfo("", loc.HexNoNonZeroByte())
				}
				return
			}
			st.moveCursor(off, false)
			st.centerOffset(off)
			st.bump()
		})
	}()
}

// --- Scrollbar Geometry (64-bit row-safe) ---

func (st *hexEditorState) scrollbars(theme *ui.Theme) (vBar, hBar ui.Scrollbar) {
	sbStyle := ui.ScrollbarStyle{}.Resolve(theme)
	vw, vh := st.viewportSize()
	m := st.layout()
	needH := m.contentW > vw+0.5
	needV := float64(st.totalRows()) > st.visibleRows()+0.001

	vBox := ui.Rect{X: m.gutterW, Y: st.headerH, W: vw, H: vh}
	hBox := ui.Rect{X: m.gutterW, Y: st.headerH, W: vw, H: vh}
	if needV && needH {
		vBox.H = max(0, vBox.H-sbStyle.TrackWidth)
		hBox.W = max(0, hBox.W-sbStyle.TrackWidth)
	}

	// Normalize vertical scrollbar into a [0, 100000] virtual space so even
	// multi-terabyte files never suffer float32 precision loss.
	const vScale = float32(100_000)
	if needV && vBox.H > 0 {
		maxRow := st.maxScrollRow()
		visFrac := float32(min(1.0, st.visibleRows()/float64(st.totalRows())))
		if visFrac < 0.001 {
			visFrac = 0.001
		}
		posFrac := float32(0)
		if maxRow > 0 {
			posFrac = float32(st.scrollRow / maxRow)
		}
		viewUnits := vScale * visFrac
		maxOffsetUnits := vScale - viewUnits
		vBar = ui.Scrollbar{
			Box:     vBox,
			View:    viewUnits,
			Content: vScale,
			Offset:  posFrac * maxOffsetUnits,
			Style:   sbStyle,
		}
	}
	if needH && hBox.W > 0 {
		hBar = ui.Scrollbar{
			Box:        hBox,
			Horizontal: true,
			View:       vw,
			Content:    m.contentW,
			Offset:     st.scrollX,
			Style:      sbStyle,
		}
	}
	return vBar, hBar
}

func (st *hexEditorState) rowFromVBarOffset(vBar ui.Scrollbar, barOffset float32) float64 {
	maxUnits := vBar.Content - vBar.View
	if maxUnits <= 0 {
		return 0
	}
	frac := float64(barOffset) / float64(maxUnits)
	if frac < 0 {
		frac = 0
	} else if frac > 1 {
		frac = 1
	}
	return frac * st.maxScrollRow()
}

// --- Hit Testing & Pointer Handling ---

func (st *hexEditorState) hitTest(x, y float32, theme *ui.Theme) hexHit {
	vBar, hBar := st.scrollbars(theme)
	pt := ui.Point{X: x, Y: y}
	if vBar.Scrolls() && csvScrollbarTrackRect(vBar).Contains(pt) {
		return hexHit{kind: hexHitVScroll}
	}
	if hBar.Scrolls() && csvScrollbarTrackRect(hBar).Contains(pt) {
		return hexHit{kind: hexHitHScroll}
	}
	m := st.layout()
	if y < st.headerH {
		if x < m.gutterW {
			return hexHit{kind: hexHitCorner}
		}
		return hexHit{kind: hexHitHeader}
	}
	rowF := st.scrollRow + float64(y-st.headerH)/float64(st.rowH)
	if rowF < 0 {
		return hexHit{kind: hexHitEmpty}
	}
	row := int64(math.Floor(rowF))
	if row >= st.totalRows() {
		return hexHit{kind: hexHitEmpty}
	}
	if x < m.gutterW {
		return hexHit{kind: hexHitOffset, row: row, offset: row * int64(m.bpr)}
	}
	cx := x - m.gutterW + st.scrollX
	if m.showASCII && cx >= m.asciiStartX-hexSectionGap*0.5 {
		col := int(math.Floor(float64(cx-m.asciiStartX) / float64(max(float32(6), st.charW))))
		if col < 0 {
			col = 0
		}
		if col >= m.bpr {
			col = m.bpr - 1
		}
		off := row*int64(m.bpr) + int64(col)
		maxOff := st.maxCursorOffset()
		if off > maxOff {
			off = maxOff
		}
		return hexHit{kind: hexHitASCIIByte, row: row, col: col, offset: off}
	}
	// Hex section: locate nearest byte column.
	bestCol := 0
	bestDist := float32(math.MaxFloat32)
	byteW := st.charW * 2
	for c := 0; c < m.bpr; c++ {
		bx := m.hexByteX(c) + byteW*0.5
		d := float32(math.Abs(float64(cx - bx)))
		if d < bestDist {
			bestDist = d
			bestCol = c
		}
	}
	off := row*int64(m.bpr) + int64(bestCol)
	maxOff := st.maxCursorOffset()
	if off > maxOff {
		off = maxOff
	}
	return hexHit{kind: hexHitHexByte, row: row, col: bestCol, offset: off}
}

func (st *hexEditorState) handlePointer(ev ui.PointerEvent, theme *ui.Theme) {
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		if st.settingsOpen.Peek() {
			st.commitQuickSettingsBPR()
			st.settingsOpen.Set(false)
			st.settingsBPRError.Set(false)
		}
		st.focus()
		hit := st.hitTest(ev.X, ev.Y, theme)
		switch hit.kind {
		case hexHitVScroll:
			vBar, _ := st.scrollbars(theme)
			thumbStart, thumbLen := vBar.Thumb()
			if ev.Y >= thumbStart && ev.Y <= thumbStart+thumbLen {
				st.scrollGrabOffset = ev.Y - thumbStart
			} else {
				st.scrollGrabOffset = thumbLen / 2
				st.setScroll(st.scrollX, st.rowFromVBarOffset(vBar, vBar.OffsetAt(ev.Y-st.scrollGrabOffset)))
			}
			st.dragKind = hexDragVScroll
			st.bump()
		case hexHitHScroll:
			_, hBar := st.scrollbars(theme)
			thumbStart, thumbLen := hBar.Thumb()
			if ev.X >= thumbStart && ev.X <= thumbStart+thumbLen {
				st.scrollGrabOffset = ev.X - thumbStart
			} else {
				st.scrollGrabOffset = thumbLen / 2
				st.setScroll(hBar.OffsetAt(ev.X-st.scrollGrabOffset), st.scrollRow)
			}
			st.dragKind = hexDragHScroll
			st.bump()
		case hexHitCorner:
			st.toggleOffsetRadix()
		case hexHitOffset:
			bpr := int64(st.bpr())
			start := hit.row * bpr
			end := min(st.size()-1, start+bpr-1)
			if st.size() > 0 && start < st.size() {
				st.pane = hexPaneHex
				st.selectRange(start, end)
			}
		case hexHitHexByte:
			st.pane = hexPaneHex
			if ev.Clicks >= 3 && st.size() > 0 {
				bpr := int64(st.bpr())
				rowStart := hit.row * bpr
				st.selectRange(rowStart, min(st.size()-1, rowStart+bpr-1))
				return
			}
			if ev.Clicks == 2 && st.size() > 0 && st.bpg() > 1 {
				g := int64(st.bpg())
				gStart := (hit.offset / g) * g
				st.selectRange(gStart, min(st.size()-1, gStart+g-1))
				return
			}
			st.moveCursor(hit.offset, ev.Mods&ui.Shift != 0)
			st.dragKind = hexDragHex
		case hexHitASCIIByte:
			st.pane = hexPaneASCII
			if ev.Clicks >= 3 && st.size() > 0 {
				bpr := int64(st.bpr())
				rowStart := hit.row * bpr
				st.selectRange(rowStart, min(st.size()-1, rowStart+bpr-1))
				return
			}
			st.moveCursor(hit.offset, ev.Mods&ui.Shift != 0)
			st.dragKind = hexDragASCII
		}

	case ui.PointerMove:
		if st.dragKind == hexDragNone {
			vBar, hBar := st.scrollbars(theme)
			pt := ui.Point{X: ev.X, Y: ev.Y}
			hv := vBar.Scrolls() && csvScrollbarTrackRect(vBar).Contains(pt)
			hh := hBar.Scrolls() && csvScrollbarTrackRect(hBar).Contains(pt)
			hit := st.hitTest(ev.X, ev.Y, theme)
			nextHoverActive := (hit.kind == hexHitHexByte || hit.kind == hexHitASCIIByte) && hit.offset < st.size()
			nextHoverOff := hit.offset
			if hv != st.hoverVScroll || hh != st.hoverHScroll || nextHoverActive != st.hoverActive || (nextHoverActive && nextHoverOff != st.hoverOffset) {
				st.hoverVScroll, st.hoverHScroll = hv, hh
				st.hoverActive, st.hoverOffset = nextHoverActive, nextHoverOff
				st.bump()
			}
			return
		}
		switch st.dragKind {
		case hexDragVScroll:
			vBar, _ := st.scrollbars(theme)
			st.setScroll(st.scrollX, st.rowFromVBarOffset(vBar, vBar.OffsetAt(ev.Y-st.scrollGrabOffset)))
		case hexDragHScroll:
			_, hBar := st.scrollbars(theme)
			st.setScroll(hBar.OffsetAt(ev.X-st.scrollGrabOffset), st.scrollRow)
		case hexDragHex, hexDragASCII:
			hit := st.hitTest(ev.X, max(st.headerH, ev.Y), theme)
			if hit.kind == hexHitHexByte || hit.kind == hexHitASCIIByte || hit.kind == hexHitOffset {
				if hit.offset != st.cursor {
					st.moveCursor(hit.offset, true)
				}
			}
		}

	case ui.PointerRelease, ui.PointerCancel:
		if st.dragKind != hexDragNone {
			st.dragKind = hexDragNone
			st.bump()
		}
	}
}

// --- Keyboard Handling & TextClient ---

func (st *hexEditorState) handleKey(c *ui.Context, k ui.KeyEvent) bool {
	mods := k.Mods
	bpr := int64(st.bpr())
	if mods == ui.Cmd {
		switch k.Key {
		case ui.KeyF:
			st.openFind()
			return true
		case ui.KeyH:
			st.openReplace()
			return true
		case ui.KeyG:
			st.openGoToOffset()
			return true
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
		case ui.KeyHome:
			st.moveCursor(0, false)
			return true
		case ui.KeyEnd:
			st.moveCursor(st.maxCursorOffset(), false)
			return true
		}
	}
	if mods == ui.Cmd|ui.Alt && k.Key == ui.KeyF {
		st.openReplace()
		return true
	}
	if (mods == ui.Cmd|ui.Alt || mods == ui.Ctrl|ui.Alt) && k.Key == ui.KeyC {
		if st.appRef != nil && st.doc != nil {
			st.appRef.pickHexCopyAs(st.doc)
			return true
		}
	}
	if mods == ui.Cmd|ui.Shift {
		switch k.Key {
		case ui.KeyZ:
			st.redo()
			return true
		case ui.KeyHome:
			st.moveCursor(0, true)
			return true
		case ui.KeyEnd:
			st.moveCursor(st.maxCursorOffset(), true)
			return true
		}
	}
	if mods == ui.Ctrl && k.Key == ui.KeyG {
		st.openGoToOffset()
		return true
	}
	// macOS laptop navigation (Cmd+Arrow / Cmd+Shift+Arrow for row & file bounds).
	if mods == ui.Super || mods == ui.Super|ui.Shift {
		ext := mods&ui.Shift != 0
		switch k.Key {
		case ui.KeyLeft:
			st.moveCursor((st.cursor/bpr)*bpr, ext)
			return true
		case ui.KeyRight:
			st.moveCursor(min(st.maxCursorOffset(), (st.cursor/bpr)*bpr+bpr-1), ext)
			return true
		case ui.KeyUp:
			st.moveCursor(0, ext)
			return true
		case ui.KeyDown:
			st.moveCursor(st.maxCursorOffset(), ext)
			return true
		}
	}

	shift := mods == ui.Shift
	if mods == 0 || shift {
		switch k.Key {
		case ui.KeyLeft:
			st.moveCursor(st.cursor-1, shift)
			return true
		case ui.KeyRight:
			st.moveCursor(st.cursor+1, shift)
			return true
		case ui.KeyUp:
			st.moveCursor(st.cursor-bpr, shift)
			return true
		case ui.KeyDown:
			st.moveCursor(st.cursor+bpr, shift)
			return true
		case ui.KeyHome:
			rowStart := (st.cursor / bpr) * bpr
			st.moveCursor(rowStart, shift)
			return true
		case ui.KeyEnd:
			rowEnd := min(st.maxCursorOffset(), (st.cursor/bpr)*bpr+bpr-1)
			st.moveCursor(rowEnd, shift)
			return true
		case ui.KeyPageUp:
			page := max(int64(1), int64(st.visibleRows())-1)
			st.moveCursor(st.cursor-page*bpr, shift)
			return true
		case ui.KeyPageDown:
			page := max(int64(1), int64(st.visibleRows())-1)
			st.moveCursor(st.cursor+page*bpr, shift)
			return true
		}
	}
	if mods == 0 {
		switch k.Key {
		case ui.KeyTab:
			st.clearNibble()
			if st.showDecodedText.Peek() {
				if st.pane == hexPaneHex {
					st.pane = hexPaneASCII
				} else {
					st.pane = hexPaneHex
				}
				st.bump()
			}
			return true
		case ui.KeyInsert:
			st.toggleInsertMode()
			return true
		case ui.KeyBackspace:
			st.deleteSelectionOrByte(true)
			return true
		case ui.KeyDelete:
			st.deleteSelectionOrByte(false)
			return true
		case ui.KeyF3:
			st.nextMatch()
			return true
		case ui.KeyEscape:
			if st.nibblePending {
				st.clearNibble()
				st.bump()
				return true
			}
			if st.settingsOpen.Peek() {
				st.closeQuickSettings()
				return true
			}
			if st.fillOpen.Peek() {
				st.closeFillSelection()
				return true
			}
			if st.selectOpen.Peek() {
				st.closeSelectBetween()
				return true
			}
			if st.gotoOpen.Peek() {
				st.closeGoToOffset()
				return true
			}
			if st.findOpen.Peek() {
				st.closeFind()
				return true
			}
			if st.hasRange {
				st.anchor = st.cursor
				st.hasRange = false
				st.bump()
				return true
			}
		}
	}
	if mods == ui.Shift && k.Key == ui.KeyF3 {
		st.prevMatch()
		return true
	}
	return false
}

type hexGridClient struct {
	st *hexEditorState
	c  *ui.Context
}

func (g *hexGridClient) InsertText(s string, _ bool, _, _ int) {
	g.st.typeText(s)
}

func (g *hexGridClient) Compose(string, int, bool, int, int) {}
func (g *hexGridClient) EndComposition()                     {}
func (g *hexGridClient) RefusesComposition() bool            { return true }
func (g *hexGridClient) TextInputState() ui.TextInputState   { return ui.TextInputState{} }

func (g *hexGridClient) Command(name string, run bool) bool {
	st := g.st
	if st == nil || st.model == nil {
		return false
	}
	saving := st.model.saving.Peek()
	switch name {
	case "copy":
		_, _, ok := st.selectionRange()
		if !ok {
			return false
		}
		if run {
			st.copy(g.c)
		}
		return true
	case "cut":
		_, _, ok := st.selectionRange()
		if saving || !ok {
			return false
		}
		if run {
			st.cut(g.c)
		}
		return true
	case "paste":
		if saving {
			return false
		}
		if run {
			st.paste(g.c)
		}
		return true
	case "delete":
		_, _, ok := st.selectionRange()
		if saving || !ok {
			return false
		}
		if run {
			st.deleteSelectionOrByte(false)
		}
		return true
	case "selectAll":
		if st.size() == 0 {
			return false
		}
		if run {
			st.selectAll()
		}
		return true
	case "undo":
		if saving || !st.model.canUndo() {
			return false
		}
		if run {
			st.undo()
		}
		return true
	case "redo":
		if saving || !st.model.canRedo() {
			return false
		}
		if run {
			st.redo()
		}
		return true
	}
	return false
}

func (st *hexEditorState) prepareContextMenu(at ui.Point, theme *ui.Theme) {
	b := st.gridEl.Bounds()
	lx, ly := at.X-b.X, at.Y-b.Y
	hit := st.hitTest(lx, ly, theme)
	start, end, hasSel := st.selectionRange()
	switch hit.kind {
	case hexHitHexByte:
		st.pane = hexPaneHex
		if !(hasSel && hit.offset >= start && hit.offset <= end) {
			st.moveCursor(hit.offset, false)
		}
	case hexHitASCIIByte:
		st.pane = hexPaneASCII
		if !(hasSel && hit.offset >= start && hit.offset <= end) {
			st.moveCursor(hit.offset, false)
		}
	}
}

func (st *hexEditorState) buildContextMenu(a *app, c *ui.Context, m *ui.Menu) {
	a.stylePopupMenu(m)
	saving := st.model == nil || st.model.saving.Peek()
	_, _, hasSel := st.selectionRange()

	m.Item(loc.Cut()).Disabled(saving || !hasSel).OnClick(func() { st.cut(c) })
	m.Item(loc.Copy()).Disabled(!hasSel).OnClick(func() { st.copy(c) })
	m.Submenu(loc.HexCopyAs(), func(sub *ui.Menu) {
		a.stylePopupMenu(sub)
		sub.Item(loc.HexCopyHex()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyHex) })
		sub.Item(loc.HexCopyHexCompact()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyHexCompact) })
		sub.Item(loc.HexCopyLiteral()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyLiteral) })
		sub.Item(loc.HexCopyUTF8()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyUTF8) })
		sub.Item(loc.HexCopyASCII()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyASCII) })
		sub.Item(loc.HexCopyBase64()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyBase64) })
		sub.Item(loc.HexCopyHexDump()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyHexDump) })
		sub.Separator()
		sub.Item(loc.HexCopyCArray()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyCArray) })
		sub.Item(loc.HexCopyGoSlice()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyGoSlice) })
		sub.Item(loc.HexCopyJavaArray()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyJavaArray) })
		sub.Item(loc.HexCopyJSONArray()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyJSONArray) })
		sub.Item(loc.HexCopyPythonBytes()).Disabled(!hasSel).OnClick(func() { st.copyAs(c, hexdoc.CopyPythonBytes) })
		sub.Separator()
		sub.Item(loc.HexCopyOffset()).OnClick(func() { st.copyOffset(c, false) })
		sub.Item(loc.HexCopyOffsetDec()).OnClick(func() { st.copyOffset(c, true) })
	})
	m.Item(loc.Paste()).Disabled(saving).OnClick(func() { st.paste(c) })
	m.Item(loc.HexPasteOverwrite()).Disabled(saving).OnClick(func() { st.pasteWithMode(c, false) })
	m.Item(loc.HexPasteInsert()).Disabled(saving).OnClick(func() { st.pasteWithMode(c, true) })
	m.Separator()
	m.Item(loc.HexInsertByte()).Disabled(saving).OnClick(func() { st.insertZeroByte() })
	m.Item(loc.HexFillSelection()).Disabled(saving || !hasSel).OnClick(st.openFillSelection)
	m.Item(loc.HexFillZero()).Disabled(saving || !hasSel).OnClick(func() { st.fillSelection(0x00) })
	m.Item(loc.HexDeleteBytes()).Disabled(saving || !hasSel).OnClick(func() { st.deleteSelectionOrByte(false) })
	m.Separator()
	m.Item(loc.CmdFind()).OnClick(st.openFind)
	m.Item(loc.CmdReplace()).OnClick(st.openReplace)
	m.Item(loc.HexGoToOffset()).OnClick(st.openGoToOffset)
	m.Item(loc.HexSelectBetweenOffsets()).OnClick(st.openSelectBetween)
	m.Item(loc.HexGoToNextNonZero()).OnClick(func() { st.goToNonZeroByte(true) })
	m.Item(loc.HexGoToPrevNonZero()).OnClick(func() { st.goToNonZeroByte(false) })
	if st.model != nil && st.model.modified() {
		m.Separator()
		m.Item(loc.HexRevertChanges()).Disabled(saving).OnClick(func() {
			if st.doc != nil {
				a.reloadHexDocument(st.doc)
			}
		})
	}
}

func (a *app) pickHexCopyAs(d *document) {
	if d == nil || d.hex == nil {
		return
	}
	st := d.hex
	c := ui.Current()
	items := []pickItem{
		{ID: "hex", Title: loc.HexCopyHex(), Keywords: "hex octets bytes"},
		{ID: "hex-compact", Title: loc.HexCopyHexCompact(), Keywords: "hex compact nospace"},
		{ID: "literal", Title: loc.HexCopyLiteral(), Keywords: "literal escape \\x"},
		{ID: "utf8", Title: loc.HexCopyUTF8(), Keywords: "utf8 text"},
		{ID: "ascii", Title: loc.HexCopyASCII(), Keywords: "ascii"},
		{ID: "base64", Title: loc.HexCopyBase64(), Keywords: "base64"},
		{ID: "hexdump", Title: loc.HexCopyHexDump(), Keywords: "hexdump dump"},
		{ID: "c", Title: loc.HexCopyCArray(), Keywords: "c cpp array"},
		{ID: "go", Title: loc.HexCopyGoSlice(), Keywords: "go slice byte"},
		{ID: "java", Title: loc.HexCopyJavaArray(), Keywords: "java byte array"},
		{ID: "json", Title: loc.HexCopyJSONArray(), Keywords: "json array"},
		{ID: "python", Title: loc.HexCopyPythonBytes(), Keywords: "python bytes"},
		{ID: "offset-hex", Title: loc.HexCopyOffset(), Keywords: "offset hex"},
		{ID: "offset-dec", Title: loc.HexCopyOffsetDec(), Keywords: "offset decimal"},
	}
	a.pick(loc.HexCopyAs(), items, func(chosen string) {
		switch chosen {
		case "hex":
			st.copyAs(c, hexdoc.CopyHex)
		case "hex-compact":
			st.copyAs(c, hexdoc.CopyHexCompact)
		case "literal":
			st.copyAs(c, hexdoc.CopyLiteral)
		case "utf8":
			st.copyAs(c, hexdoc.CopyUTF8)
		case "ascii":
			st.copyAs(c, hexdoc.CopyASCII)
		case "base64":
			st.copyAs(c, hexdoc.CopyBase64)
		case "hexdump":
			st.copyAs(c, hexdoc.CopyHexDump)
		case "c":
			st.copyAs(c, hexdoc.CopyCArray)
		case "go":
			st.copyAs(c, hexdoc.CopyGoSlice)
		case "java":
			st.copyAs(c, hexdoc.CopyJavaArray)
		case "json":
			st.copyAs(c, hexdoc.CopyJSONArray)
		case "python":
			st.copyAs(c, hexdoc.CopyPythonBytes)
		case "offset-hex":
			st.copyOffset(c, false)
		case "offset-dec":
			st.copyOffset(c, true)
		}
	})
}

// --- High-Performance Virtualized Canvas Renderer ---

func (st *hexEditorState) draw(p *ui.Painter, box ui.Rect) {
	st.viewW, st.viewH = box.W, box.H
	if st.model == nil || st.model.doc == nil {
		return
	}

	cellFont := s.Of(s.Font("monospace"), s.FontSize(st.fontSize), s.SingleLine(true))
	headerFont := s.Of(s.Font("monospace"), s.FontSize(max(11, st.fontSize-1)), s.FontWeight(s.Semibold), s.SingleLine(true))
	gutterFont := s.Of(s.Font("monospace"), s.FontSize(max(11, st.fontSize-1)), s.SingleLine(true))

	if st.charMeasuredFont != st.fontSize {
		sample := p.ShapeText("0123456789ABCDEF", cellFont, 0)
		if sample != nil && sample.Width > 0 {
			measured := sample.Width / 16
			st.charMeasuredFont = st.fontSize
			if float32(math.Abs(float64(measured-st.charW))) > 0.2 {
				st.charW = measured
				st.updateMetrics()
			}
		}
	}

	st.clampCursor()
	st.clampScroll()

	theme := p.Theme()
	m := st.layout()
	vw, vh := st.viewportSize()
	totalRows := st.totalRows()
	fileSize := st.size()
	bpr := int64(m.bpr)
	scheme := st.colorScheme.Peek()
	decOffset := st.offsetDecimal.Peek()
	decodedEnc := st.decodedEncoding.Peek()
	renderCtrl := st.renderControlChars.Peek()

	firstRow := int64(math.Floor(st.scrollRow))
	if firstRow < 0 {
		firstRow = 0
	}
	lastRow := firstRow + int64(math.Ceil(st.visibleRows())) + 1
	if lastRow >= totalRows {
		lastRow = totalRows - 1
	}

	// Single paged ReadAt for all bytes visible in the viewport.
	viewStartOff := firstRow * bpr
	viewRowCount := max(int64(0), lastRow-firstRow+1)
	wantBytes := int(min(viewRowCount*bpr, max(int64(0), fileSize-viewStartOff)))
	var viewBytes []byte
	if wantBytes > 0 {
		if cap(st.drawBuf) < wantBytes {
			st.drawBuf = make([]byte, wantBytes)
		}
		buf := st.drawBuf[:wantBytes]
		got, err := st.model.doc.ReadAt(buf, viewStartOff)
		if err == nil || err == io.EOF {
			viewBytes = buf[:got]
		}
	}

	// Precompute visible search matches overlapping [viewStartOff, viewEndOff).
	viewEndOff := (lastRow + 1) * bpr
	unsavedSpans := st.model.doc.PieceTable().AddedSpansInRange(viewStartOff, min(fileSize, viewEndOff))
	isUnsavedOffset := func(off int64) bool {
		for _, sp := range unsavedSpans {
			if off >= sp[0] && off < sp[1] {
				return true
			}
			if sp[0] > off {
				break
			}
		}
		return false
	}
	var visMatches []hexMatch
	curMatchIdx := -1
	if len(st.findMatches) > 0 {
		lo := sort.Search(len(st.findMatches), func(i int) bool {
			return st.findMatches[i].end > viewStartOff
		})
		for i := lo; i < len(st.findMatches); i++ {
			if st.findMatches[i].start >= viewEndOff {
				break
			}
			if i == st.findCurrent {
				curMatchIdx = len(visMatches)
			}
			visMatches = append(visMatches, st.findMatches[i])
		}
	}

	selStart, selEnd, hasSel := st.selectionRange()
	cursorRow := st.cursor / bpr
	cursorCol := int(st.cursor % bpr)

	headerBG := theme.Resolve(hexHeaderBG)
	gutterBG := theme.Resolve(hexGutterBG)
	sepColor := theme.Resolve(hexSeparatorColor)
	headerLine := theme.Resolve(hexHeaderLineColor)
	activeRowColor := theme.Resolve(hexActiveRowBG)
	headerActive := theme.Resolve(hexHeaderActiveBG)
	primarySel := theme.Resolve(hexSelBG)
	pairSel := theme.Resolve(hexSelPairBG)
	if !st.focused {
		primarySel = theme.Resolve(hexSelBlurBG)
		pairSel = theme.Resolve(hexSelBlurBG)
	}
	cursorBorder := theme.Resolve(hexCursorBorder)
	pendingBG := theme.Resolve(hexPendingBG)
	pendingBorder := theme.Resolve(hexPendingBorder)
	matchBG := theme.Resolve(hexMatchBG)
	curMatchBG := theme.Resolve(hexCurrentMatchBG)
	curMatchEdge := theme.Resolve(hexCurrentMatchEdge)
	inkColor := theme.Resolve(ink)
	mutedColor := theme.Resolve(muted)

	isDark := theme.Dark
	hoverBG := hexHoverPair.pick(isDark)
	unsavedBG := hexUnsavedBGPair.pick(isDark)
	unsavedBar := hexUnsavedBarPair.pick(isDark)
	byteColor := func(b byte) s.Color {
		switch scheme {
		case hexdoc.ColorSchemeNone:
			return inkColor
		case hexdoc.ColorSchemeDimZeros:
			if b == 0x00 {
				return hexByteClassColors[hexdoc.ByteNull].pick(isDark)
			}
			return inkColor
		case hexdoc.ColorSchemeRainbow:
			return hexRainbowColors[b>>4].pick(isDark)
		case hexdoc.ColorSchemeGradient:
			return hexGradientColors[b].pick(isDark)
		default:
			return hexByteClassColors[hexdoc.ClassifyByte(b)].pick(isDark)
		}
	}

	matchState := func(off int64) (matched bool, isCurrent bool) {
		for idx, fm := range visMatches {
			if off >= fm.start && off < fm.end {
				if idx == curMatchIdx {
					return true, true
				}
				matched = true
			}
		}
		return matched, false
	}

	rowOffsetY := float32((float64(firstRow) - st.scrollRow) * float64(st.rowH))
	byteHexW := st.charW * 2
	visLeft := box.X + m.gutterW
	visRight := visLeft + vw

	// 1. Main scrollable Hex + ASCII content area.
	dataClip := ui.Rect{X: visLeft, Y: box.Y + st.headerH, W: vw, H: vh}
	if vw > 0 && vh > 0 {
		p.Clip(dataClip, 0, func() {
			if m.showASCII {
				divX := visLeft + m.asciiStartX - hexSectionGap*0.5 - st.scrollX
				if divX >= visLeft-1 && divX <= visRight+1 {
					p.Fill(ui.Rect{X: divX, Y: box.Y + st.headerH, W: 1, H: vh}, sepColor, 0)
				}
			}

			// Visual group separator hairlines inside Hex area.
			if m.groupSize > 1 && m.groupExtraX > 0 {
				for g := m.groupSize; g < m.bpr; g += m.groupSize {
					prevEnd := m.hexByteX(g-1) + byteHexW
					nextStart := m.hexByteX(g)
					gx := visLeft + (prevEnd+nextStart)*0.5 - st.scrollX
					if gx >= visLeft-1 && gx <= visRight+1 {
						p.Fill(ui.Rect{X: gx, Y: box.Y + st.headerH, W: 1, H: vh}, sepColor.Alpha(0.5), 0)
					}
				}
			}

			for r := firstRow; r <= lastRow; r++ {
				y := box.Y + st.headerH + rowOffsetY + float32(r-firstRow)*st.rowH
				if r == cursorRow {
					p.Fill(ui.Rect{X: visLeft, Y: y, W: vw, H: st.rowH}, activeRowColor, 0)
				}
				rowBaseOff := r * bpr
				var decodedRow []hexdoc.DecodedCell
				if m.showASCII && rowBaseOff < fileSize {
					asciiLeft := visLeft + m.asciiStartX - st.scrollX
					asciiRight := asciiLeft + m.asciiWidth
					if asciiRight >= visLeft && asciiLeft <= visRight {
						relStart := int(rowBaseOff - viewStartOff)
						relEnd := min(len(viewBytes), relStart+m.bpr)
						if relStart >= 0 && relStart < relEnd {
							decodedRow = hexdoc.DecodeRowCells(viewBytes[relStart:relEnd], decodedEnc, renderCtrl)
						}
					}
				}
				for c := 0; c < m.bpr; c++ {
					hx := visLeft + m.hexByteX(c) - st.scrollX
					ax := visLeft + m.asciiByteX(c) - st.scrollX
					hexVis := hx+byteHexW+4 >= visLeft && hx-2 <= visRight
					asciiVis := m.showASCII && ax+st.charW >= visLeft && ax <= visRight
					if !hexVis && !asciiVis {
						continue
					}

					off := rowBaseOff + int64(c)
					hexRect := ui.Rect{X: hx - 2, Y: y + 1, W: byteHexW + 4, H: st.rowH - 2}
					asciiRect := ui.Rect{X: ax, Y: y + 1, W: st.charW, H: st.rowH - 2}

					// EOF insertion placeholder caret.
					if off >= fileSize {
						if off == st.cursor && (st.insertMode.Peek() || fileSize == 0) {
							if st.pane == hexPaneHex || !m.showASCII {
								if hexVis {
									p.Border(hexRect, cursorBorder, 1.5, 2)
								}
							} else if asciiVis {
								p.Border(asciiRect, cursorBorder, 1.5, 2)
							}
						}
						continue
					}

					localIdx := int(off - viewStartOff)
					if localIdx < 0 || localIdx >= len(viewBytes) {
						continue
					}
					b := viewBytes[localIdx]

					// Unsaved edit indicator (matching VS Code's dirty cell highlight).
					if isUnsavedOffset(off) {
						if hexVis {
							p.Fill(hexRect, unsavedBG, 2)
							p.Fill(ui.Rect{X: hexRect.X + 1, Y: hexRect.Y + hexRect.H - 1.5, W: hexRect.W - 2, H: 1.5}, unsavedBar, 0)
						}
						if asciiVis {
							p.Fill(asciiRect, unsavedBG, 1)
						}
					}

					// Paired hover highlight across Hex & Decoded panes.
					if st.hoverActive && off == st.hoverOffset {
						if hexVis {
							p.Fill(hexRect, hoverBG, 2)
						}
						if asciiVis {
							p.Fill(asciiRect, hoverBG, 1)
						}
					}

					// Search match highlights.
					if matched, isCur := matchState(off); matched {
						bg := matchBG
						if isCur {
							bg = curMatchBG
						}
						if hexVis {
							p.Fill(hexRect, bg, 2)
							if isCur {
								p.Border(hexRect, curMatchEdge, 1, 2)
							}
						}
						if asciiVis {
							p.Fill(asciiRect, bg, 1)
						}
					}

					// Selection & paired cursor highlights.
					inSel := hasSel && off >= selStart && off <= selEnd
					if inSel {
						if st.pane == hexPaneHex || !m.showASCII {
							if hexVis {
								p.Fill(hexRect, primarySel, 2)
							}
							if asciiVis {
								p.Fill(asciiRect, pairSel, 1)
							}
						} else {
							if hexVis {
								p.Fill(hexRect, pairSel, 2)
							}
							if asciiVis {
								p.Fill(asciiRect, primarySel, 1)
							}
						}
					}

					// Active single-byte cursor / pending nibble outline.
					if off == st.cursor {
						if st.nibblePending && st.nibbleOffset == off {
							if hexVis {
								p.Fill(hexRect, pendingBG, 2)
								p.Border(hexRect, pendingBorder, 1.5, 2)
							}
						} else if st.focused {
							if st.pane == hexPaneHex || !m.showASCII {
								if hexVis {
									p.Border(hexRect, cursorBorder, 1.5, 2)
								}
								if asciiVis {
									p.Border(asciiRect, cursorBorder.Alpha(0.55), 1, 1)
								}
							} else {
								if asciiVis {
									p.Border(asciiRect, cursorBorder, 1.5, 1)
								}
								if hexVis {
									p.Border(hexRect, cursorBorder.Alpha(0.55), 1, 2)
								}
							}
						}
					}

					col := byteColor(b)

					// Hex byte text (two uppercase hex digits).
					if hexVis {
						hexStr := hexByteStrings[b]
						if layout := p.ShapeText(hexStr, cellFont, 0); layout != nil {
							ty := y + (st.rowH-layout.Height)/2
							p.Text(layout, hx, ty, col)
						}
					}

					// Optional decoded text glyph (multi-encoding + optional control pictures).
					if asciiVis && c < len(decodedRow) && decodedRow[c].Rune != 0 {
						ch := string(decodedRow[c].Rune)
						if layout := p.ShapeText(ch, cellFont, 0); layout != nil {
							ty := y + (st.rowH-layout.Height)/2
							asciiCol := col
							if !decodedRow[c].Printable {
								asciiCol = col.Alpha(0.60)
							}
							p.Text(layout, ax, ty, asciiCol)
						}
					}
				}
			}
		})
	}

	// 2. Left sticky Offset gutter.
	gutterClip := ui.Rect{X: box.X, Y: box.Y + st.headerH, W: m.gutterW, H: vh}
	if vh > 0 && m.gutterW > 0 {
		p.Clip(gutterClip, 0, func() {
			p.Fill(gutterClip, gutterBG, 0)
			for r := firstRow; r <= lastRow; r++ {
				y := box.Y + st.headerH + rowOffsetY + float32(r-firstRow)*st.rowH
				if r == cursorRow {
					p.Fill(ui.Rect{X: box.X, Y: y, W: m.gutterW, H: st.rowH}, headerActive, 0)
					p.Fill(ui.Rect{X: box.X, Y: y, W: 2, H: st.rowH}, cursorBorder, 0)
				}
				var label string
				if decOffset {
					label = hexdoc.FormatOffsetDecimal(r*bpr, m.digits)
				} else {
					label = hexdoc.FormatOffset(r*bpr, m.digits)
				}
				if layout := p.ShapeText(label, gutterFont, 0); layout != nil {
					ty := y + (st.rowH-layout.Height)/2
					col := mutedColor
					if r == cursorRow {
						col = inkColor
					}
					p.Text(layout, box.X+hexGutterPadX, ty, col)
				}
			}
			p.Fill(ui.Rect{X: box.X + m.gutterW - 1, Y: box.Y + st.headerH, W: 1, H: vh}, headerLine, 0)
		})
	}

	// 3. Top sticky column header (right of gutter).
	headClip := ui.Rect{X: visLeft, Y: box.Y, W: vw, H: st.headerH}
	if vw > 0 && st.headerH > 0 {
		p.Clip(headClip, 0, func() {
			p.Fill(headClip, headerBG, 0)
			for c := 0; c < m.bpr; c++ {
				hx := visLeft + m.hexByteX(c) - st.scrollX
				if hx+byteHexW+4 < visLeft || hx-2 > visRight {
					continue
				}
				if c == cursorCol {
					p.Fill(ui.Rect{X: hx - 2, Y: box.Y, W: byteHexW + 4, H: st.headerH}, headerActive, 0)
					p.Fill(ui.Rect{X: hx - 2, Y: box.Y, W: byteHexW + 4, H: 2}, cursorBorder, 0)
				}
				label := hexColumnLabel(c)
				if layout := p.ShapeText(label, headerFont, 0); layout != nil {
					ty := box.Y + (st.headerH-layout.Height)/2
					col := mutedColor
					if c == cursorCol {
						col = inkColor
					}
					p.Text(layout, hx, ty, col)
				}
			}
			if m.showASCII {
				divX := box.X + m.gutterW + m.asciiStartX - hexSectionGap*0.5 - st.scrollX
				p.Fill(ui.Rect{X: divX, Y: box.Y, W: 1, H: st.headerH}, sepColor, 0)
				asciiHeaderX := box.X + m.gutterW + m.asciiStartX - st.scrollX
				if layout := p.ShapeText(loc.HexDecodedText(), headerFont, 0); layout != nil {
					ty := box.Y + (st.headerH-layout.Height)/2
					p.Text(layout, asciiHeaderX, ty, mutedColor)
				}
			}
			p.Fill(ui.Rect{X: box.X + m.gutterW, Y: box.Y + st.headerH - 1, W: vw, H: 1}, headerLine, 0)
		})
	}

	// 4. Top-left Offset corner header (left side hosts quick settings gear button;
	// clicking the offset label toggles Hex / Dec offset radix).
	cornerBox := ui.Rect{X: box.X, Y: box.Y, W: m.gutterW, H: st.headerH}
	p.Fill(cornerBox, headerBG, 0)
	cornerLabel := loc.HexOffset()
	if decOffset {
		cornerLabel += " (10)"
	} else {
		cornerLabel += " (h)"
	}
	cornerTextX := box.X + hexCornerGearWidth + 2
	if layout := p.ShapeText(cornerLabel, headerFont, max(1, m.gutterW-hexCornerGearWidth-6)); layout != nil {
		ty := box.Y + (st.headerH-layout.Height)/2
		p.Text(layout, cornerTextX, ty, mutedColor)
	}
	p.Fill(ui.Rect{X: box.X + m.gutterW - 1, Y: box.Y, W: 1, H: st.headerH}, headerLine, 0)
	p.Fill(ui.Rect{X: box.X, Y: box.Y + st.headerH - 1, W: m.gutterW, H: 1}, headerLine, 0)

	// 5. Scrollbars matching MyGo's native theme.
	vBar, hBar := st.scrollbars(theme)
	vBar.Box.X += box.X
	vBar.Box.Y += box.Y
	hBar.Box.X += box.X
	hBar.Box.Y += box.Y
	if vBar.Scrolls() {
		p.Scrollbar(vBar, ui.ScrollbarState{
			Hovered:  st.hoverVScroll,
			Dragging: st.dragKind == hexDragVScroll,
		})
	}
	if hBar.Scrolls() {
		p.Scrollbar(hBar, ui.ScrollbarState{
			Hovered:  st.hoverHScroll,
			Dragging: st.dragKind == hexDragHScroll,
		})
	}
}

var hexByteStrings = func() [256]string {
	var t [256]string
	for i := range 256 {
		t[i] = fmt.Sprintf("%02X", i)
	}
	return t
}()

func hexColumnLabel(c int) string {
	if c >= 0 && c < len(hexByteStrings) {
		return hexByteStrings[c]
	}
	return fmt.Sprintf("%02X", c)
}

// --- Atomic Streaming Save, Save As, and Disk Conflict Handling ---

func (a *app) saveHexDocument(d *document, force bool, done func()) {
	if d == nil || d.hexModel == nil || d.hexModel.doc == nil || d.hexModel.saving.Peek() {
		return
	}
	if pathInside(d.path, a.files.moving) {
		a.notifyWarn("", loc.FilesSaveBusy())
		return
	}
	m := d.hexModel
	m.saving.Set(true)
	doc := m.doc
	c := ui.Current()
	go func() {
		_, err := doc.Save(context.Background(), pagedfile.SaveOptions{
			Force: force,
		})
		c.Post(func() {
			m.saving.Set(false)
			if err != nil {
				switch {
				case errors.Is(err, pagedfile.ErrExternalModified):
					a.notifyHexDiskConflict(d)
				case errors.Is(err, pagedfile.ErrConcurrentEdit):
					m.diverged = true
					m.bumpVersion()
					a.notifyWarn("", loc.FilesChangedDuringSave())
				default:
					a.notifyError("", loc.FilesSaveFailed(d.title()), err.Error())
				}
				return
			}
			m.diverged = false
			m.bumpVersion()
			d.preview.Set(false)
			a.reloadContents()
			if done != nil {
				done()
			}
		})
	}()
}

func (a *app) saveAsHexDocument(d *document, done func()) {
	if d == nil || d.hexModel == nil || d.hexModel.doc == nil || d.hexModel.saving.Peek() {
		return
	}
	c := ui.Current()
	if a.files.busy {
		a.notifyWarn("", loc.FilesSaveBusy())
		return
	}
	choose := a.saveDialog
	if choose == nil {
		parent, title := a.dialogParentFor(d), loc.SaveAs()
		choose = func(name string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent:            parent,
				Title:             title,
				DefaultPath:       name,
				CreateDirectories: true,
			})
		}
	}
	m := d.hexModel
	m.saving.Set(true)
	go func() {
		name, err := choose(d.path)
		if err == nil && name != "" {
			name, err = filepath.Abs(name)
			if err == nil {
				name = pathutil.Spelling(name)
			}
		}
		c.Post(func() {
			m.saving.Set(false)
			if err != nil {
				a.notifyError("", err.Error(), "")
				if a.manager != nil {
					a.manager.onQuitCanceled()
				}
				return
			}
			if name == "" || len(a.tabs.viewsOf(d)) == 0 {
				if a.manager != nil {
					a.manager.onQuitCanceled()
				}
				return
			}
			if a.files.busy {
				a.notifyWarn("", loc.FilesSaveBusy())
				return
			}
			if pathutil.Same(d.path, name) {
				a.saveHexDocument(d, false, done)
				return
			}
			for _, other := range a.tabs.Peek() {
				if other.diff == nil && other.hexModel != m && pathutil.Same(other.path, name) {
					a.notifyWarn("", loc.SaveTargetOpen(filepath.Base(name)))
					return
				}
			}
			a.stopLoad()
			a.files.busy, a.files.savingTo = true, name
			m.saving.Set(true)
			oldPath := d.path
			srcDoc := m.doc
			startVer := srcDoc.Version()
			go func() {
				_, writeErr := pagedfile.SaveAtomic(context.Background(), name, pagedfile.SaveOptions{Force: true}, func(w io.Writer) error {
					_, err := srcDoc.PieceTable().WriteTo(w)
					return err
				})
				var reopened *pagedfile.Document
				if writeErr == nil {
					reopened, writeErr = pagedfile.OpenDocument(name, pagedfile.DocumentOptions{
						Encoding: pagedfile.EncodingUTF8,
					})
				}
				c.Post(func() {
					a.files.busy, a.files.savingTo = false, ""
					m.saving.Set(false)
					if writeErr != nil {
						if reopened != nil {
							_ = reopened.Close()
						}
						a.notifyError("", loc.FilesSaveFailed(d.title()), writeErr.Error())
						return
					}
					if len(a.tabs.viewsOf(d)) == 0 {
						_ = reopened.Close()
						return
					}
					oldDoc := m.doc
					if oldDoc != nil && oldDoc.Version() != startVer {
						_ = reopened.Close()
						m.diverged = true
						m.bumpVersion()
						a.notifyWarn("", loc.FilesChangedDuringSave())
						return
					}
					m.doc = reopened
					m.path = name
					m.diverged = false
					if oldDoc != nil {
						_ = oldDoc.Close()
					}
					m.bumpVersion()
					for _, g := range a.tabs.peekAllGroups() {
						if view := g.viewOf(d); view != nil {
							tabs := slices.Clone(g.tabs.Peek())
							view.preview.Set(false)
							view.path = name
							tabs[slices.Index(tabs, view)] = view
							g.tabs.Set(tabs)
						}
					}
					if !pathutil.Same(oldPath, name) {
						a.relocateNavigation(oldPath, name)
					}
					if a.isStandaloneFile(name) {
						a.history.remember(name, false)
					}
					a.reload()
					if done != nil {
						done()
					}
				})
			}()
		})
	}()
}

func (a *app) notifyHexDiskConflict(d *document) {
	if d == nil || d.hexModel == nil {
		return
	}
	a.notify(notificationRequest{
		ID:          diskToastID(d),
		Severity:    notificationError,
		Title:       loc.FilesSaveFailed(d.title()),
		Description: loc.HexDiskConflictDesc(),
		Timeout:     20 * time.Second,
		Actions: []notificationAction{
			{
				Label:   loc.HexDiskConflictOverwrite(),
				Primary: true,
				Run:     func() { a.saveHexDocument(d, true, nil) },
			},
			{
				Label: loc.HexDiskConflictReload(),
				Run:   func() { a.reloadHexDocument(d) },
			},
		},
	})
}

func (a *app) reloadHexDocument(d *document) {
	if d == nil || d.hexModel == nil || d.hexModel.doc == nil || d.hexModel.saving.Peek() {
		return
	}
	m := d.hexModel
	doc := m.doc
	c := ui.Current()
	go func() {
		err := doc.Reload()
		c.Post(func() {
			if err != nil {
				if os.IsNotExist(err) {
					a.notifyError("", loc.FilesOpenFailed(), err.Error())
				} else {
					a.notifyError("", err.Error(), "")
				}
				return
			}
			m.diverged = false
			m.bumpVersion()
			for _, v := range a.tabs.viewsOf(d) {
				if v.hex != nil {
					v.hex.clampCursor()
					v.hex.clampScroll()
					v.hex.bump()
				}
			}
		})
	}()
}
