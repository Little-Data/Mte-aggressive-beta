package app

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestEditorDropAt(t *testing.T) {
	body := ui.Rect{X: 220, Y: 60, W: 600, H: 400}
	docs := []*document{{}, {}}
	other := &document{}
	for _, tc := range []struct {
		x, y float32 // Relative to the target group.
		want editorDrop
	}{
		{-1, 200, dropNone},
		{60, 200, dropLeft},
		{540, 200, dropRight},
		{300, 40, dropTop},
		{300, 360, dropBottom},
		{199, 10, dropLeft},
		{401, 390, dropRight},
		{200, 10, dropTop},
		{400, 390, dropBottom},
		{61, 41, dropCenter},
		{539, 359, dropCenter},
	} {
		at := ui.Point{X: body.X + tc.x, Y: body.Y + tc.y}
		if got := editorDropAt(body, at, docs, other, false); got != tc.want {
			t.Errorf("drop at %v: got %v, want %v", at, got, tc.want)
		}
		if got := editorDropAt(body, at, docs[:1], docs[0], false); got != dropNone {
			t.Errorf("only tab at %v: got %v", at, got)
		}
		want := tc.want
		if want == dropCenter {
			want = dropNone
		}
		if got := editorDropAt(body, at, docs[:1], docs[0], true); got != want {
			t.Errorf("copy only tab at %v: got %v, want %v", at, got, want)
		}
	}
	if editorDropAt(body, body.Center(), docs, docs[0], false) != dropNone ||
		editorDropAt(body, ui.Point{X: body.X + 1, Y: body.Center().Y}, docs, docs[0], false) != dropLeft {
		t.Fatal("a tab can split its own group but cannot merge into itself")
	}
}

func TestTabDropAt(t *testing.T) {
	docs := []*document{{}, {}, {}}
	tabs := make(map[*document]ui.Element)
	tt := ui.NewTester(func() {
		ui.Row().Style(s.PaddingLeft(20)).Children(func() {
			for i, width := range []int{100, 60, 80} {
				tabs[docs[i]] = ui.Box().Style(s.Width(width), s.Height(36))
			}
		})
	}, 320, 100)
	defer tt.Close()
	other := &document{}
	for _, tc := range []struct {
		x      float32
		d      *document
		before int
		edge   float32
	}{
		{69, docs[1], 0, 20},
		{70, other, 1, 120},
		{150, other, 2, 180},
		{300, docs[1], 3, 260},
		{130, docs[1], -1, 0},
		{170, docs[1], -1, 0},
	} {
		before, edge := tabDropAt(tc.x, docs, tabs, tc.d)
		if before != tc.before || edge != tc.edge {
			t.Errorf("x=%v: slot %d at %v, want %d at %v", tc.x, before, edge, tc.before, tc.edge)
		}
	}
}

func TestTabDropIndicatorAt(t *testing.T) {
	docs := []*document{{}, {}, {}}
	tabs := make(map[*document]ui.Element)
	tt := ui.NewTester(func() {
		ui.Row().Style(s.PaddingLeft(20)).Children(func() {
			for i, width := range []int{100, 60, 80} {
				tabs[docs[i]] = ui.Box().Style(s.Width(width), s.Height(36))
			}
		})
	}, 320, 100)
	defer tt.Close()
	other := &document{}
	// Tabs span [20,120], [120,180], [180,260].
	for _, tc := range []struct {
		name string
		x    float32
		docs []*document
		d    *document
		edge float32
		ok   bool
	}{
		{"over self hides indicator", 60, docs, docs[0], 0, false},
		{"over adjacent tab left half shows boundary", 130, docs, docs[0], 120, true},
		{"over adjacent tab right half shows next boundary", 160, docs, docs[0], 180, true},
		{"past last tab shows trailing boundary", 300, docs, docs[0], 260, true},
		{"dragging middle tab over left tab right half shows boundary", 90, docs, docs[1], 120, true},
		{"dragging middle tab over self hides indicator", 150, docs, docs[1], 0, false},
		{"single tab strip hides indicator for self", 200, docs[:1], docs[0], 0, false},
		{"external tab over single tab strip shows indicator", 50, docs[:1], other, 20, true},
	} {
		edge, ok := tabDropIndicatorAt(tc.x, tc.docs, tabs, tc.d)
		if ok != tc.ok || edge != tc.edge {
			t.Errorf("%s (x=%v): got (%v, %v), want (%v, %v)", tc.name, tc.x, edge, ok, tc.edge, tc.ok)
		}
	}
}

func TestTabDropTargetFeedback(t *testing.T) {
	a := new(app)
	d0, d1, d2 := &document{}, &document{}, &document{}
	g := newEditorGroup([]*document{d0, d1, d2})
	tabs := make(map[*document]ui.Element)
	tt := ui.NewTester(func() {
		list := ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Background(canvas))
		a.tabDropTarget(list, g, tabs)
		list.Children(func() {
			for _, d := range []*document{d0, d1, d2} {
				el := ui.Box().Style(s.Width(100), s.Height(36)).Drag(d)
				tabs[d] = el
			}
		})
	}, 400, 60)
	defer tt.Close()

	// Tab boundaries are at x=100, x=200, x=300; full height y=[0,36).
	baseTop100 := tt.Image().RGBAAt(100, 1)
	baseBot100 := tt.Image().RGBAAt(100, 34)
	baseTop200 := tt.Image().RGBAAt(200, 1)
	baseTop300 := tt.Image().RGBAAt(300, 1)

	// Drag d0 onto d1's left half -> full-height indicator at x=100.
	tt.PressButton(ui.Point{X: 50, Y: 18}, 0, 1)
	tt.MoveTo(ui.Point{X: 120, Y: 18})
	img := tt.Image()
	if img.RGBAAt(100, 1) == baseTop100 || img.RGBAAt(100, 34) == baseBot100 {
		t.Fatal("expected full-height tab insertion indicator at boundary x=100 when hovering adjacent tab left half")
	}

	// Move onto d1's right half -> indicator moves to x=200.
	tt.MoveTo(ui.Point{X: 175, Y: 18})
	img = tt.Image()
	if img.RGBAAt(200, 1) == baseTop200 {
		t.Fatal("expected tab insertion indicator at x=200")
	}
	if img.RGBAAt(100, 1) != baseTop100 {
		t.Fatal("stale indicator remained at x=100")
	}

	// Move into blank space after d2 -> indicator moves to x=300.
	tt.MoveTo(ui.Point{X: 350, Y: 18})
	img = tt.Image()
	if img.RGBAAt(300, 1) == baseTop300 {
		t.Fatal("expected tab insertion indicator at trailing edge x=300")
	}

	// Cancel drag -> indicator disappears.
	tt.Key(0, ui.KeyEscape)
	img = tt.Image()
	if img.RGBAAt(300, 1) != baseTop300 || img.RGBAAt(200, 1) != baseTop200 || img.RGBAAt(100, 1) != baseTop100 {
		t.Fatal("tab insertion indicator did not clear after canceling drag")
	}
}

func TestEditorDropFeedback(t *testing.T) {
	a := new(app)
	d := &document{}
	g := newEditorGroup([]*document{{}})
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(canvas)).Children(func() {
			ui.Box().Style(s.Width(60), s.Height(30)).Drag(d)
			body := ui.Box().Style(fill)
			a.editorDropTarget(body, g)
		})
	}, 400, 230)
	defer tt.Close()
	plain := tt.Image().RGBAAt(100, 180)
	check := func(left, right bool) {
		t.Helper()
		img := tt.Image()
		if (img.RGBAAt(100, 180) != plain) != left || (img.RGBAAt(300, 180) != plain) != right {
			t.Fatalf("unexpected drop feedback, want left=%t right=%t", left, right)
		}
	}
	tt.PressButton(ui.Point{X: 30, Y: 15}, 0, 1)
	tt.MoveTo(ui.Point{X: 390, Y: 130})
	check(false, true)
	tt.MoveTo(ui.Point{X: 200, Y: 130})
	check(true, true)
	tt.Key(0, ui.KeyEscape)
	check(false, false)

	// A single tab can split its group only as a copy. The feedback must
	// follow the modifier even if the pointer never moves again.
	g.tabs.Set([]*document{d})
	tt.PressButton(ui.Point{X: 30, Y: 15}, 0, 1)
	tt.MoveTo(ui.Point{X: 390, Y: 130})
	check(false, false)
	tt.HoldModifiers(testCopyModifier())
	check(false, true)
	img := tt.Image()
	if img.RGBAAt(300, 130) == img.RGBAAt(304, 134) {
		t.Fatal("missing copy indicator")
	}
	tt.HoldModifiers(0)
	check(false, false)
	tt.Key(0, ui.KeyEscape)
}
