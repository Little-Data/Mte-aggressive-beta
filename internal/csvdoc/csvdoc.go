package csvdoc

import (
	"encoding/csv"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/width"
)

// Table holds a normalized rectangular grid parsed from a CSV document.
// Row 0 is the header row; rows 1..len(Rows)-1 are data rows (numbered 1..N in the UI).
type Table struct {
	Rows            [][]string
	Cols            int
	Delimiter       rune
	TrailingNewline bool
}

// Parse decodes CSV text into a rectangular Table.
// Malformed quotes are handled permissively; if the standard CSV reader still
// fails, Parse falls back to line-by-line delimiter splitting so any file opens.
func Parse(text string) *Table {
	t := &Table{
		Delimiter: ',',
	}
	if text == "" {
		t.Rows = [][]string{{""}}
		t.Cols = 1
		return t
	}
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	t.TrailingNewline = strings.HasSuffix(text, "\n")

	rows, err := parseStrict(text, t.Delimiter)
	if err != nil {
		rows = parseFallback(text, t.Delimiter)
	}
	if len(rows) == 0 {
		rows = [][]string{{""}}
	}

	maxCols := 1
	for _, r := range rows {
		if len(r) > maxCols {
			maxCols = len(r)
		}
	}
	for i := range rows {
		if len(rows[i]) < maxCols {
			padded := make([]string, maxCols)
			copy(padded, rows[i])
			rows[i] = padded
		}
	}
	t.Rows = rows
	t.Cols = maxCols
	return t
}

func parseStrict(text string, delim rune) ([][]string, error) {
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = delim
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var rows [][]string
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, rec)
	}
	return rows, nil
}

func parseFallback(text string, delim rune) [][]string {
	trimmed := strings.TrimSuffix(text, "\n")
	if trimmed == "" {
		return [][]string{{""}}
	}
	sep := string(delim)
	lines := strings.Split(trimmed, "\n")
	rows := make([][]string, len(lines))
	for i, line := range lines {
		rows[i] = strings.Split(line, sep)
	}
	return rows
}

// Clone returns a deep copy of t.
func (t *Table) Clone() *Table {
	if t == nil {
		return nil
	}
	rows := make([][]string, len(t.Rows))
	for i, r := range t.Rows {
		rows[i] = slices.Clone(r)
	}
	return &Table{
		Rows:            rows,
		Cols:            t.Cols,
		Delimiter:       t.Delimiter,
		TrailingNewline: t.TrailingNewline,
	}
}

// RowCount returns total rows including the header row (row 0).
func (t *Table) RowCount() int {
	if t == nil {
		return 0
	}
	return len(t.Rows)
}

// DataRowCount returns the number of data rows excluding the header row.
func (t *Table) DataRowCount() int {
	if t == nil || len(t.Rows) <= 1 {
		return 0
	}
	return len(t.Rows) - 1
}

// Cell returns the string at (row, col), or "" when out of range.
func (t *Table) Cell(row, col int) string {
	if t == nil || row < 0 || row >= len(t.Rows) || col < 0 || col >= len(t.Rows[row]) {
		return ""
	}
	return t.Rows[row][col]
}

// SetCell sets (row, col) to value and reports whether the table changed.
func (t *Table) SetCell(row, col int, value string) bool {
	if t == nil || row < 0 || row >= len(t.Rows) || col < 0 || col >= t.Cols {
		return false
	}
	if t.Rows[row][col] == value {
		return false
	}
	t.Rows[row][col] = value
	return true
}

// ClearRange clears all cells within the inclusive rectangle [r0..r1] x [c0..c1].
func (t *Table) ClearRange(r0, c0, r1, c1 int) bool {
	if t == nil || len(t.Rows) == 0 || t.Cols == 0 {
		return false
	}
	r0, r1 = normalizeRange(r0, r1, 0, len(t.Rows)-1)
	c0, c1 = normalizeRange(c0, c1, 0, t.Cols-1)
	if r0 > r1 || c0 > c1 {
		return false
	}
	changed := false
	for r := r0; r <= r1; r++ {
		for c := c0; c <= c1; c++ {
			if t.Rows[r][c] != "" {
				t.Rows[r][c] = ""
				changed = true
			}
		}
	}
	return changed
}

// InsertRow inserts a blank row at index at (clamped to [0..len(Rows)]).
func (t *Table) InsertRow(at int) int {
	if t == nil {
		return 0
	}
	if t.Cols < 1 {
		t.Cols = 1
	}
	at = max(0, min(at, len(t.Rows)))
	row := make([]string, t.Cols)
	t.Rows = slices.Insert(t.Rows, at, row)
	return at
}

// DeleteRows deletes the inclusive row range [r0..r1].
// Header row 0 is preserved when deleting data rows; if all rows would be
// deleted, a single blank header row is retained.
func (t *Table) DeleteRows(r0, r1 int) bool {
	if t == nil || len(t.Rows) == 0 {
		return false
	}
	if r0 > r1 {
		r0, r1 = r1, r0
	}
	// Preserve header row (row 0) when deleting data rows.
	if r0 < 1 {
		r0 = 1
	}
	if r1 >= len(t.Rows) {
		r1 = len(t.Rows) - 1
	}
	if r0 > r1 {
		return false
	}
	t.Rows = slices.Delete(t.Rows, r0, r1+1)
	return true
}

// InsertCol inserts a blank column at index at (clamped to [0..Cols]).
func (t *Table) InsertCol(at int) int {
	if t == nil {
		return 0
	}
	at = max(0, min(at, t.Cols))
	for i := range t.Rows {
		t.Rows[i] = slices.Insert(t.Rows[i], at, "")
	}
	t.Cols++
	return at
}

// DeleteCols deletes the inclusive column range [c0..c1].
// At least one column is always retained; deleting all columns clears column 0.
func (t *Table) DeleteCols(c0, c1 int) bool {
	if t == nil || t.Cols == 0 {
		return false
	}
	c0, c1 = normalizeRange(c0, c1, 0, t.Cols-1)
	if c0 > c1 {
		return false
	}
	if c0 == 0 && c1 == t.Cols-1 {
		changed := t.Cols > 1
		for i := range t.Rows {
			if len(t.Rows[i]) > 0 && t.Rows[i][0] != "" {
				changed = true
			}
			t.Rows[i] = []string{""}
		}
		t.Cols = 1
		return changed
	}
	for i := range t.Rows {
		t.Rows[i] = slices.Delete(t.Rows[i], c0, c1+1)
	}
	t.Cols -= c1 - c0 + 1
	return true
}

// Format serializes the table back into RFC 4180 CSV text using '\n' line endings.
func (t *Table) Format() string {
	if t == nil || len(t.Rows) == 0 {
		return ""
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	if t.Delimiter != 0 {
		w.Comma = t.Delimiter
	}
	w.UseCRLF = false
	for _, row := range t.Rows {
		_ = w.Write(row)
	}
	w.Flush()
	out := b.String()
	if !t.TrailingNewline {
		out = strings.TrimSuffix(out, "\n")
	}
	return out
}

// FormatClipboard encodes the inclusive range [r0..r1] x [c0..c1] for the
// clipboard. A single cell returns its raw value; multiple cells use TSV.
func (t *Table) FormatClipboard(r0, c0, r1, c1 int) string {
	if t == nil || len(t.Rows) == 0 || t.Cols == 0 {
		return ""
	}
	r0, r1 = normalizeRange(r0, r1, 0, len(t.Rows)-1)
	c0, c1 = normalizeRange(c0, c1, 0, t.Cols-1)
	if r0 > r1 || c0 > c1 {
		return ""
	}
	if r0 == r1 && c0 == c1 {
		return t.Rows[r0][c0]
	}
	var b strings.Builder
	for r := r0; r <= r1; r++ {
		if r > r0 {
			b.WriteByte('\n')
		}
		for c := c0; c <= c1; c++ {
			if c > c0 {
				b.WriteByte('\t')
			}
			writeTSVField(&b, t.Rows[r][c])
		}
	}
	return b.String()
}

func writeTSVField(b *strings.Builder, s string) {
	if !strings.ContainsAny(s, "\t\n\r\"") {
		b.WriteString(s)
		return
	}
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			b.WriteString(`""`)
		} else {
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
}

// ParseClipboard decodes clipboard text into a 2D cell grid.
// Multi-cell TSV (from Excel, Sheets, or MTE) is parsed with RFC 4180 quote
// handling; single-line text without tabs is returned as a single cell.
func ParseClipboard(text string) [][]string {
	if text == "" {
		return nil
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if strings.ContainsAny(text, "\t\n") {
		text = strings.TrimSuffix(text, "\n")
	}
	if !strings.ContainsAny(text, "\t\n") {
		return [][]string{{text}}
	}
	r := csv.NewReader(strings.NewReader(text))
	r.Comma = '\t'
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	var rows [][]string
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Fallback to simple line/tab split.
			lines := strings.Split(text, "\n")
			rows = make([][]string, len(lines))
			for i, line := range lines {
				rows[i] = strings.Split(line, "\t")
			}
			return rows
		}
		rows = append(rows, rec)
	}
	return rows
}

// Paste applies a parsed clipboard grid onto the table.
// A 1x1 grid fills the selected rectangle [selR0..selR1] x [selC0..selC1];
// larger grids paste starting at (startRow, startCol) and expand the table as needed.
// Returns the bottom-right pasted cell coordinates and whether any cell changed.
func (t *Table) Paste(startRow, startCol, selR0, selC0, selR1, selC1 int, grid [][]string) (endR, endC int, changed bool) {
	if t == nil || len(grid) == 0 || len(grid[0]) == 0 {
		return startRow, startCol, false
	}
	if startRow < 0 {
		startRow = 0
	}
	if startCol < 0 {
		startCol = 0
	}
	if len(grid) == 1 && len(grid[0]) == 1 {
		val := grid[0][0]
		r0, r1 := normalizeRange(selR0, selR1, 0, len(t.Rows)-1)
		c0, c1 := normalizeRange(selC0, selC1, 0, t.Cols-1)
		if r0 <= r1 && c0 <= c1 {
			for r := r0; r <= r1; r++ {
				for c := c0; c <= c1; c++ {
					if t.Rows[r][c] != val {
						t.Rows[r][c] = val
						changed = true
					}
				}
			}
			return r1, c1, changed
		}
		return startRow, startCol, t.SetCell(startRow, startCol, val)
	}

	gridCols := 0
	for _, row := range grid {
		if len(row) > gridCols {
			gridCols = len(row)
		}
	}
	if gridCols == 0 {
		return startRow, startCol, false
	}
	needRows := startRow + len(grid)
	needCols := startCol + gridCols
	if needCols > t.Cols {
		grow := needCols - t.Cols
		for i := range t.Rows {
			t.Rows[i] = append(t.Rows[i], make([]string, grow)...)
		}
		t.Cols = needCols
		changed = true
	}
	for len(t.Rows) < needRows {
		t.Rows = append(t.Rows, make([]string, t.Cols))
		changed = true
	}
	for dr, row := range grid {
		for dc, val := range row {
			if t.Rows[startRow+dr][startCol+dc] != val {
				t.Rows[startRow+dr][startCol+dc] = val
				changed = true
			}
		}
	}
	return startRow + len(grid) - 1, startCol + gridCols - 1, changed
}

// ColumnDisplayWidths estimates the monospace cell display width (in half-width
// character units) for each column from the header and up to maxSampleRows data rows.
func (t *Table) ColumnDisplayWidths(maxSampleRows int) []int {
	if t == nil || t.Cols == 0 {
		return nil
	}
	widths := make([]int, t.Cols)
	limit := len(t.Rows)
	if maxSampleRows > 0 && limit > maxSampleRows+1 {
		limit = maxSampleRows + 1
	}
	for r := 0; r < limit; r++ {
		row := t.Rows[r]
		for c := 0; c < t.Cols && c < len(row); c++ {
			if w := DisplayWidth(row[c]); w > widths[c] {
				widths[c] = w
			}
		}
	}
	return widths
}

// ColumnDisplayWidth estimates the display width for a single column across all
// rows (or up to maxSampleRows data rows when > 0).
func (t *Table) ColumnDisplayWidth(col, maxSampleRows int) int {
	if t == nil || col < 0 || col >= t.Cols {
		return 0
	}
	limit := len(t.Rows)
	if maxSampleRows > 0 && limit > maxSampleRows+1 {
		limit = maxSampleRows + 1
	}
	best := 0
	for r := 0; r < limit; r++ {
		if w := DisplayWidth(t.Rows[r][col]); w > best {
			best = w
		}
	}
	return best
}

// DisplayWidth estimates monospace visual column width of s when shown on a single line.
func DisplayWidth(s string) int {
	w := 0
	for _, r := range s {
		switch r {
		case '\n', '\r':
			w += 2 // rendered as " ↵" / single-line separator
		case '\t':
			w += 4
		default:
			if r < 0x20 {
				continue
			}
			switch width.LookupRune(r).Kind() {
			case width.EastAsianWide, width.EastAsianFullwidth:
				w += 2
			default:
				w++
			}
		}
	}
	return w
}

// SingleLinePreview converts embedded newlines and tabs into visible single-line
// placeholders for compact table cell painting without mutating stored data.
func SingleLinePreview(s string) string {
	if !strings.ContainsAny(s, "\r\n\t") {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", " ↵ ")
	s = strings.ReplaceAll(s, "\n", " ↵ ")
	s = strings.ReplaceAll(s, "\r", " ↵ ")
	s = strings.ReplaceAll(s, "\t", "    ")
	return s
}

// ComputeBufferEdit computes a minimal UTF-8-safe byte replacement transforming
// oldText into newText. Returns ok=false when the two strings are identical.
func ComputeBufferEdit(oldText, newText string) (start, end int, replacement string, ok bool) {
	if oldText == newText {
		return 0, 0, "", false
	}
	prefix := 0
	maxPrefix := min(len(oldText), len(newText))
	for prefix < maxPrefix && oldText[prefix] == newText[prefix] {
		prefix++
	}
	// Back up to a UTF-8 rune boundary in both strings.
	for prefix > 0 && ((prefix < len(oldText) && !utf8.RuneStart(oldText[prefix])) || (prefix < len(newText) && !utf8.RuneStart(newText[prefix]))) {
		prefix--
	}

	oldEnd := len(oldText)
	newEnd := len(newText)
	for oldEnd > prefix && newEnd > prefix && oldText[oldEnd-1] == newText[newEnd-1] {
		oldEnd--
		newEnd--
	}
	// Advance to a UTF-8 rune boundary in both strings.
	for (oldEnd < len(oldText) && !utf8.RuneStart(oldText[oldEnd])) || (newEnd < len(newText) && !utf8.RuneStart(newText[newEnd])) {
		oldEnd++
		newEnd++
	}
	return prefix, oldEnd, newText[prefix:newEnd], true
}

func normalizeRange(a, b, lo, hi int) (int, int) {
	if a > b {
		a, b = b, a
	}
	a = max(a, lo)
	b = min(b, hi)
	return a, b
}
