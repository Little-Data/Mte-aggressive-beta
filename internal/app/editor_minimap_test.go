package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mte/internal/settings"
)

func TestEditorScrollbarCaretVisibleWhenHoveringMinimap(t *testing.T) {
	a, tt, d := openStatusFile(t, "main.go", strings.Repeat("func example() {}\n", 500))
	if d.edit.KeepScrollbars {
		t.Fatal("expected text editor to hide scrollbars with the pointer away")
	}
	tt.SetPreferences(ui.Preferences{AlwaysShowScrollbars: false})
	tt.Resize(1050, 680)
	// Place the caret near the middle and scroll back to the top so the caret
	// scrollbar mark sits away from the scrollbar thumb.
	d.edit.GoTo(editor.Pos{Line: 250})
	d.edit.SetScrollY(0)
	tt.Frame()

	view := a.activeEditor().Bounds()
	minimapPt := ui.Point{X: view.X + view.W - 53, Y: view.Center().Y}
	if minimapPt.X <= view.X || minimapPt.X >= view.X+view.W {
		t.Fatalf("minimap should sit inside the editor's right edge: %v", view)
	}
	// Hover the editor first, then move pointer onto the minimap.
	tt.MoveTo(view.Center())
	tt.Frame()
	tt.MoveTo(minimapPt)
	tt.Frame()

	img := tt.Image()
	barX := int(view.X+view.W) - 5
	// The caret's mark stays while the bar hides its thumb with the
	// pointer away; over the minimap the editor still counts itself
	// hovered, as VS Code's thumb stays there too.
	foundMark := false
	awayY := int(view.Y) + 12
	for y := int(view.Y + view.H*0.35); y < int(view.Y+view.H*0.65); y++ {
		if img.RGBAAt(barX, y) != img.RGBAAt(barX, awayY) {
			foundMark = true
			break
		}
	}
	if !foundMark {
		t.Fatal("expected cursor position mark on editor scrollbar to remain visible while hovering minimap")
	}
	if img.RGBAAt(barX, awayY) == img.RGBAAt(barX-20, awayY) {
		t.Fatal("expected editor scrollbar thumb to remain visible while hovering the minimap")
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestMinimapSelectionHighlight(t *testing.T) {
	a, tt, d := openStatusFile(t, "main.go", strings.Repeat("func example(arg int) { return arg + 1 }\n", 200))
	tt.Resize(1050, 680)
	tt.SetDark(true)
	d.edit.SetScrollY(0)
	d.edit.Select(0, 0)
	tt.Frame()

	view := a.activeEditor().Bounds()
	minimapX := int(view.X+view.W) - 53
	if minimapX <= int(view.X) {
		t.Fatalf("no minimap area inside the right edge of %v", view)
	}
	before := tt.Image()

	// Select lines 20..40 and verify minimap rows in that band repaint with selection highlight.
	snap := d.buffer.Snapshot()
	d.edit.Select(snap.LineStart(20), snap.LineStart(40))
	tt.Frame()
	after := tt.Image()

	changed := 0
	for y := int(view.Y) + 60; y < int(view.Y)+130; y++ {
		if before.RGBAAt(minimapX, y) != after.RGBAAt(minimapX, y) {
			changed++
		}
	}
	if changed < 20 {
		t.Fatalf("expected minimap to highlight selected lines, only %d pixels changed", changed)
	}

	// Clearing the selection removes the minimap highlight.
	d.edit.Select(0, 0)
	tt.Frame()
	cleared := tt.Image()
	diffAfterClear := 0
	for y := int(view.Y) + 60; y < int(view.Y)+130; y++ {
		if before.RGBAAt(minimapX, y) != cleared.RGBAAt(minimapX, y) {
			diffAfterClear++
		}
	}
	if diffAfterClear != 0 {
		t.Fatalf("expected clearing selection to restore minimap pixels, %d differed", diffAfterClear)
	}
}

func TestEditorMinimap(t *testing.T) {
	a, tt, d := openStatusFile(t, "main.go", strings.Repeat("func example() {}\n", 500))
	for _, size := range []ui.Size{{Width: 1050, Height: 680}, {Width: 740, Height: 430}} {
		tt.Resize(size.Width, size.Height)
		d.edit.SetScrollY(0)
		tt.Frame()
		view := a.activeEditor().Bounds()
		p := ui.Point{X: view.X + view.W - 53, Y: view.Center().Y}
		if p.X <= view.X || p.X >= view.X+view.W {
			t.Fatalf("minimap not inside the editor %v at %v", view, size)
		}
		tt.ClickAt(p)
		if d.edit.ScrollY() <= 0 || !d.edit.Focused() {
			t.Fatal("clicking the minimap should scroll the editor and keep focus")
		}
		before := d.edit.ScrollY()
		tt.Scroll(p, 0, 36)
		if d.edit.ScrollY() <= before {
			t.Fatal("scrolling over the minimap did not scroll the editor")
		}
	}
}

func TestMinimapSettings(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "main.go", strings.Repeat("func example() {}\n", 500))
	a, tt, _ := preferenceApp(t, root, store)
	d := openPreferenceFile(t, a, tt, "main.go")
	d.edit.Select(5, 12)
	tt.Frame()
	right := a.activeEditor().Bounds()
	rightInset := d.edit.MinimapInset
	click(t, tt, "管理")
	click(t, tt, "设置")
	click(t, tt, "文本编辑器")
	click(t, tt, "代码缩略图")
	if box, ok := tt.AccessByRole(ui.RoleCheckBox, "已启用"); !ok || !box.Checked || !tt.HasExactText("右侧") {
		t.Fatal("expected a visible minimap on the right", tt.Texts())
	}
	click(t, tt, "位置")
	click(t, tt, "左侧")
	left := a.activeEditor().Bounds()
	// The right-side minimap overlays without changing the editor's box;
	// the left one takes its own column as before, shifting the editor
	// right and narrowing it. The inset follows the side either way.
	if left.X <= right.X || left.W >= right.W {
		t.Fatalf("editor bounds before and after moving the minimap: %v, %v", right, left)
	}
	wantInset := editorMinimapWidth + a.editorScrollbarWidth(d)
	if rightInset != wantInset || d.edit.MinimapInset != 0 {
		t.Fatalf("minimap inset by side: right %v, want %v; left %v", rightInset, wantInset, d.edit.MinimapInset)
	}
	click(t, tt, "工作区")
	click(t, tt, "已启用")
	if full := a.activeEditor().Bounds(); full.X != right.X || full.W != right.W {
		t.Fatalf("hiding the minimap must not change the editor bounds: %v", full)
	}
	if d.edit.MinimapInset != 0 {
		t.Fatalf("hidden minimap leaves an inset of %v", d.edit.MinimapInset)
	}
	a.prefs.wait()
	restarted := newConfiguredApp(root, store)
	if restarted.pref(minimapEnabled) != "false" || restarted.pref(minimapSide) != "left" {
		t.Fatal("minimap preferences did not survive restart")
	}
	click(t, tt, "重置已启用")
	click(t, tt, "关闭设置")
	if a.activeEditor().Bounds() != left || d.edit.SelectedText() != "example" {
		t.Fatal("reset did not restore the user's minimap or lost the selection")
	}
	tt.ClickAt(ui.Point{X: left.X - 43, Y: left.Center().Y})
	if d.edit.ScrollY() <= 0 || !d.edit.Focused() {
		t.Fatal("left minimap did not navigate the editor")
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestEditorBarsShowEnteringScrollbar(t *testing.T) {
	a, tt, d := openStatusFile(t, "main.go", strings.Repeat("func example() {}\n", 500))
	tt.SetPreferences(ui.Preferences{AlwaysShowScrollbars: false})
	tt.Resize(1050, 680)
	tt.Frame()
	view := a.activeEditor().Bounds()
	barX := view.X + view.W - 5
	thumbTopY := view.Y + 8
	thumbAt := func() bool {
		img := tt.Image()
		s := img.Bounds().Dx() / 1050
		xi, yi := int(barX)*s, int(thumbTopY)*s
		return img.RGBAAt(xi, yi) != img.RGBAAt(xi-10*s, yi)
	}
	// Leave the editor with the pointer last over its vertical bar, so the
	// region stays the scroll bar, then come back into the bar away from
	// the thumb: the bar must repaint its thumb on entry.
	tt.MoveTo(ui.Point{X: view.X + view.W - 150, Y: view.Center().Y})
	tt.Frame()
	tt.MoveTo(ui.Point{X: barX, Y: view.Center().Y})
	tt.Frame()
	if !thumbAt() {
		t.Fatal("thumb did not show over the bar")
	}
	tt.MoveTo(ui.Point{X: view.Center().X, Y: 20})
	tt.Frame()
	if thumbAt() {
		t.Fatal("thumb stayed with the pointer away")
	}
	tt.MoveTo(ui.Point{X: barX, Y: view.Center().Y})
	tt.Frame()
	if !thumbAt() {
		t.Fatal("thumb did not show when re-entering the bar")
	}
	_ = d
}

// The scroll bars stay shown while the pointer is over the minimap
// drawn over the editor, which takes the hover from it, and presses
// left of the minimap (where the bars used to be) do not drag them.
func TestEditorBarsShownOverMinimap(t *testing.T) {
	a, tt, d := openStatusFile(t, "main.go", strings.Repeat("func example() {}\n", 500))
	tt.SetPreferences(ui.Preferences{AlwaysShowScrollbars: false})
	tt.Resize(1050, 680)
	tt.Frame()
	view := a.activeEditor().Bounds()
	thumbAt := func(x, y float32) bool {
		img := tt.Image()
		s := img.Bounds().Dx() / 1050
		xi, yi := int(x)*s, int(y)*s
		return img.RGBAAt(xi, yi) != img.RGBAAt(xi-10*s, yi)
	}
	barX := view.X + view.W - 5
	topY := view.Y + 8

	tt.MoveTo(ui.Point{X: 10, Y: 10})
	tt.Frame()
	if thumbAt(barX, topY) {
		t.Fatal("the thumb shows with the pointer away")
	}
	tt.MoveTo(ui.Point{X: barX, Y: view.Y + 100})
	tt.Frame()
	if !thumbAt(barX, topY) {
		t.Fatal("the thumb hides over the bar itself")
	}
	tt.MoveTo(ui.Point{X: view.X + view.W - 53, Y: view.Y + 100})
	tt.Frame()
	if !thumbAt(barX, topY) {
		t.Fatal("the thumb hides over the minimap drawn on the editor")
	}

	// A press left of the minimap, where the bars used to sit, scrolls
	// nothing: it is text, not a bar.
	left := ui.Point{X: view.X + view.W - 150, Y: view.Y + 100}
	tt.MoveTo(left)
	tt.Frame()
	before := d.edit.ScrollY()
	tt.Press(left, 0)
	tt.Frame()
	tt.MoveTo(ui.Point{X: left.X, Y: left.Y + 200})
	tt.Frame()
	after := d.edit.ScrollY()
	tt.Release(ui.Point{X: left.X, Y: left.Y + 200})
	tt.Frame()
	if after != before {
		t.Fatalf("a press left of the minimap dragged the bars: scrollY %v -> %v", before, after)
	}
}
