package app

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mte/internal/gitview"
	"mte/internal/loc"
	"mte/internal/settings"
)

func TestLiquidGlassVibrancyRootTransparency(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	a, tt, c := preferenceApp(t, root, store)
	tt.Frame()
	// Sample the 4 DIP gap between the title bar and the panes below it,
	// where the bare root (and so the window material) shows.
	gapAlpha := func() uint8 {
		tt.Frame()
		img := tt.Image()
		return img.RGBAAt(100, 40).A
	}
	// Without Liquid Glass the root paints the opaque theme background.
	if got := gapAlpha(); got != 255 {
		t.Fatalf("gap alpha without glass = %d, want 255", got)
	}
	// With Liquid Glass on but no platform material (Linux, older Windows),
	// the root keeps an opaque fallback background.
	c.Post(func() { a.changePreference(userScope, liquidGlass, "true") })
	tt.Frame()
	if got := gapAlpha(); got != 255 {
		t.Fatalf("gap alpha without platform material = %d, want 255", got)
	}
	// With a platform material the root goes transparent so the OS backdrop
	// (blurred desktop/other windows) shows through. The window's outer
	// corners stay covered by the flush, square shell panes.
	tt.SetVibrancy(true)
	if got := gapAlpha(); got != 0 {
		t.Fatalf("gap alpha with material = %d, want 0", got)
	}
	tt.Frame()
	if got := tt.Image().RGBAAt(1, 1).A; got == 0 {
		t.Fatal("window corner is transparent; want the flush shell pane to cover it")
	}
	// Turning Liquid Glass off paints the opaque theme background again.
	c.Post(func() { a.changePreference(userScope, liquidGlass, "false") })
	if got := gapAlpha(); got != 255 {
		t.Fatalf("gap alpha after turning glass off = %d, want 255", got)
	}
}

func TestLiquidGlassPaletteStickyFallback(t *testing.T) {
	p := defaultPaletteFor(mygo.ThemeDark)
	glass := glassThemePalette(p, glassTintDefaultPercent)
	if glass.codeTheme == nil {
		t.Fatal("glass palette has no code theme")
	}
	if !glass.codeTheme.Transparent {
		t.Fatal("glass editor theme should leave its background unpainted")
	}
	if glass.codeTheme.Background.A != 255 {
		t.Fatalf("glass editor theme background alpha = %d, want 255 as the no-material fallback", glass.codeTheme.Background.A)
	}
	if glass.codeTheme.StickyBackground == p.codeTheme.StickyBackground {
		t.Fatal("glass editor theme should give sticky headers the pane's translucent tint")
	}
	if glass.codeTheme.Occurrence == p.codeTheme.Occurrence {
		t.Fatal("glass editor theme should make same-word occurrence highlights visible")
	}
	if glass.panelBG == p.panelBG {
		t.Fatal("glass palette should tint panel backgrounds")
	}
}

func TestLiquidGlassPaneGapDoesNotClipScrollbars(t *testing.T) {
	root := t.TempDir()
	for i := range 80 {
		write(t, root, "file"+string(rune('a'+i/26))+string(rune('a'+i%26))+".txt", "x\n")
	}
	a, tt, c := preferenceApp(t, root, settings.Store{Dir: t.TempDir()})
	tt.Resize(1400, 900)
	tt.Frame()
	until(t, tt, func() bool { return a.root.Peek() == root })
	findTree := func() (ui.AccessInfo, bool) {
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleTree {
				return n, true
			}
		}
		return ui.AccessInfo{}, false
	}
	for _, gap := range []string{strconv.Itoa(glassGapDefault), "16"} {
		c.Post(func() { a.changePreference(userScope, liquidGlassGap, gap) })
		tt.Frame()
		tt.Frame()
		tree, ok := findTree()
		if !ok {
			t.Fatal("explorer tree not found")
		}
		if tree.Bounds.W != tree.UnclippedBounds.W || tree.Bounds.H != tree.UnclippedBounds.H {
			t.Fatalf("gap %s clips the explorer pane: bounds=%+v unclipped=%+v", gap, tree.Bounds, tree.UnclippedBounds)
		}
	}
	c.Post(func() {
		a.changePreference(userScope, liquidGlassGap, strconv.Itoa(glassGapDefault))
		a.dock.rightVisible.Set(true)
		a.terminals.visible.Set(true)
	})
	tt.Frame()
	tt.Frame()
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleRegion && (n.Bounds.W != n.UnclippedBounds.W || n.Bounds.H != n.UnclippedBounds.H) {
			t.Fatalf("gap clips region %q: bounds=%+v unclipped=%+v", n.Name, n.Bounds, n.UnclippedBounds)
		}
	}
}

func TestLiquidGlassRadiusAndGapRecover(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "hello\n")
	a, tt, c := preferenceApp(t, root, settings.Store{Dir: t.TempDir()})
	tt.SetVibrancy(true)
	tt.Frame()
	openPreferenceFile(t, a, tt, "a.txt")
	tt.Frame()
	baseline := append([]byte(nil), tt.Image().Pix...)
	sameAsBaseline := func() bool {
		tt.Frame()
		return bytes.Equal(tt.Image().Pix, baseline)
	}
	c.Post(func() { a.changePreference(userScope, liquidGlassRadius, "0") })
	tt.Frame()
	if sameAsBaseline() {
		t.Fatal("setting corner radius to 0 did not change the glass panes")
	}
	c.Post(func() { a.changePreference(userScope, liquidGlassRadius, strconv.Itoa(glassRadiusDefault)) })
	if !sameAsBaseline() {
		t.Fatal("corner radius did not recover after raising it from 0")
	}
	c.Post(func() { a.changePreference(userScope, liquidGlassGap, "0") })
	tt.Frame()
	if sameAsBaseline() {
		t.Fatal("setting pane gap to 0 did not change the glass panes")
	}
	c.Post(func() { a.changePreference(userScope, liquidGlassGap, strconv.Itoa(glassGapDefault)) })
	if !sameAsBaseline() {
		t.Fatal("pane gap did not recover after raising it from 0")
	}
}

func TestLiquidGlassSourceControlKeepsBottomGap(t *testing.T) {
	root := t.TempDir()
	a, tt, c := preferenceApp(t, root, settings.Store{Dir: t.TempDir()})
	tt.SetVibrancy(true)
	changes := make([]gitview.Change, 80)
	for i := range changes {
		changes[i] = gitview.Change{Path: "dir/sub/file" + strings.Repeat("x", i%5) + ".go", Status: "M"}
	}
	c.Post(func() {
		a.changePreference(userScope, liquidGlass, "true")
		a.panel.Set(source)
		a.git.Set(&gitview.Status{Branch: "main", Changes: changes})
		a.scm.hideTimeline.Set(true)
	})
	tt.Frame()
	rect, ok := tt.Find(loc.GitTimeline())
	if !ok {
		t.Fatal("timeline section header not found")
	}
	gapY := int(rect.Y + rect.H + 2)
	if gapY >= int(tt.Image().Bounds().Dy())-25 {
		t.Fatalf("timeline header bottom %v leaves no room for the status bar gap", rect)
	}
	if alpha := tt.Image().RGBAAt(int(rect.X+10), gapY).A; alpha != 0 {
		t.Fatalf("gap below source control sidebar has alpha %d, want 0 (window material visible)", alpha)
	}
}

func TestLiquidGlassStickyHeaderUsesWindowMaterial(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	b.WriteString("## Section\n### Sub\n")
	for range 60 {
		b.WriteString("body line content\n")
	}
	write(t, root, "index.md", b.String())
	a, tt, c := preferenceApp(t, root, settings.Store{Dir: t.TempDir()})
	tt.SetVibrancy(true)
	c.Post(func() { a.changePreference(userScope, liquidGlass, "true") })
	tt.Frame()
	d := openPreferenceFile(t, a, tt, "index.md")
	d.preview.Set(false)
	tt.Frame()
	line2Top := d.edit.LineTop(2)
	lh := line2Top - d.edit.LineTop(1)
	d.edit.SetScrollY(line2Top - lh*0.5)
	tt.Frame()
	edBox := a.activeEditor().Bounds()
	x, y := int(edBox.X+edBox.W*0.7), int(edBox.Y+float32(lh)*0.5)
	px := tt.Image().RGBAAt(x, y)
	if px.A == 255 {
		t.Fatal("sticky header band is opaque; want the translucent tint over the window material")
	}
	if px.A == 0 {
		t.Fatal("sticky header band is fully transparent; want a tinted surface")
	}
	// Where the platform shows no material, the band stays opaque so scrolled
	// lines never show through.
	tt.SetVibrancy(false)
	tt.Frame()
	if px := tt.Image().RGBAAt(x, y); px.A != 255 {
		t.Fatalf("sticky header fallback alpha = %d, want 255", px.A)
	}
}
