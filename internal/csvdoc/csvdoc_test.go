package csvdoc

import (
	"reflect"
	"testing"
)

func TestParseAndFormatRoundTrip(t *testing.T) {
	src := "order_no,yunzhanghu_ref,status,amount_yuan,created_at\n" +
		"HS428a,,UNKNOWN,167.00,2026-12-28 05:39:56\n" +
		"\"HS,quoted\",127697,\"hello \"\"world\"\"\",6.00,2026-12-28 04:25:17\n"

	tbl := Parse(src)
	if tbl.RowCount() != 3 || tbl.DataRowCount() != 2 || tbl.Cols != 5 {
		t.Fatalf("unexpected dimensions: rows=%d data=%d cols=%d", tbl.RowCount(), tbl.DataRowCount(), tbl.Cols)
	}
	if !tbl.TrailingNewline {
		t.Fatal("expected TrailingNewline=true")
	}
	if got := tbl.Cell(2, 0); got != "HS,quoted" {
		t.Fatalf("cell(2,0) = %q, want %q", got, "HS,quoted")
	}
	if got := tbl.Cell(2, 2); got != `hello "world"` {
		t.Fatalf("cell(2,2) = %q, want %q", got, `hello "world"`)
	}
	if got := tbl.Format(); got != src {
		t.Fatalf("round-trip mismatch:\ngot:\n%q\nwant:\n%q", got, src)
	}
}

func TestParseRaggedEmptyAndMalformed(t *testing.T) {
	empty := Parse("")
	if empty.RowCount() != 1 || empty.Cols != 1 || empty.Cell(0, 0) != "" {
		t.Fatalf("unexpected empty table: %+v", empty)
	}

	ragged := Parse("a,b\n1,2,3\n4")
	if ragged.TrailingNewline {
		t.Fatal("expected TrailingNewline=false")
	}
	if ragged.Cols != 3 || ragged.RowCount() != 3 {
		t.Fatalf("unexpected ragged dims: rows=%d cols=%d", ragged.RowCount(), ragged.Cols)
	}
	if ragged.Cell(0, 2) != "" || ragged.Cell(1, 2) != "3" || ragged.Cell(2, 1) != "" {
		t.Fatalf("unexpected ragged padding: %+v", ragged.Rows)
	}

	malformed := Parse("a,b\n\"unterminated,2\n3,4")
	if malformed.RowCount() < 2 || malformed.Cols < 2 {
		t.Fatalf("expected fallback parse for malformed CSV, got %+v", malformed)
	}
}

func TestRowAndColumnMutations(t *testing.T) {
	tbl := Parse("h1,h2\na,b\nc,d\n")

	tbl.InsertRow(1)
	if tbl.RowCount() != 4 || tbl.Cell(1, 0) != "" || tbl.Cell(2, 0) != "a" {
		t.Fatalf("after InsertRow(1): %+v", tbl.Rows)
	}
	tbl.InsertRow(4)
	if tbl.RowCount() != 5 || tbl.Cell(4, 0) != "" {
		t.Fatalf("after InsertRow(4): %+v", tbl.Rows)
	}

	if !tbl.DeleteRows(1, 1) || tbl.RowCount() != 4 || tbl.Cell(1, 0) != "a" {
		t.Fatalf("after DeleteRows(1,1): %+v", tbl.Rows)
	}
	// Header row 0 must not be deleted.
	if tbl.DeleteRows(0, 0) {
		t.Fatal("DeleteRows(0,0) should not delete header row")
	}

	tbl.InsertCol(1)
	if tbl.Cols != 3 || !reflect.DeepEqual(tbl.Rows[0], []string{"h1", "", "h2"}) {
		t.Fatalf("after InsertCol(1): %+v", tbl.Rows)
	}

	if !tbl.DeleteCols(1, 1) || tbl.Cols != 2 || !reflect.DeepEqual(tbl.Rows[0], []string{"h1", "h2"}) {
		t.Fatalf("after DeleteCols(1,1): %+v", tbl.Rows)
	}

	// Deleting all columns preserves a single empty column.
	if !tbl.DeleteCols(0, 1) || tbl.Cols != 1 || tbl.Cell(0, 0) != "" {
		t.Fatalf("after deleting all cols: cols=%d rows=%+v", tbl.Cols, tbl.Rows)
	}
}

func TestClipboardFormatParseAndPaste(t *testing.T) {
	tbl := Parse("a,b,c\n1,2,3\n4,5,6\n")

	if got := tbl.FormatClipboard(1, 1, 1, 1); got != "2" {
		t.Fatalf("single cell copy = %q, want %q", got, "2")
	}
	if got := tbl.FormatClipboard(1, 0, 2, 1); got != "1\t2\n4\t5" {
		t.Fatalf("range copy = %q, want %q", got, "1\t2\n4\t5")
	}

	// Fill range with single copied value.
	endR, endC, changed := tbl.Paste(1, 0, 1, 0, 2, 1, ParseClipboard("99"))
	if !changed || endR != 2 || endC != 1 {
		t.Fatalf("single fill paste: end=(%d,%d) changed=%v", endR, endC, changed)
	}
	if tbl.Cell(1, 0) != "99" || tbl.Cell(2, 1) != "99" || tbl.Cell(1, 2) != "3" {
		t.Fatalf("unexpected cells after single fill: %+v", tbl.Rows)
	}

	// Multi-cell paste expands rows & columns automatically.
	grid := ParseClipboard("x\ty\n\"m\tn\"\tz\n")
	endR, endC, changed = tbl.Paste(2, 2, 2, 2, 2, 2, grid)
	if !changed || endR != 3 || endC != 3 || tbl.RowCount() != 4 || tbl.Cols != 4 {
		t.Fatalf("expanding paste: end=(%d,%d) dims=(%d,%d) changed=%v rows=%+v", endR, endC, tbl.RowCount(), tbl.Cols, changed, tbl.Rows)
	}
	if tbl.Cell(2, 2) != "x" || tbl.Cell(2, 3) != "y" || tbl.Cell(3, 2) != "m\tn" || tbl.Cell(3, 3) != "z" {
		t.Fatalf("unexpected cells after expanding paste: %+v", tbl.Rows)
	}
}

func TestDisplayWidthAndComputeBufferEdit(t *testing.T) {
	if got := DisplayWidth("abc"); got != 3 {
		t.Fatalf("DisplayWidth(abc) = %d, want 3", got)
	}
	if got := DisplayWidth("中文a"); got != 5 {
		t.Fatalf("DisplayWidth(中文a) = %d, want 5", got)
	}

	for _, tc := range [][2]string{
		{"名称,金额\n兼职,10.00\n", "名称,金额\n兼职大厅,10.00\n"},
		{"id,name\n1,Alice\n", "id,name\n1,Alice\n,Carol\n"},
		{"id,name\n1,Alice\n,Carol\n", "id,name\n1,Alice\n"},
		{"", "a,b\n"},
		{"a,b\n", ""},
		{"中文", "中字"},
	} {
		start, end, rep, ok := ComputeBufferEdit(tc[0], tc[1])
		if !ok {
			t.Fatalf("expected diff for %q -> %q", tc[0], tc[1])
		}
		if applied := tc[0][:start] + rep + tc[0][end:]; applied != tc[1] {
			t.Fatalf("ComputeBufferEdit(%q -> %q) applied = %q", tc[0], tc[1], applied)
		}
	}
}
