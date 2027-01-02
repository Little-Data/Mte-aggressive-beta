package app

import (
	"math"
	"strconv"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Defaults and ranges of the Liquid Glass fine-tuning settings. Tint opacity
// is the light-theme pane alpha; dark themes add 0.06. Other pane surfaces
// keep fixed offsets from that base (see glassTintPair), so the defaults
// match the original hand-tuned glass alpha values.
const (
	glassTintDefaultPercent = 58
	glassTintMinPercent     = 20
	glassTintMaxPercent     = 90
	glassRadiusDefault      = 12
	glassRadiusMin          = 0
	glassRadiusMax          = 24
	glassGapDefault         = 4
	glassGapMin             = 0
	glassGapMax             = 16
	glassClarityDefaultPct  = 15
	glassClarityMinPct      = 0
	glassClarityMaxPct      = 100
)

// liquidGlassOn reports whether the workbench uses MyGo's Liquid Glass
// effect. It reads the setting reactively so elements bound to it follow
// changes made in Settings.
func (a *app) liquidGlassOn() bool {
	if a == nil || a.prefs == nil {
		return false
	}
	return a.prefs.get(liquidGlass, workspaceScope) == "true"
}

func (a *app) liquidGlassInt(key string, def, lo, hi int) int {
	if a == nil || a.prefs == nil {
		return def
	}
	n, err := strconv.Atoi(a.prefs.get(key, workspaceScope))
	if err != nil {
		return def
	}
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

func (a *app) glassTintPercent() float32 {
	return float32(a.liquidGlassInt(liquidGlassTint, glassTintDefaultPercent, glassTintMinPercent, glassTintMaxPercent))
}

func (a *app) glassRadiusValue() float32 {
	return float32(a.liquidGlassInt(liquidGlassRadius, glassRadiusDefault, glassRadiusMin, glassRadiusMax))
}

func (a *app) glassGapValue() float32 {
	return float32(a.liquidGlassInt(liquidGlassGap, glassGapDefault, glassGapMin, glassGapMax))
}

func (a *app) glassOverlayClarity() float32 {
	return float32(a.liquidGlassInt(liquidGlassOverlayClarity, glassClarityDefaultPct, glassClarityMinPct, glassClarityMaxPct)) / 100
}

func clampGlassAlpha(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 0.95 {
		return 0.95
	}
	return v
}

// glassTintPair returns the theme tint at an offset from the base tint
// opacity for light and dark themes.
func glassTintPair(l, d s.Color, basePercent, lightOffset, darkOffset float32) s.Color {
	base := basePercent / 100
	return pairTint(l, d, clampGlassAlpha(base+lightOffset), clampGlassAlpha(base+darkOffset))
}

// glassCanvasTint is the tint of the editor canvas and sticky headers:
// the base opacity in light themes and 0.06 more in dark themes.
func (a *app) glassCanvasTint(pal *themePalette) s.Color {
	if pal == nil || pal.light == nil || pal.dark == nil {
		return s.Transparent
	}
	return glassTintPair(pal.light.Background, pal.dark.Background, a.glassTintPercent(), 0, 0.06)
}

// overlayGlassMaterial gives floating panels (menus, dropdowns, Settings)
// their own frosted glass surface over the content behind them.
func (a *app) overlayGlassMaterial() ui.Material {
	if !a.liquidGlassOn() {
		return nil
	}
	return glass.Glass{Clarity: a.glassOverlayClarity()}
}

// menuGlassMaterial is installed on drawn menus through ui.SetMenuMaterial.
// It runs as a menu is built, outside a view's tracking, so read the
// settings untracked.
func (a *app) menuGlassMaterial() ui.Material {
	if !ui.Untrack(func() bool { return a.liquidGlassOn() }) {
		return nil
	}
	clarity := ui.Untrack(a.glassOverlayClarity)
	return glass.Glass{Clarity: clarity}
}

// stickyGlassMaterial fills pinned/sticky headers in place of their
// background. It blurs what is painted under the header within the
// window and fills the pane's translucent theme tint, so content scrolling
// beneath it does not read through without cutting a hole to the desktop
// or an outer glass panel's material.
type stickyGlassMaterial struct {
	a      *app
	canvas bool
}

func (m stickyGlassMaterial) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	pal := ui.Untrack(m.a.currentPalette)
	if pal == nil || pal.light == nil || pal.dark == nil {
		return
	}
	if ui.Untrack(m.a.liquidGlassOn) {
		glass.Blur{Radius: 10}.PaintMaterial(p, box, radii)
		tint := pal.panelBG
		if m.canvas {
			tint = m.a.glassCanvasTint(pal)
		}
		p.Fill(box, p.Theme().Resolve(tint), 0)
		return
	}
	bg := pairColor(pal.light.PanelBG, pal.dark.PanelBG)
	if m.canvas {
		bg = pairColor(pal.light.Background, pal.dark.Background)
	}
	p.Fill(box, p.Theme().Resolve(bg), 0)
}

// stickyGlassMaterialFunc returns the material for a sticky header over the
// editor canvas (canvas true) or a panel (canvas false), nil when Liquid
// Glass is off so the element's normal background paints.
func (a *app) stickyGlassMaterialFunc(canvas bool) func() ui.Material {
	return func() ui.Material {
		if !a.liquidGlassOn() {
			return nil
		}
		return stickyGlassMaterial{a: a, canvas: canvas}
	}
}

// glassThemePalette derives the palette used while Liquid Glass is on:
//   - the window backdrop becomes transparent so the window's real material
//     (OS vibrancy/desktop behind the window) shows through and changes with it;
//   - large panes get a translucent theme tint so they read as frosted glass
//     plates with the backdrop visible through them;
//   - text, icon, border and line-number colors get contrast-adjusted against
//     the tinted surface (editor code tokens stay untouched),
//
// so every theme remains legible over whatever is behind the window.
func glassThemePalette(p *themePalette, tintPercent float32) *themePalette {
	if p == nil {
		return nil
	}
	cp := *p
	l, d := p.light, p.dark
	if l == nil || d == nil {
		return &cp
	}
	cp.panelBG = glassTintPair(l.PanelBG, d.PanelBG, tintPercent, 0.04, 0.10)
	cp.activityBarBG = glassTintPair(l.ActivityBarBG, d.ActivityBarBG, tintPercent, -0.02, 0.04)
	cp.titleBarBG = glassTintPair(l.TitleBarBG, d.TitleBarBG, tintPercent, -0.02, 0.04)
	cp.statusBarBG = glassTintPair(l.StatusBarBG, d.StatusBarBG, tintPercent, -0.02, 0.04)
	cp.tabBarBG = glassTintPair(l.TabBarBG, d.TabBarBG, tintPercent, -0.06, 0.00)

	lBg, dBg := l.PanelBG, d.PanelBG
	cp.bright = contrastPair(l.ForegroundBright, d.ForegroundBright, lBg, dBg, 7)
	cp.disabled = contrastPair(l.ForegroundDisabled, d.ForegroundDisabled, lBg, dBg, 4)
	cp.link = contrastPair(l.Link, d.Link, lBg, dBg, 4.5)
	cp.warning = contrastPair(l.Warning, d.Warning, lBg, dBg, 4.5)
	cp.amber = contrastPair(l.WarningAmber, d.WarningAmber, lBg, dBg, 4.5)
	cp.info = contrastPair(l.Info, d.Info, lBg, dBg, 4.5)
	cp.purple = contrastPair(l.Purple, d.Purple, lBg, dBg, 4.5)
	cp.activityBarFG = contrastPair(l.ActivityBarFG, d.ActivityBarFG, l.ActivityBarBG, d.ActivityBarBG, 4.5)
	cp.activityBarInactiveFG = contrastPair(l.ActivityBarInactiveFG, d.ActivityBarInactiveFG, l.ActivityBarBG, d.ActivityBarBG, 4)
	cp.titleBarFG = contrastPair(l.TitleBarFG, d.TitleBarFG, l.TitleBarBG, d.TitleBarBG, 4.5)
	cp.statusBarFG = contrastPair(l.StatusBarFG, d.StatusBarFG, l.StatusBarBG, d.StatusBarBG, 4.5)
	cp.tabActiveFG = contrastPair(l.TabActiveFG, d.TabActiveFG, l.TabBarBG, d.TabBarBG, 4.5)
	cp.tabInactiveFG = contrastPair(l.TabInactiveFG, d.TabInactiveFG, l.TabBarBG, d.TabBarBG, 4)

	if p.lightUI != nil {
		cp.lightUI = contrastUITheme(p.lightUI, lBg)
	}
	if p.darkUI != nil {
		cp.darkUI = contrastUITheme(p.darkUI, dBg)
	}
	if p.codeTheme != nil {
		ct := *p.codeTheme
		// Transparent leaves the editor's own background unpainted so the
		// pane's glass tint shows through, while Background stays an opaque
		// fallback. StickyBackground is the pane's translucent tint: where
		// the window shows its system material the editor cuts the pinned
		// scope headers out of the frame and fills this tint, so the OS blur
		// shows through without the lines scrolled under them; without a
		// material it covers them with the opaque Background.
		ct.Transparent = true
		ct.StickyBackground = glassTintPair(l.Background, d.Background, tintPercent, 0, 0.06)
		// Current line highlight over the glass tint: the theme's default
		// 4.5% mix is nearly invisible on a translucent dark surface.
		ct.ActiveLine = s.LightDark(s.RGBA(0, 0, 0, 0.16), s.RGBA(255, 255, 255, 0.10))
		ct.ActiveLineGutter = ct.ActiveLine
		// Occurrence marks the other copies of the selected text; the
		// default neutral 7-10% alpha is easy to miss over the glass tint,
		// so tint those matches with the theme accent at a visible strength.
		ct.Occurrence = pairTint(l.Accent, d.Accent, 0.28, 0.32)
		lc, dc := l.EditorTheme(), d.EditorTheme()
		ct.LineNumber = contrastPair(lc.LineNumber, dc.LineNumber, lBg, dBg, 4.5)
		ct.ActiveLineNumber = contrastPair(lc.ActiveLineNumber, dc.ActiveLineNumber, lBg, dBg, 4.5)
		cp.codeTheme = &ct
	}
	return &cp
}

func contrastUITheme(t *ui.Theme, bg s.Color) *ui.Theme {
	cp := *t
	cp.Text = ensureContrast(t.Text, bg, 7)
	cp.TextMuted = ensureContrast(t.TextMuted, bg, 4.5)
	cp.Border = ensureContrast(t.Border, bg, 3)
	cp.BorderStrong = ensureContrast(t.BorderStrong, bg, 3.5)
	cp.Danger = ensureContrast(t.Danger, bg, 4.5)
	cp.Warning = ensureContrast(t.Warning, bg, 4.5)
	cp.Success = ensureContrast(t.Success, bg, 4.5)
	cp.AccentText = ensureContrast(t.AccentText, t.Accent, 4.5)
	return &cp
}

// glassRootStyle makes the window root transparent while Liquid Glass is on
// and the window actually shows its material (macOS, and Windows 11 22H2+
// through Vibrancy): the OS blurs the desktop and other windows behind the
// window there in real time. Elsewhere (Linux, older Windows) the root
// keeps the theme background as an opaque fallback, since the platform has
// no material to show and a transparent root would show through unblurred.
func (a *app) glassRootStyle(c *ui.Context) s.Attr {
	if c == nil {
		return s.Attr{}
	}
	vibrant := c.Vibrancy()
	return s.Dynamic(func() s.Attr {
		if a.liquidGlassOn() && vibrant.Get() {
			return s.Background(s.Transparent)
		}
		return s.Attr{}
	})
}

// stickyCanvasBG is the background of sticky headers over the editor
// canvas. Unlike canvasBG it is opaque while Liquid Glass is on, so lines
// scrolling under a pinned header do not show through it.
func (a *app) stickyCanvasBG() s.Attr {
	return s.Dynamic(func() s.Attr {
		if a != nil && a.liquidGlassOn() {
			if p := a.currentPalette(); p != nil && p.light != nil && p.dark != nil {
				return s.Background(pairColor(p.light.Background, p.dark.Background))
			}
		}
		return s.Background(canvas)
	})
}

// stickyPanelBG is the opaque background of sticky panel headers (like a
// multi-diff file header) while Liquid Glass is on.
func (a *app) stickyPanelBG() s.Attr {
	return s.Dynamic(func() s.Attr {
		p := a.currentPalette()
		if a.liquidGlassOn() && p != nil && p.light != nil && p.dark != nil {
			return s.Background(pairColor(p.light.PanelBG, p.dark.PanelBG))
		}
		if p != nil {
			return s.Background(p.panelBG)
		}
		return s.Background(s.Palette.Background)
	})
}

// canvasBG is the editor/surface background: a translucent theme tint over
// the window backdrop while Liquid Glass is on, the theme's canvas otherwise.
func (a *app) canvasBG() s.Attr {
	return s.Dynamic(func() s.Attr {
		if a != nil && a.liquidGlassOn() {
			p := a.currentPalette()
			if p != nil && p.light != nil && p.dark != nil {
				return s.Background(a.glassCanvasTint(p))
			}
			return s.Background(s.Transparent)
		}
		return s.Background(canvas)
	})
}

// workbenchBackground is the window backdrop: transparent while Liquid
// Glass is on so the OS material (blurred desktop/other windows behind this
// window) shows and follows what is behind it; the panel background otherwise.
func (a *app) workbenchBackground() s.Attr {
	return s.Dynamic(func() s.Attr {
		p := a.currentPalette()
		if p == nil {
			return s.Background(s.Palette.Background)
		}
		if a.liquidGlassOn() {
			return s.Background(s.Transparent)
		}
		return s.Background(p.panelBG)
	})
}

// splitBackground paints the split gap line normally, and stays transparent
// behind the pane glass when Liquid Glass is on.
func (a *app) splitBackground() s.Attr {
	return s.Dynamic(func() s.Attr {
		if a.liquidGlassOn() {
			return s.Background(s.Transparent)
		}
		return s.Background(tpLine(a.currentPalette()))
	})
}

// glassRadius rounds workbench panes while Liquid Glass is on, so their
// glass edges and the backdrop between them show; flat panes keep corners.
func (a *app) glassRadius() s.Attr {
	return s.Dynamic(func() s.Attr {
		if a.liquidGlassOn() {
			return s.Radius(a.glassRadiusValue())
		}
		return s.Attr{}
	})
}

// glassGapInset pads a transparent pane wrapper by the Liquid Glass gap on
// the edges marked in edges, so the glass pane inside keeps its gap without
// putting a margin on a Fill-sized element. A margin on a Fill-sized pane
// overflows its parent and clips the right edge, thinning the vertical
// scroll bars inside it.
func (a *app) glassGapInset(edges [4]float32) s.Attr {
	return s.Dynamic(func() s.Attr {
		if !a.liquidGlassOn() {
			return s.Padding(0)
		}
		gap := a.glassGapValue()
		p := [4]float32{}
		for i := range p {
			if edges[i] != 0 {
				p[i] = gap
			}
		}
		return s.Of(s.PaddingTop(p[0]), s.PaddingRight(p[1]), s.PaddingBottom(p[2]), s.PaddingLeft(p[3]))
	})
}

// glassBox shapes a workbench pane while Liquid Glass is on: margins in
// top, right, bottom, left order and corner radii in top-left, top-right,
// bottom-right, bottom-left order. Panes flush with the window edges keep
// zero margin and zero radii on those edges, so no backdrop wedge is cut
// out of the window's corners; panes inside the window keep the floating
// rounded glass plate look.
func (a *app) glassBox(margin, radii [4]float32) s.Attr {
	return s.Dynamic(func() s.Attr {
		if !a.liquidGlassOn() {
			return s.Attr{}
		}
		gap, radius := a.glassGapValue(), a.glassRadiusValue()
		// Copy the arrays: the captured margin and radii hold the shape's
		// nonzero edges and corners, which must stay nonzero so raising the
		// setting again after zero (or lowering it after raising) works.
		m, r := margin, radii
		for i := range m {
			if m[i] != 0 {
				m[i] = gap
			}
		}
		for i := range r {
			if r[i] != 0 {
				r[i] = radius
			}
		}
		return s.Of(
			s.MarginTop(m[0]), s.MarginRight(m[1]), s.MarginBottom(m[2]), s.MarginLeft(m[3]),
			s.Radius(r[0], r[1], r[2], r[3]),
		)
	})
}

// innerBG paints a section background normally and leaves it unpainted
// while Liquid Glass is on, so a section nested in a translucent pane shows
// its parent's tint and the window's system blur beneath instead of
// stacking another translucent tint over it (which hides the blur).
func (a *app) innerBG(fn func(*themePalette) s.Color) s.Attr {
	return s.Dynamic(func() s.Attr {
		if a != nil && a.liquidGlassOn() {
			return s.Attr{}
		}
		return s.Background(a.themeColor(fn))
	})
}

// innerCanvasBG is innerBG for the editor canvas surface.
func (a *app) innerCanvasBG() s.Attr {
	return s.Dynamic(func() s.Attr {
		if a != nil && a.liquidGlassOn() {
			return s.Attr{}
		}
		return s.Background(canvas)
	})
}

func blendColor(a, b s.Color, t float32) s.Color {
	mix := func(x, y uint8) uint8 {
		return uint8(float32(x)*(1-t) + float32(y)*t + 0.5)
	}
	return s.RGB(mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B))
}

func pairTint(l, d s.Color, la, da float32) s.Color {
	return s.LightDark(blendAlpha(l, la), blendAlpha(d, da))
}

func blendAlpha(c s.Color, a float32) s.Color {
	return s.RGBA(c.R, c.G, c.B, a)
}

func contrastPair(l, d, lBg, dBg s.Color, ratio float32) s.Color {
	return s.LightDark(ensureContrast(l, lBg, ratio), ensureContrast(d, dBg, ratio))
}

func linearChannel(v uint8) float32 {
	c := float32(v) / 255
	if c <= 0.04045 {
		return c / 12.92
	}
	return float32(math.Pow(float64((c+0.055)/1.055), 2.4))
}

func luminance(c s.Color) float32 {
	return 0.2126*linearChannel(c.R) + 0.7152*linearChannel(c.G) + 0.0722*linearChannel(c.B)
}

func contrastRatio(a, b s.Color) float32 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func ensureContrast(fg, bg s.Color, ratio float32) s.Color {
	if contrastRatio(fg, bg) >= ratio {
		return fg
	}
	target := s.RGB(0, 0, 0)
	if luminance(bg) < 0.45 {
		target = s.RGB(255, 255, 255)
	}
	for i := 1; i <= 24; i++ {
		c := blendColor(fg, target, float32(i)/24)
		if contrastRatio(c, bg) >= ratio {
			return c
		}
	}
	return target
}
