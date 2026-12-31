package app

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// A tab dragged from another instance lands as a file tab: the unsaved
// text it carried becomes this instance's unsaved edits, a file already
// open here is activated without losing local edits, and the empty path
// of a special tab is ignored.
func TestTabCrossInstanceDrop(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "hello\n")
	a, tt := testApp(t, root)
	at := ui.Point{X: 700, Y: 350}
	drop := func(p tabDragPayload) transfer.Operation {
		t.Helper()
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		data := transfer.New(transfer.NewItem(transfer.Bytes(mteTabDragFormat, b)))
		return tt.DropData(at, data, transfer.Copy|transfer.Move)
	}

	// An unopened file: the carried text opens as this instance's edits.
	if op := drop(tabDragPayload{V: 1, Path: filepath.Join(root, "a.txt"), Dirty: true, Modified: "hello\nworld\n", Ending: "\n"}); op == transfer.None {
		t.Fatal("no drop target took the tab")
	}
	until(t, tt, func() bool {
		d := a.current()
		return d != nil && d.edit != nil && d.edit.Buffer.String() == "hello\nworld\n"
	})
	d := a.current()
	if !d.modified() || !d.dirty() {
		t.Fatal("carried text should mark the tab unsaved")
	}

	// An open file: the drop activates it, keeps one tab, and leaves the
	// edits made here in place.
	n := len(a.tabs.Peek())
	if op := drop(tabDragPayload{V: 1, Path: filepath.Join(root, "a.txt")}); op == transfer.None {
		t.Fatal("no drop target took the tab")
	}
	until(t, tt, func() bool { return a.current() == d })
	if got := len(a.tabs.Peek()); got != n {
		t.Fatalf("open file opened again: %d tabs, want %d", got, n)
	}
	if got := d.edit.Buffer.String(); got != "hello\nworld\n" {
		t.Fatalf("the drop replaced local edits: %q", got)
	}

	// A special tab sends no path, which the target ignores.
	if op := drop(tabDragPayload{V: 1}); op == transfer.None {
		t.Fatal("no drop target took the tab")
	}
	if got := len(a.tabs.Peek()); got != n {
		t.Fatalf("an empty path opened a tab: %d tabs, want %d", got, n)
	}
}
