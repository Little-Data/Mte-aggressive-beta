package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
)

func TestImageZoomMathAndSVGFallback(t *testing.T) {
	// Fit scale scales large images down and caps small images at 100%.
	if got := formatImageZoom(imageFitScale(ui.Size{Width: 2788, Height: 2306}, ui.Size{Width: 1000, Height: 830})); got != "34%" {
		t.Fatalf("fit scale for 2788x2306 in 1000x830 = %q, want 34%%", got)
	}
	if got := imageFitScale(ui.Size{Width: 100, Height: 50}, ui.Size{Width: 800, Height: 600}); got != 1 {
		t.Fatalf("small image fit scale = %v, want 1", got)
	}
	if got := nextImageZoomIn(0.34); got != 0.50 {
		t.Fatalf("nextImageZoomIn(0.34) = %v, want 0.50", got)
	}
	if got := nextImageZoomOut(1.0); got != 0.75 {
		t.Fatalf("nextImageZoomOut(1.0) = %v, want 0.75", got)
	}
	if got := clampImageZoom(0.01); got != minImageZoom {
		t.Fatalf("clampImageZoom(0.01) = %v, want %v", got, minImageZoom)
	}
	if got := clampImageZoom(50); got != maxImageZoom {
		t.Fatalf("clampImageZoom(50) = %v, want %v", got, maxImageZoom)
	}

	svg, err := ui.ParseSVG([]byte(`<svg width="500" height="500"><rect width="500" height="500" fill="red"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	var cache svgRasterCache
	if src := cache.sourceFor(svg, 500, 500, 2); src != svg {
		t.Fatal("expected vector SVG below 4096px cap")
	}
	fallback := cache.sourceFor(svg, 5000, 5000, 2)
	bm, ok := fallback.(*ui.Bitmap)
	if !ok || bm == nil {
		t.Fatalf("expected raster fallback bitmap above 4096px cap, got %T", fallback)
	}
	if again := cache.sourceFor(svg, 5000, 5000, 2); again != fallback {
		t.Fatal("expected cached fallback bitmap to be reused")
	}
}

func TestImagePreviewStatusBarAndZoomPicker(t *testing.T) {
	root := t.TempDir()
	write(t, root, "large.png", previewPNG(t, 2000, 1000))
	a, tt := testApp(t, root)
	tt.Resize(1050, 600)
	d := openPreferenceFile(t, a, tt, "large.png")
	tt.Frame()

	z := d.ensureImageZoom()
	fitBefore := z.peekEffectiveScale(d.peekImageNaturalSize())
	fitLabelBefore := formatImageZoom(fitBefore)
	if fitBefore >= 0.9 || !tt.HasExactText(fitLabelBefore) {
		t.Fatalf("expected fitted zoom < 90%% in status bar, scale=%v texts=%q", fitBefore, tt.Texts())
	}

	// Resizing the window updates the fit percentage in the status bar automatically.
	tt.Resize(1400, 800)
	tt.Frame()
	fitAfter := z.peekEffectiveScale(d.peekImageNaturalSize())
	fitLabelAfter := formatImageZoom(fitAfter)
	if fitAfter <= fitBefore || !tt.HasExactText(fitLabelAfter) {
		t.Fatalf("expected larger fit scale after resize: before=%v after=%v texts=%q", fitBefore, fitAfter, tt.Texts())
	}

	// Clicking the status bar zoom percentage opens the zoom level picker.
	click(t, tt, fitLabelAfter)
	for _, want := range []string{"1000%", "500%", "200%", "100%", "50%", "20%", loc.ImageZoomWholeImage(), loc.ImageZoomCurrent()} {
		if !tt.HasExactText(want) {
			t.Fatalf("missing zoom picker item %q in %q", want, tt.Texts())
		}
	}

	// Selecting 200% zooms the image to 4000x2000 and updates the status bar.
	click(t, tt, "200%")
	tt.Frame()
	if !tt.HasExactText("200%") || z.mode.Peek().fit {
		t.Fatalf("expected 200%% zoom after picking: mode=%+v texts=%q", z.mode.Peek(), tt.Texts())
	}
	vpBounds := z.el.Bounds()
	maxX := ui.Untrack(func() float32 { return z.scroll.MaxX() })
	maxY := ui.Untrack(func() float32 { return z.scroll.MaxY() })
	wantContentW := float32(4000) + 2*imagePreviewPadding
	wantContentH := float32(2000) + 2*imagePreviewPadding
	if math.Abs(float64(vpBounds.W+maxX-wantContentW)) > 2 || math.Abs(float64(vpBounds.H+maxY-wantContentH)) > 2 {
		t.Fatalf("expected scrollable content %vx%v at 200%%, got %vx%v (vp=%+v max=%v,%v)",
			wantContentW, wantContentH, vpBounds.W+maxX, vpBounds.H+maxY, vpBounds, maxX, maxY)
	}
	// The viewport center should still show the red image pixel.
	center := vpBounds.Center()
	frame := tt.Image()
	if pixel := frame.RGBAAt(int(center.X), int(center.Y)); pixel.R < 250 || pixel.G > 10 || pixel.B > 10 {
		t.Fatalf("expected red image at viewport center when zoomed to 200%%, got %v", pixel)
	}

	// Picking 50% scales down to 1000x500.
	click(t, tt, "200%")
	tt.Type("50%")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !tt.HasExactText("50%") {
		t.Fatalf("expected 50%% after filtering picker: %q", tt.Texts())
	}
	pic, ok := tt.AccessByRole(ui.RoleImage, "large.png")
	if !ok || math.Abs(float64(pic.Bounds.W-1000)) > 2 || math.Abs(float64(pic.Bounds.H-500)) > 2 {
		t.Fatalf("expected 1000x500 image bounds at 50%%, got ok=%v bounds=%+v", ok, pic.Bounds)
	}

	// Picking "整张图片" resets to fit mode and restores the fitted percentage.
	click(t, tt, "50%")
	click(t, tt, loc.ImageZoomWholeImage())
	tt.Frame()
	if !z.mode.Peek().fit || !tt.HasExactText(fitLabelAfter) {
		t.Fatalf("expected fit mode %q after choosing whole image, mode=%+v texts=%q", fitLabelAfter, z.mode.Peek(), tt.Texts())
	}
	pos := peekScrollPos(z.scroll)
	if pos.X != 0 || pos.Y != 0 {
		t.Fatalf("expected scroll reset to (0,0) in fit mode, got %+v", pos)
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestImagePreviewZoomInteractions(t *testing.T) {
	root := t.TempDir()
	write(t, root, "photo.png", previewPNG(t, 1200, 800))
	write(t, root, "notes.txt", "hello")
	a, tt := testApp(t, root)
	tt.Resize(1050, 620)
	d := openPreferenceFile(t, a, tt, "photo.png")
	tt.Frame()

	z := d.ensureImageZoom()
	vpCenter := z.el.Bounds().Center()

	// Keyboard zoom in / zoom out / reset when image preview is focused.
	initial := z.peekEffectiveScale(d.peekImageNaturalSize())
	tt.Key(ui.Cmd, ui.KeyEqual)
	tt.Frame()
	afterIn := z.peekEffectiveScale(d.peekImageNaturalSize())
	if z.mode.Peek().fit || afterIn <= initial {
		t.Fatalf("Cmd+= should zoom in: initial=%v after=%v", initial, afterIn)
	}
	tt.Key(ui.Cmd, ui.KeyMinus)
	tt.Frame()
	afterOut := z.peekEffectiveScale(d.peekImageNaturalSize())
	if afterOut >= afterIn {
		t.Fatalf("Cmd+- should zoom out: before=%v after=%v", afterIn, afterOut)
	}
	tt.Key(ui.Cmd, ui.Key0)
	tt.Frame()
	if !z.mode.Peek().fit {
		t.Fatal("Cmd+0 should reset to fit mode")
	}

	// Cmd+wheel zooms in and out around the pointer.
	tt.Wheel(vpCenter, 0, -40, false, ui.Cmd)
	tt.Frame()
	afterWheelIn := z.peekEffectiveScale(d.peekImageNaturalSize())
	if afterWheelIn <= initial {
		t.Fatalf("Cmd+wheel up should zoom in: initial=%v after=%v", initial, afterWheelIn)
	}
	tt.Wheel(vpCenter, 0, 40, false, ui.Cmd)
	tt.Frame()
	if afterWheelOut := z.peekEffectiveScale(d.peekImageNaturalSize()); afterWheelOut >= afterWheelIn {
		t.Fatalf("Cmd+wheel down should zoom out: before=%v after=%v", afterWheelIn, afterWheelOut)
	}

	// Trackpad pinch zooms smoothly.
	beforePinch := z.peekEffectiveScale(d.peekImageNaturalSize())
	tt.Pinch(vpCenter, 2.0)
	tt.Frame()
	if afterPinch := z.peekEffectiveScale(d.peekImageNaturalSize()); math.Abs(float64(afterPinch-beforePinch*2)) > 0.02 {
		t.Fatalf("pinch 2x: before=%v after=%v", beforePinch, afterPinch)
	}

	// Zoom to 200% and drag-to-pan changes the scroll offset.
	click(t, tt, loc.ImageZoomSelect())
	click(t, tt, "200%")
	tt.Frame()
	beforeDrag := peekScrollPos(z.scroll)
	tt.Drag(vpCenter, ui.Point{X: vpCenter.X - 80, Y: vpCenter.Y - 60})
	tt.Frame()
	afterDrag := peekScrollPos(z.scroll)
	if afterDrag.X <= beforeDrag.X+20 || afterDrag.Y <= beforeDrag.Y+20 {
		t.Fatalf("drag-to-pan should scroll viewport: before=%+v after=%+v", beforeDrag, afterDrag)
	}

	// Double-click toggles back to fit mode, and double-clicking again zooms to 100%.
	tt.ClickCount(vpCenter, 2)
	tt.Frame()
	if !z.mode.Peek().fit {
		t.Fatal("double-click while zoomed should return to fit mode")
	}
	tt.ClickCount(vpCenter, 2)
	tt.Frame()
	if z.mode.Peek().fit || formatImageZoom(z.peekEffectiveScale(d.peekImageNaturalSize())) != "100%" {
		t.Fatalf("double-click in scaled-down fit mode should zoom to 100%%, mode=%+v", z.mode.Peek())
	}

	// Switching tabs and returning preserves the zoom level.
	d.preview.Set(false)
	click(t, tt, "notes.txt")
	until(t, tt, func() bool { return a.current() != d })
	click(t, tt, "photo.png")
	until(t, tt, func() bool { return a.current() == d })
	tt.Frame()
	if z.mode.Peek().fit || !tt.HasExactText("100%") {
		t.Fatalf("returning to image tab should preserve 100%% zoom, mode=%+v texts=%q", z.mode.Peek(), tt.Texts())
	}

	// Splitting clones the zoom level and keeps both panes independently zoomable.
	click(t, tt, loc.SplitEditorRight())
	tt.Frame()
	groups := a.tabs.layout.Peek().groups()
	if len(groups) != 2 {
		t.Fatalf("expected 2 split groups, got %d", len(groups))
	}
	leftDoc, rightDoc := groups[0].current(), groups[1].current()
	if leftDoc == rightDoc || leftDoc.imageZoom == rightDoc.imageZoom {
		t.Fatal("split image views must have independent zoom states")
	}
	click(t, tt, loc.ImageZoomSelect())
	click(t, tt, "500%")
	tt.Frame()
	if formatImageZoom(rightDoc.imageZoom.peekEffectiveScale(rightDoc.peekImageNaturalSize())) != "500%" {
		t.Fatalf("expected active split view at 500%%")
	}
	if formatImageZoom(leftDoc.imageZoom.peekEffectiveScale(leftDoc.peekImageNaturalSize())) != "100%" {
		t.Fatalf("expected original split view to remain at 100%%")
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestSVGPreviewZoomAndStatusBar(t *testing.T) {
	root := t.TempDir()
	write(t, root, "badge.svg", `<svg width="100" height="50"><rect width="100" height="50" fill="blue"/></svg>`)
	a, tt := testApp(t, root)
	tt.Resize(1050, 600)
	d := openPreferenceFile(t, a, tt, "badge.svg")
	until(t, tt, func() bool { return tt.HasExactText("100 × 50 px") && tt.HasExactText("100%") })

	click(t, tt, "100%")
	click(t, tt, "500%")
	tt.Frame()
	if !tt.HasExactText("500%") {
		t.Fatalf("expected 500%% for zoomed SVG, texts=%q", tt.Texts())
	}
	pic, ok := tt.AccessByRole(ui.RoleImage, "badge.svg")
	if !ok || math.Abs(float64(pic.Bounds.W-500)) > 2 || math.Abs(float64(pic.Bounds.H-250)) > 2 {
		t.Fatalf("expected 500x250 SVG bounds at 500%%, got ok=%v bounds=%+v", ok, pic.Bounds)
	}

	// Command palette exposes image zoom commands when viewing an image.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Type(loc.ImageZoomReset())
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	until(t, tt, func() bool { return d.ensureImageZoom().mode.Peek().fit })
	if !tt.HasExactText("100%") {
		t.Fatalf("expected SVG reset back to 100%%, texts=%q", tt.Texts())
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func halfTransparentPNG(t *testing.T, width, height int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width / 2 {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestImagePreviewTransparencyCheckerboard(t *testing.T) {
	root := t.TempDir()
	write(t, root, "alpha.png", halfTransparentPNG(t, 200, 100))
	a, tt := testApp(t, root)
	tt.Resize(1050, 600)
	d := openPreferenceFile(t, a, tt, "alpha.png")
	tt.Frame()

	z := d.ensureImageZoom()
	vpBox := z.el.Bounds()
	dst := imageRenderedRect(vpBox, d.peekImageNaturalSize(), z.mode.Peek())
	if dst.W != 200 || dst.H != 100 {
		t.Fatalf("expected 200x100 rendered rect in fit mode, got %+v", dst)
	}

	frame := tt.Image()
	// Opaque left half must remain pure red.
	opaquePx := frame.RGBAAt(int(dst.X+20), int(dst.Y+20))
	if opaquePx.R < 250 || opaquePx.G > 10 || opaquePx.B > 10 {
		t.Fatalf("expected opaque red pixel in left half, got %v", opaquePx)
	}

	// Transparent right half must show alternating 8-DIP checkerboard squares.
	tx, ty := int(dst.X+124), int(dst.Y+20)
	cellA := frame.RGBAAt(tx, ty)
	cellRight := frame.RGBAAt(tx+imageCheckerCell, ty)
	cellDown := frame.RGBAAt(tx, ty+imageCheckerCell)
	cellDiag := frame.RGBAAt(tx+imageCheckerCell, ty+imageCheckerCell)
	if cellA == cellRight || cellA == cellDown {
		t.Fatalf("expected alternating checkerboard cells in transparent area: A=%v right=%v down=%v", cellA, cellRight, cellDown)
	}
	if cellA != cellDiag {
		t.Fatalf("expected diagonal checkerboard cells to match: A=%v diag=%v", cellA, cellDiag)
	}

	// Area outside the image bounds must remain uniform canvas background (no checkerboard).
	outA := frame.RGBAAt(int(dst.X-12), int(dst.Y+20))
	outB := frame.RGBAAt(int(dst.X-12), int(dst.Y+20+imageCheckerCell))
	if outA != outB {
		t.Fatalf("checkerboard must not bleed outside image bounds: %v vs %v", outA, outB)
	}

	// Zooming to 200% expands the checkerboard strictly with the 400x200 image bounds
	// while keeping the checkerboard cell size constant (8 DIPs).
	click(t, tt, "100%")
	click(t, tt, "200%")
	tt.Frame()
	frame = tt.Image()
	zoomDst := imageRenderedRect(vpBox, d.peekImageNaturalSize(), z.mode.Peek())
	if zoomDst.W != 400 || zoomDst.H != 200 {
		t.Fatalf("expected 400x200 rendered rect at 200%%, got %+v", zoomDst)
	}
	zx, zy := int(zoomDst.X+244), int(zoomDst.Y+44)
	zCellA := frame.RGBAAt(zx, zy)
	zCellRight := frame.RGBAAt(zx+imageCheckerCell, zy)
	zCellDiag := frame.RGBAAt(zx+imageCheckerCell, zy+imageCheckerCell)
	if zCellA == zCellRight || zCellA != zCellDiag {
		t.Fatalf("expected constant 8-DIP checkerboard cells at 200%% zoom: A=%v right=%v diag=%v", zCellA, zCellRight, zCellDiag)
	}
	zOutA := frame.RGBAAt(int(zoomDst.X-12), int(zoomDst.Y+44))
	zOutB := frame.RGBAAt(int(zoomDst.X-12), int(zoomDst.Y+44+imageCheckerCell))
	if zOutA != zOutB {
		t.Fatalf("checkerboard bled outside zoomed image bounds: %v vs %v", zOutA, zOutB)
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestImagePreviewPlainWheelZoom(t *testing.T) {
	root := t.TempDir()
	write(t, root, "wheel.png", previewPNG(t, 1200, 800))
	a, tt := testApp(t, root)
	tt.Resize(1050, 620)
	d := openPreferenceFile(t, a, tt, "wheel.png")
	tt.Frame()

	z := d.ensureImageZoom()
	vpCenter := z.el.Bounds().Center()
	initial := z.peekEffectiveScale(d.peekImageNaturalSize())

	// Plain mouse wheel up (no Cmd/Ctrl modifier) zooms in from fit mode.
	tt.Scroll(vpCenter, 0, -120)
	tt.Frame()
	afterIn := z.peekEffectiveScale(d.peekImageNaturalSize())
	if z.mode.Peek().fit || afterIn <= initial {
		t.Fatalf("plain wheel up should zoom in: initial=%v after=%v fit=%v", initial, afterIn, z.mode.Peek().fit)
	}

	// Plain mouse wheel down zooms out.
	tt.Scroll(vpCenter, 0, 120)
	tt.Frame()
	afterOut := z.peekEffectiveScale(d.peekImageNaturalSize())
	if afterOut >= afterIn {
		t.Fatalf("plain wheel down should zoom out: before=%v after=%v", afterIn, afterOut)
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}
