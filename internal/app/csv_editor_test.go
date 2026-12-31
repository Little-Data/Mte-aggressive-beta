package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mte/internal/loc"
)

func csvCellCenter(st *csvEditorState, row, col int) ui.Point {
	b := st.gridEl.Bounds()
	r, ok := st.cellRect(row, col)
	if !ok {
		return ui.Point{}
	}
	return ui.Point{X: b.X + r.X + r.W/2, Y: b.Y + r.Y + r.H/2}
}

func csvRowHeaderCenter(st *csvEditorState, row int) ui.Point {
	b := st.gridEl.Bounds()
	y := st.headerH + float32(row-1)*st.rowH - st.scrollY + st.rowH/2
	return ui.Point{X: b.X + st.gutterW/2, Y: b.Y + y}
}

func csvCornerCenter(st *csvEditorState) ui.Point {
	b := st.gridEl.Bounds()
	return ui.Point{X: b.X + st.gutterW/2, Y: b.Y + st.headerH/2}
}

func TestCSVEditorOpenAutoWidthAndVirtualScroll(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	sb.WriteString("id,order_no,status,amount_yuan,created_at\n")
	for i := 1; i <= 500; i++ {
		fmt.Fprintf(&sb, "%d,HS428a231ba11d495b9618719d538e1ddf,SUCCEEDED,%.2f,2026-12-28 05:39:%02d\n",
			i, float64(i)*3.5, i%60)
	}
	write(t, root, "orders.csv", sb.String())

	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("orders.csv") })
	click(t, tt, "orders.csv")
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorCSV })

	d := a.current()
	st := d.ensureCSV()
	if st.table == nil || st.table.DataRowCount() != 500 || st.table.Cols != 5 {
		t.Fatalf("unexpected CSV table: %+v", st.table)
	}

	// Column widths should reflect content width (order_no much wider than id).
	if len(st.colWidths) != 5 {
		t.Fatalf("expected 5 colWidths, got %d", len(st.colWidths))
	}
	if st.colWidths[1] <= st.colWidths[0]*2 {
		t.Fatalf("expected order_no col (%v) to be much wider than id col (%v)", st.colWidths[1], st.colWidths[0])
	}

	// Virtual vertical scrolling should advance scrollY smoothly.
	gridCenter := st.gridEl.Bounds().Center()
	tt.Scroll(gridCenter, 0, 240)
	if st.scrollY <= 0 {
		t.Fatalf("expected virtual vertical scroll to advance scrollY, got %v", st.scrollY)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestCSVEditorSelectionAndDoubleClickEdit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "data.csv", "name,status,amount\nAlice,UNKNOWN,10.00\nBob,SUCCEEDED,25.50\nCarol,FAILED,3.00\n")

	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("data.csv") })
	click(t, tt, "data.csv")
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorCSV })

	d := a.current()
	st := d.ensureCSV()

	// Single-click cell (row 1, col 1 -> "UNKNOWN").
	tt.ClickAt(csvCellCenter(st, 1, 1))
	if r0, c0, r1, c1, ok := st.selectionBounds(); !ok || r0 != 1 || c0 != 1 || r1 != 1 || c1 != 1 {
		t.Fatalf("single click cell selection = (%d,%d..%d,%d ok=%v), want (1,1..1,1)", r0, c0, r1, c1, ok)
	}
	if st.editing.Peek().active {
		t.Fatal("single click should not enter edit mode")
	}

	// Double-click cell (row 1, col 1) enters inline edit mode; type + Enter commits.
	tt.ClickCount(csvCellCenter(st, 1, 1), 2)
	until(t, tt, func() bool { return st.editing.Peek().active })
	tt.Type("PAID")
	tt.Key(0, ui.KeyEnter)
	until(t, tt, func() bool { return !st.editing.Peek().active })

	if got := st.table.Cell(1, 1); got != "PAID" {
		t.Fatalf("after double-click edit cell(1,1) = %q, want %q", got, "PAID")
	}
	if !strings.Contains(d.edit.Buffer.String(), "Alice,PAID,10.00") {
		t.Fatalf("underlying buffer not updated: %q", d.edit.Buffer.String())
	}
	if !d.modified() {
		t.Fatal("document should be marked modified after cell edit")
	}
	// Enter should move selection down to row 2, col 1.
	if st.focusRow != 2 || st.focusCol != 1 {
		t.Fatalf("after Enter focus = (%d,%d), want (2,1)", st.focusRow, st.focusCol)
	}

	// Double-click column header (row 0, col 2) and press Escape to cancel.
	tt.ClickCount(csvCellCenter(st, 0, 2), 2)
	until(t, tt, func() bool { return st.editing.Peek().active && st.editing.Peek().row == 0 })
	tt.Type("price")
	tt.Key(0, ui.KeyEscape)
	until(t, tt, func() bool { return !st.editing.Peek().active })
	if got := st.table.Cell(0, 2); got != "amount" {
		t.Fatalf("Escape should cancel header edit, got %q", got)
	}

	// Row selection via clicking row index header 2.
	tt.ClickAt(csvRowHeaderCenter(st, 2))
	if st.selMode != csvSelRow {
		t.Fatalf("expected csvSelRow after clicking row header, got %v", st.selMode)
	}
	if r0, c0, r1, c1, ok := st.selectionBounds(); !ok || r0 != 2 || c0 != 0 || r1 != 2 || c1 != 2 {
		t.Fatalf("row selection bounds = (%d,%d..%d,%d ok=%v), want (2,0..2,2)", r0, c0, r1, c1, ok)
	}

	// Column selection via clicking column header 1.
	tt.ClickAt(csvCellCenter(st, 0, 1))
	if st.selMode != csvSelCol {
		t.Fatalf("expected csvSelCol after clicking column header, got %v", st.selMode)
	}
	if r0, c0, r1, c1, ok := st.selectionBounds(); !ok || r0 != 0 || c0 != 1 || r1 != 3 || c1 != 1 {
		t.Fatalf("col selection bounds = (%d,%d..%d,%d ok=%v), want (0,1..3,1)", r0, c0, r1, c1, ok)
	}

	// Corner click selects entire table.
	tt.ClickAt(csvCornerCenter(st))
	if st.selMode != csvSelAll {
		t.Fatalf("expected csvSelAll after corner click, got %v", st.selMode)
	}

	// Undo restores original "UNKNOWN".
	tt.Key(ui.Cmd, ui.KeyZ)
	if got := st.table.Cell(1, 1); got != "UNKNOWN" {
		t.Fatalf("after Cmd+Z cell(1,1) = %q, want %q", got, "UNKNOWN")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestCSVEditorContextMenuRowColAndClipboard(t *testing.T) {
	root := t.TempDir()
	write(t, root, "sheet.csv", "colA,colB\n10,20\n30,40\n")

	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("sheet.csv") })
	click(t, tt, "sheet.csv")
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorCSV })

	d := a.current()
	st := d.ensureCSV()

	// 1. Right-click row header 1 -> Copy -> verify TSV clipboard.
	tt.RightClickAt(csvRowHeaderCenter(st, 1))
	chooseMenuItem(t, tt, loc.Copy())
	if got := tt.Clipboard(); got != "10\t20" {
		t.Fatalf("row Copy clipboard = %q, want %q", got, "10\t20")
	}

	// 2. Right-click row header 1 -> Insert Row Below.
	tt.RightClickAt(csvRowHeaderCenter(st, 1))
	chooseMenuItem(t, tt, loc.CsvInsertRowBelow())
	if st.table.DataRowCount() != 3 || st.table.Cell(2, 0) != "" || st.table.Cell(3, 0) != "30" {
		t.Fatalf("after Insert Row Below: rows=%+v", st.table.Rows)
	}

	// 3. Right-click new blank row 2 -> Paste previously copied row ("10\t20").
	tt.RightClickAt(csvRowHeaderCenter(st, 2))
	chooseMenuItem(t, tt, loc.Paste())
	if st.table.Cell(2, 0) != "10" || st.table.Cell(2, 1) != "20" {
		t.Fatalf("after Paste into inserted row: rows=%+v", st.table.Rows)
	}

	// 4. Right-click row header 2 -> Delete Row.
	tt.RightClickAt(csvRowHeaderCenter(st, 2))
	chooseMenuItem(t, tt, loc.CsvDeleteRow())
	if st.table.DataRowCount() != 2 || st.table.Cell(2, 0) != "30" {
		t.Fatalf("after Delete Row: rows=%+v", st.table.Rows)
	}

	// 5. Right-click column header 0 -> Insert Column Right.
	tt.RightClickAt(csvCellCenter(st, 0, 0))
	chooseMenuItem(t, tt, loc.CsvInsertColumnRight())
	if st.table.Cols != 3 || st.table.Cell(0, 1) != "" || st.table.Cell(0, 2) != "colB" {
		t.Fatalf("after Insert Column Right: cols=%d rows=%+v", st.table.Cols, st.table.Rows)
	}

	// 6. Right-click column header 1 -> Delete Column.
	tt.RightClickAt(csvCellCenter(st, 0, 1))
	chooseMenuItem(t, tt, loc.CsvDeleteColumn())
	if st.table.Cols != 2 || st.table.Cell(0, 1) != "colB" {
		t.Fatalf("after Delete Column: cols=%d rows=%+v", st.table.Cols, st.table.Rows)
	}

	// 7. Right-click data cell (1, 0) -> Cut clears cell & copies value.
	tt.RightClickAt(csvCellCenter(st, 1, 0))
	chooseMenuItem(t, tt, loc.Cut())
	if got := tt.Clipboard(); got != "10" {
		t.Fatalf("cell Cut clipboard = %q, want %q", got, "10")
	}
	if got := st.table.Cell(1, 0); got != "" {
		t.Fatalf("cell(1,0) after Cut = %q, want empty", got)
	}

	// 8. Switch to Text Editor via reopenTabWithEditor and confirm shared edits stay synced.
	a.reopenTabWithEditor(d, editorText, false)
	until(t, tt, func() bool { return d.peekKind() == editorText })
	if got := d.edit.Buffer.String(); got != "colA,colB\n,20\n30,40\n" {
		t.Fatalf("buffer after switching to text editor = %q", got)
	}

	// Edit in text buffer and switch back to CSV Editor: table reflects text change.
	d.edit.Buffer.Edit(editor.Edit{Start: len("colA,colB\n"), End: len("colA,colB\n"), Text: "99"})
	d.refreshBuffer()
	a.reopenTabWithEditor(d, editorCSV, false)
	until(t, tt, func() bool { return d.peekKind() == editorCSV })
	if got := d.ensureCSV().table.Cell(1, 0); got != "99" {
		t.Fatalf("CSV table after text edit = %q, want %q", got, "99")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestCSVEditorTrailingVirtualBlankRow(t *testing.T) {
	root := t.TempDir()
	src := "id,name\n1,Alice\n2,Bob\n"
	write(t, root, "append.csv", src)

	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("append.csv") })
	click(t, tt, "append.csv")
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorCSV })

	d := a.current()
	st := d.ensureCSV()
	if st.table.DataRowCount() != 2 || st.displayDataRowCount() != 3 {
		t.Fatalf("expected 2 real rows and 3 displayed rows, got real=%d disp=%d", st.table.DataRowCount(), st.displayDataRowCount())
	}
	if d.modified() || d.edit.Buffer.String() != src {
		t.Fatalf("virtual blank row should not modify document: modified=%v buf=%q", d.modified(), d.edit.Buffer.String())
	}

	// Single-click the virtual trailing blank row (row 3, col 1): selects without modifying file.
	tt.ClickAt(csvCellCenter(st, 3, 1))
	if r0, c0, r1, c1, ok := st.selectionBounds(); !ok || r0 != 3 || c0 != 1 || r1 != 3 || c1 != 1 {
		t.Fatalf("phantom row selection = (%d,%d..%d,%d ok=%v), want (3,1..3,1)", r0, c0, r1, c1, ok)
	}
	if d.modified() || st.table.DataRowCount() != 2 {
		t.Fatal("clicking virtual blank row must not modify file")
	}

	// Double-clicking the virtual blank row and pressing Enter with empty text must not materialize a row.
	tt.ClickCount(csvCellCenter(st, 3, 1), 2)
	until(t, tt, func() bool { return st.editing.Peek().active })
	tt.Key(0, ui.KeyEnter)
	until(t, tt, func() bool { return !st.editing.Peek().active })
	if d.modified() || st.table.DataRowCount() != 2 {
		t.Fatalf("committing empty text on virtual blank row should not materialize row: modified=%v rows=%d", d.modified(), st.table.DataRowCount())
	}

	// Double-clicking the virtual blank row and typing text materializes row 3 and creates a new virtual row 4.
	tt.ClickCount(csvCellCenter(st, 3, 1), 2)
	until(t, tt, func() bool { return st.editing.Peek().active })
	tt.Type("Carol")
	tt.Key(0, ui.KeyEnter)
	until(t, tt, func() bool { return !st.editing.Peek().active })
	if st.table.DataRowCount() != 3 || st.displayDataRowCount() != 4 || st.table.Cell(3, 1) != "Carol" {
		t.Fatalf("after typing in virtual row: real=%d disp=%d cell=%q", st.table.DataRowCount(), st.displayDataRowCount(), st.table.Cell(3, 1))
	}
	if !d.modified() || d.edit.Buffer.String() != "id,name\n1,Alice\n2,Bob\n,Carol\n" {
		t.Fatalf("unexpected buffer after appending via virtual row: %q", d.edit.Buffer.String())
	}
	// Pressing Enter should move focus down into the newly spawned virtual row 4.
	if st.focusRow != 4 || st.focusCol != 1 {
		t.Fatalf("expected focus on new virtual row (4,1), got (%d,%d)", st.focusRow, st.focusCol)
	}

	// Select All should only select real rows (0..3), not virtual row 4.
	tt.ClickAt(csvCornerCenter(st))
	if r0, _, r1, _, ok := st.selectionBounds(); !ok || r0 != 0 || r1 != 3 {
		t.Fatalf("Select All should cover real rows 0..3 only, got %d..%d (ok=%v)", r0, r1, ok)
	}

	// Paste onto virtual row 4 materializes it.
	tt.SetClipboard("4\tDave")
	tt.ClickAt(csvCellCenter(st, 4, 0))
	tt.Key(ui.Cmd, ui.KeyV)
	if st.table.DataRowCount() != 4 || st.displayDataRowCount() != 5 || st.table.Cell(4, 0) != "4" || st.table.Cell(4, 1) != "Dave" {
		t.Fatalf("after pasting into virtual row: real=%d disp=%d rows=%+v", st.table.DataRowCount(), st.displayDataRowCount(), st.table.Rows)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}
