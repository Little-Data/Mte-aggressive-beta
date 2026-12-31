package app

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mte/internal/loc"
)

func TestSearchOpenFileHighlights(t *testing.T) {
	root := t.TempDir()
	const content = "intro\nfirst https://one.example and https://two.example\nmiddle\nlast https://three.example\n"
	write(t, root, "CODE_OF_CONDUCT.md", content)
	write(t, root, "other.txt", "no matches here\n")

	a, tt := testApp(t, root)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Type("https://")
	waitSearch(t, tt, loc.SearchCount(1, 3))

	// Open the first match from the search results tree.
	tt.Key(ui.Cmd, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	until(t, tt, func() bool { return a.current() != nil })
	tt.Frame()

	d := a.current()
	if d.title() != "CODE_OF_CONDUCT.md" || d.edit == nil {
		t.Fatalf("expected CODE_OF_CONDUCT.md text editor, got %v", d)
	}
	p := a.palette()
	if len(d.edit.TextBackgrounds) != 3 {
		t.Fatalf("expected 3 highlighted matches in editor, got %+v", d.edit.TextBackgrounds)
	}
	bufText := d.edit.Buffer.String()
	for i, bg := range d.edit.TextBackgrounds {
		if got := bufText[bg.Start:bg.End]; got != "https://" {
			t.Fatalf("highlight %d covers %q, want %q", i, got, "https://")
		}
	}
	// Match 0 is the focused match; matches 1 and 2 use the other-match color.
	if d.edit.TextBackgrounds[0].Color != p.searchMatchBG ||
		d.edit.TextBackgrounds[1].Color != p.searchMatchOtherBG ||
		d.edit.TextBackgrounds[2].Color != p.searchMatchOtherBG {
		t.Fatalf("unexpected highlight colors: %+v (active=%v other=%v)",
			d.edit.TextBackgrounds, p.searchMatchBG, p.searchMatchOtherBG)
	}
	// Two unique matched lines (line index 1 and line index 3) produce 2 scroll marks.
	if len(d.edit.ScrollMarks) != 2 ||
		d.edit.ScrollMarks[0].Start != 1 || d.edit.ScrollMarks[0].Color != p.searchMatchBG ||
		d.edit.ScrollMarks[1].Start != 3 || d.edit.ScrollMarks[1].Color != p.searchMatchOtherBG {
		t.Fatalf("unexpected scroll marks: %+v", d.edit.ScrollMarks)
	}

	// Navigating to the third match moves the focused highlight color to match 2.
	v := a.searchOptions.view
	hits := v.results.Peek().groups["CODE_OF_CONDUCT.md"]
	v.open(hits[2])
	tt.Frame()
	if d.edit.TextBackgrounds[0].Color != p.searchMatchOtherBG || d.edit.TextBackgrounds[2].Color != p.searchMatchBG {
		t.Fatalf("focused highlight did not move to match 2: %+v", d.edit.TextBackgrounds)
	}
	if d.edit.ScrollMarks[0].Color != p.searchMatchOtherBG || d.edit.ScrollMarks[1].Color != p.searchMatchBG {
		t.Fatalf("focused scroll mark did not move to line 3: %+v", d.edit.ScrollMarks)
	}

	// Clearing LSP document highlights must NOT clear search highlights.
	d.setLSPHighlights([]editor.TextBackground{{Start: 0, End: 5, Color: s.RGBA(100, 100, 100, 0.3)}})
	if len(d.edit.TextBackgrounds) != 4 {
		t.Fatalf("expected merged LSP + search highlights (4), got %d", len(d.edit.TextBackgrounds))
	}
	a.clearLSPDocumentHighlights(d)
	if len(d.edit.TextBackgrounds) != 3 {
		t.Fatalf("clearing LSP highlights wiped search highlights: %+v", d.edit.TextBackgrounds)
	}

	// Switching sidebar to Explorer keeps search highlights active, and editing
	// the file live-updates highlight byte ranges without drift.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyE)
	tt.Frame()
	if len(d.edit.TextBackgrounds) != 3 {
		t.Fatalf("switching to Explorer lost search highlights: %+v", d.edit.TextBackgrounds)
	}
	d.edit.Buffer.Edit(editor.Edit{Start: 0, End: 0, Text: "PREFIX\n"})
	d.refreshBuffer()
	tt.Frame()
	bufText = d.edit.Buffer.String()
	if len(d.edit.TextBackgrounds) != 3 {
		t.Fatalf("expected 3 live-updated highlights after edit, got %+v", d.edit.TextBackgrounds)
	}
	for i, bg := range d.edit.TextBackgrounds {
		if got := bufText[bg.Start:bg.End]; got != "https://" {
			t.Fatalf("after edit, highlight %d drifted to %q", i, got)
		}
	}

	// Clearing search results clears all editor search highlights and scroll marks.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	click(t, tt, loc.SearchClear())
	tt.Frame()
	if len(d.edit.TextBackgrounds) != 0 || len(d.edit.ScrollMarks) != 0 {
		t.Fatalf("clearing search left stale highlights=%+v marks=%+v", d.edit.TextBackgrounds, d.edit.ScrollMarks)
	}

	if got := tt.Untracked(); len(got) != 0 {
		t.Fatalf("untracked signal reads: %v", got)
	}
	if got := tt.StaticEffects(); len(got) != 0 {
		t.Fatalf("static effects: %v", got)
	}
}
