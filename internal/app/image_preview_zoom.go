package app

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
)

const (
	imagePreviewPadding float32 = 24
	minImageZoom        float32 = 0.10 // 10%
	maxImageZoom        float32 = 20.0 // 2000%
	maxSVGRasterDim     float32 = 4096 // MyGo Painter.Image skips SVG rasterization above 4096px.
	svgFallbackMaxDim           = 2048
	imageCheckerCell            = 8   // DIP size of each checkerboard square (constant across zoom levels).
	imageCheckerTile            = 128 // 16x16 cells per cached tile for seamless tiling.
)

var (
	imageCheckerOnce  sync.Once
	darkCheckerTile   *ui.Bitmap
	lightCheckerTile  *ui.Bitmap
	imageZoomPresets  = []int{1000, 500, 200, 100, 50, 20}
	imageZoomSteps   = []float32{
		0.10, 0.20, 0.25, 0.33, 0.50, 0.67, 0.75, 1.00,
		1.25, 1.50, 2.00, 3.00, 4.00, 5.00, 8.00, 10.00, 15.00, 20.00,
	}
)

type imageZoomMode struct {
	fit   bool
	scale float32
}

type imagePreviewZoom struct {
	mode     *ui.Signal[imageZoomMode]
	viewport *ui.Signal[ui.Size]
	svgSize  *ui.Signal[ui.Size]
	scroll   *ui.ScrollState
	el       ui.Element
}

func newImagePreviewZoom() *imagePreviewZoom {
	return &imagePreviewZoom{
		mode:     ui.NewSignal(imageZoomMode{fit: true}),
		viewport: ui.NewSignal(ui.Size{}),
		svgSize:  ui.NewSignal(ui.Size{}),
		scroll:   ui.NewScrollState(),
	}
}

func (z *imagePreviewZoom) clone() *imagePreviewZoom {
	if z == nil {
		return nil
	}
	return &imagePreviewZoom{
		mode:     ui.NewSignal(z.mode.Peek()),
		viewport: ui.NewSignal(ui.Size{}),
		svgSize:  ui.NewSignal(z.svgSize.Peek()),
		scroll:   ui.NewScrollState(),
	}
}

func (d *document) ensureImageZoom() *imagePreviewZoom {
	if d == nil {
		return nil
	}
	if d.imageZoom == nil {
		d.imageZoom = newImagePreviewZoom()
	}
	return d.imageZoom
}

func (d *document) imageNaturalSize() ui.Size {
	if d == nil {
		return ui.Size{}
	}
	if d.image != nil {
		return ui.Size{Width: float32(d.image.width), Height: float32(d.image.height)}
	}
	if d.imageZoom != nil {
		return d.imageZoom.svgSize.Get()
	}
	return ui.Size{}
}

func (d *document) peekImageNaturalSize() ui.Size {
	return ui.Untrack(d.imageNaturalSize)
}

func clampImageZoom(scale float32) float32 {
	if math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) || scale <= 0 {
		return 1
	}
	return min(max(scale, minImageZoom), maxImageZoom)
}

func clampFloat32(v, lo, hi float32) float32 {
	if hi < lo {
		return lo
	}
	return min(max(v, lo), hi)
}

func imageFitScale(nat, vp ui.Size) float32 {
	if nat.Width <= 0 || nat.Height <= 0 {
		return 1
	}
	availW := vp.Width - 2*imagePreviewPadding
	availH := vp.Height - 2*imagePreviewPadding
	if availW <= 0 || availH <= 0 {
		return 1
	}
	return max(min(availW/nat.Width, availH/nat.Height, 1), 0.01)
}

func formatImageZoom(scale float32) string {
	pct := max(1, int(math.Round(float64(scale)*100)))
	return fmt.Sprintf("%d%%", pct)
}

func zoomedImageDimensions(nat ui.Size, scale float32) (float32, float32) {
	if nat.Width <= 0 || nat.Height <= 0 {
		return 0, 0
	}
	s := clampImageZoom(scale)
	return max(1, nat.Width*s), max(1, nat.Height*s)
}

func nextImageZoomIn(cur float32) float32 {
	threshold := cur * 1.01
	for _, step := range imageZoomSteps {
		if step > threshold {
			return step
		}
	}
	return maxImageZoom
}

func nextImageZoomOut(cur float32) float32 {
	threshold := cur / 1.01
	for i := len(imageZoomSteps) - 1; i >= 0; i-- {
		if imageZoomSteps[i] < threshold {
			return imageZoomSteps[i]
		}
	}
	return minImageZoom
}

func (z *imagePreviewZoom) effectiveScale(nat ui.Size) float32 {
	m := z.mode.Get()
	if !m.fit && m.scale > 0 {
		return clampImageZoom(m.scale)
	}
	return imageFitScale(nat, z.viewport.Get())
}

func (z *imagePreviewZoom) peekEffectiveScale(nat ui.Size) float32 {
	m := z.mode.Peek()
	if !m.fit && m.scale > 0 {
		return clampImageZoom(m.scale)
	}
	return imageFitScale(nat, z.viewport.Peek())
}

func (z *imagePreviewZoom) setFit() {
	z.mode.Set(imageZoomMode{fit: true})
	z.scroll.ScrollTo(0, 0)
}

func peekScrollPos(sc *ui.ScrollState) ui.Point {
	return ui.Untrack(func() ui.Point {
		return ui.Point{X: sc.X(), Y: sc.Y()}
	})
}

func (z *imagePreviewZoom) setScaleAt(nat ui.Size, newScale, anchorX, anchorY float32) {
	newScale = clampImageZoom(newScale)
	vp := z.viewport.Peek()
	oldMode := z.mode.Peek()
	oldScale := z.peekEffectiveScale(nat)

	var oldSX, oldSY float32
	if !oldMode.fit {
		pos := peekScrollPos(z.scroll)
		oldSX, oldSY = pos.X, pos.Y
	}

	oldDW, oldDH := zoomedImageDimensions(nat, oldScale)
	oldSW := max(vp.Width, oldDW+2*imagePreviewPadding)
	oldSH := max(vp.Height, oldDH+2*imagePreviewPadding)
	oldImgX := (oldSW - oldDW) / 2
	oldImgY := (oldSH - oldDH) / 2

	newDW, newDH := zoomedImageDimensions(nat, newScale)
	newSW := max(vp.Width, newDW+2*imagePreviewPadding)
	newSH := max(vp.Height, newDH+2*imagePreviewPadding)
	newImgX := (newSW - newDW) / 2
	newImgY := (newSH - newDH) / 2

	var newSX, newSY float32
	if vp.Width > 0 && vp.Height > 0 && oldDW > 0 && oldDH > 0 {
		u := (oldSX + anchorX - oldImgX) / oldDW
		v := (oldSY + anchorY - oldImgY) / oldDH
		newSX = clampFloat32(newImgX+u*newDW-anchorX, 0, max(0, newSW-vp.Width))
		newSY = clampFloat32(newImgY+v*newDH-anchorY, 0, max(0, newSH-vp.Height))
	}

	z.mode.Set(imageZoomMode{fit: false, scale: newScale})
	z.scroll.ScrollTo(newSX, newSY)
}

func (z *imagePreviewZoom) setScaleCentered(nat ui.Size, newScale float32) {
	vp := z.viewport.Peek()
	z.setScaleAt(nat, newScale, vp.Width/2, vp.Height/2)
}

func (z *imagePreviewZoom) zoomIn(nat ui.Size) {
	z.setScaleCentered(nat, nextImageZoomIn(z.peekEffectiveScale(nat)))
}

func (z *imagePreviewZoom) zoomOut(nat ui.Size) {
	z.setScaleCentered(nat, nextImageZoomOut(z.peekEffectiveScale(nat)))
}

func (z *imagePreviewZoom) toggleDoubleClickZoom(nat ui.Size, anchorX, anchorY float32) {
	if !z.mode.Peek().fit {
		z.setFit()
		return
	}
	target := float32(1)
	if imageFitScale(nat, z.viewport.Peek()) >= 0.99 {
		target = 2
	}
	z.setScaleAt(nat, target, anchorX, anchorY)
}

func (z *imagePreviewZoom) focus() bool {
	if z != nil && z.el.Valid() {
		z.el.Focus()
		return true
	}
	return false
}

type svgRasterCache struct {
	svg    *ui.SVG
	w, h   int
	bitmap *ui.Bitmap
}

func (c *svgRasterCache) sourceFor(svg *ui.SVG, displayW, displayH, dpr float32) ui.ImageSource {
	if svg == nil {
		return nil
	}
	if dpr <= 0 {
		dpr = 1
	}
	if displayW*dpr <= maxSVGRasterDim-2 && displayH*dpr <= maxSVGRasterDim-2 {
		return svg
	}
	sw, sh := svg.Size()
	if sw <= 0 || sh <= 0 {
		return svg
	}
	scale := min(float32(svgFallbackMaxDim)/sw, float32(svgFallbackMaxDim)/sh)
	rw := max(1, int(math.Round(float64(sw*scale))))
	rh := max(1, int(math.Round(float64(sh*scale))))
	if c.svg != svg || c.w != rw || c.h != rh || c.bitmap == nil {
		c.svg, c.w, c.h = svg, rw, rh
		c.bitmap = ui.NewBitmap(svg.Image(rw, rh, nil))
	}
	return c.bitmap
}

func makeCheckerBitmap(a, b color.NRGBA) *ui.Bitmap {
	img := image.NewNRGBA(image.Rect(0, 0, imageCheckerTile, imageCheckerTile))
	for y := range imageCheckerTile {
		cy := (y / imageCheckerCell) & 1
		row := y * img.Stride
		for x := range imageCheckerTile {
			c := a
			if ((x/imageCheckerCell)&1)^cy != 0 {
				c = b
			}
			off := row + x*4
			img.Pix[off] = c.R
			img.Pix[off+1] = c.G
			img.Pix[off+2] = c.B
			img.Pix[off+3] = c.A
		}
	}
	return ui.NewBitmap(img).Pixelated()
}

func checkerTileBitmap(dark bool) *ui.Bitmap {
	imageCheckerOnce.Do(func() {
		// Subtle translucent overlays adapt to any dark or light editor theme
		// while making transparent layers and image edges immediately clear.
		darkCheckerTile = makeCheckerBitmap(
			color.NRGBA{R: 0, G: 0, B: 0, A: 72},
			color.NRGBA{R: 255, G: 255, B: 255, A: 18},
		)
		lightCheckerTile = makeCheckerBitmap(
			color.NRGBA{R: 0, G: 0, B: 0, A: 8},
			color.NRGBA{R: 0, G: 0, B: 0, A: 30},
		)
	})
	if dark {
		return darkCheckerTile
	}
	return lightCheckerTile
}

func imageRenderedRect(stageBox ui.Rect, nat ui.Size, m imageZoomMode) ui.Rect {
	if nat.Width <= 0 || nat.Height <= 0 || stageBox.W <= 0 || stageBox.H <= 0 {
		return ui.Rect{}
	}
	if m.fit {
		inner := ui.Rect{
			X: stageBox.X + imagePreviewPadding,
			Y: stageBox.Y + imagePreviewPadding,
			W: max(0, stageBox.W-2*imagePreviewPadding),
			H: max(0, stageBox.H-2*imagePreviewPadding),
		}
		if inner.W <= 0 || inner.H <= 0 {
			return ui.Rect{}
		}
		scale := min(inner.W/nat.Width, inner.H/nat.Height, 1)
		w, h := nat.Width*scale, nat.Height*scale
		return ui.Rect{
			X: inner.X + (inner.W-w)/2,
			Y: inner.Y + (inner.H-h)/2,
			W: w,
			H: h,
		}
	}
	dw, dh := zoomedImageDimensions(nat, m.scale)
	return ui.Rect{
		X: stageBox.X + (stageBox.W-dw)/2,
		Y: stageBox.Y + (stageBox.H-dh)/2,
		W: dw,
		H: dh,
	}
}

func drawImageCheckerboard(p *ui.Painter, dst ui.Rect) {
	if dst.W <= 0 || dst.H <= 0 {
		return
	}
	vis := p.Visible()
	ix0 := max(dst.X, vis.X)
	iy0 := max(dst.Y, vis.Y)
	ix1 := min(dst.X+dst.W, vis.X+vis.W)
	iy1 := min(dst.Y+dst.H, vis.Y+vis.H)
	if ix1 <= ix0 || iy1 <= iy0 {
		return
	}
	tile := checkerTileBitmap(p.Theme().Dark)
	p.Clip(dst, 0, func() {
		startCol := int(math.Floor(float64((ix0 - dst.X) / imageCheckerTile)))
		startRow := int(math.Floor(float64((iy0 - dst.Y) / imageCheckerTile)))
		endCol := int(math.Ceil(float64((ix1 - dst.X) / imageCheckerTile)))
		endRow := int(math.Ceil(float64((iy1 - dst.Y) / imageCheckerTile)))
		for row := startRow; row < endRow; row++ {
			y := dst.Y + float32(row)*imageCheckerTile
			for col := startCol; col < endCol; col++ {
				x := dst.X + float32(col)*imageCheckerTile
				p.Image(tile, ui.Rect{X: x, Y: y, W: imageCheckerTile, H: imageCheckerTile}, ui.FillBox)
			}
		}
	})
}

func syncImageFit(imgEl *ui.ImageElement, z *imagePreviewZoom) {
	if z.mode.Peek().fit {
		imgEl.Fit(ui.ScaleDown)
	} else {
		imgEl.Fit(ui.Contain)
	}
	ui.Watch(func() bool { return z.mode.Get().fit }, func(fit, _ bool) {
		if fit {
			imgEl.Fit(ui.ScaleDown)
		} else {
			imgEl.Fit(ui.Contain)
		}
	})
}

func (a *app) imagePreviewPage(d *document) {
	if d == nil {
		return
	}
	z := d.ensureImageZoom()
	dragging := ui.NewSignal(false)

	canPan := func() bool {
		if z.mode.Get().fit {
			return false
		}
		return z.scroll.MaxX() > 0.5 || z.scroll.MaxY() > 0.5
	}
	canPanPeek := func() bool {
		return ui.Untrack(canPan)
	}

	vp := ui.Column().TabStop(false).FocusRing(false).TrackScroll(z.scroll).Style(
		fill, s.Height(0),
		s.Overflow(func() s.OverflowMode {
			if z.mode.Get().fit {
				return s.Clip
			}
			return s.ScrollBoth
		}),
		s.Cursor(func() s.CursorShape {
			if dragging.Get() {
				return s.CursorGrabbing
			}
			if canPan() {
				return s.CursorGrab
			}
			return s.CursorDefault
		}),
	)
	z.el = vp
	ui.OnCleanup(func() {
		if z.el == vp {
			z.el = ui.Element{}
		}
	})

	vpSize := vp.Size()
	ui.Watch(vpSize.Get, func(sz, _ ui.Size) {
		z.viewport.Set(sz)
	})

	vp.OnPinch(func(p ui.Pinch) {
		nat := d.peekImageNaturalSize()
		if nat.Width <= 0 || nat.Height <= 0 || p.Scale <= 0 {
			return
		}
		cur := z.peekEffectiveScale(nat)
		z.setScaleAt(nat, cur*p.Scale, p.X, p.Y)
	})

	vp.OnScroll(func(ev ui.ScrollEvent) bool {
		nat := d.peekImageNaturalSize()
		if nat.Width <= 0 || nat.Height <= 0 {
			return false
		}
		if ev.DY == 0 {
			return ev.Mods&(ui.Cmd|ui.Ctrl) != 0
		}
		cur := z.peekEffectiveScale(nat)
		var next float32
		if ev.Precise {
			next = cur * float32(math.Exp(float64(-ev.DY)*0.01))
		} else if ev.DY < 0 {
			next = nextImageZoomIn(cur)
		} else {
			next = nextImageZoomOut(cur)
		}
		z.setScaleAt(nat, next, ev.X, ev.Y)
		return true
	})

	var dragStart ui.Point
	var dragScrollX, dragScrollY float32
	vp.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			vp.Focus()
			if ev.Clicks == 2 {
				dragging.Set(false)
				if nat := d.peekImageNaturalSize(); nat.Width > 0 && nat.Height > 0 {
					z.toggleDoubleClickZoom(nat, ev.X, ev.Y)
				}
				return
			}
			if canPanPeek() {
				dragging.Set(true)
				dragStart = ev.Window
				pos := peekScrollPos(z.scroll)
				dragScrollX, dragScrollY = pos.X, pos.Y
			}
		case ui.PointerMove:
			if !dragging.Peek() {
				return
			}
			z.scroll.ScrollTo(dragScrollX-(ev.Window.X-dragStart.X), dragScrollY-(ev.Window.Y-dragStart.Y))
		case ui.PointerRelease, ui.PointerCancel:
			if dragging.Peek() {
				dragging.Set(false)
			}
		}
	})

	vp.OnKey(func(k ui.KeyEvent) bool {
		nat := d.peekImageNaturalSize()
		if nat.Width <= 0 || nat.Height <= 0 {
			return false
		}
		noMods := k.Mods == 0
		cmdOnly := k.Mods == ui.Cmd
		cmdShift := k.Mods == ui.Cmd|ui.Shift
		shiftOnly := k.Mods == ui.Shift
		switch k.Key {
		case ui.KeyEqual:
			if cmdOnly || cmdShift || noMods || shiftOnly {
				z.zoomIn(nat)
				return true
			}
		case ui.KeyMinus:
			if cmdOnly || noMods {
				z.zoomOut(nat)
				return true
			}
		case ui.Key0:
			if cmdOnly || noMods {
				z.setFit()
				return true
			}
		}
		return false
	})

	stageStyle := s.Dynamic(func() s.Attr {
		m := z.mode.Get()
		if m.fit {
			return s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(imagePreviewPadding), s.Justify(s.Center), s.Align(s.Center))
		}
		nat := d.imageNaturalSize()
		if nat.Width <= 0 || nat.Height <= 0 {
			return s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(imagePreviewPadding), s.Justify(s.Center), s.Align(s.Center))
		}
		vpSz := vpSize.Get()
		dw, dh := zoomedImageDimensions(nat, m.scale)
		sw := max(vpSz.Width, dw+2*imagePreviewPadding)
		sh := max(vpSz.Height, dh+2*imagePreviewPadding)
		return s.Of(s.Width(s.Length(sw)), s.Height(s.Length(sh)), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center))
	})

	imgStyle := s.Dynamic(func() s.Attr {
		m := z.mode.Get()
		if m.fit {
			return s.Of(s.Width(s.Fill), s.Height(s.Fill))
		}
		nat := d.imageNaturalSize()
		if nat.Width <= 0 || nat.Height <= 0 {
			return s.Of(s.Width(s.Fill), s.Height(s.Fill))
		}
		dw, dh := zoomedImageDimensions(nat, m.scale)
		return s.Of(s.Width(s.Length(dw)), s.Height(s.Length(dh)), s.NoShrink(true))
	})

	vp.Children(func() {
		stage := ui.Column().Style(stageStyle).Draw(func(p *ui.Painter, box ui.Rect) {
			dst := imageRenderedRect(box, d.peekImageNaturalSize(), z.mode.Peek())
			drawImageCheckerboard(p, dst)
		})
		type checkerKey struct {
			mode    imageZoomMode
			nat     ui.Size
			palette *themePalette
		}
		ui.Watch(func() checkerKey {
			return checkerKey{z.mode.Get(), d.imageNaturalSize(), a.theme.sig.Get()}
		}, func(_, _ checkerKey) {
			stage.Repaint()
		})
		stage.Children(func() {
			if d.image != nil {
				imgEl := ui.Image(func() ui.ImageSource { return d.image.src })
				imgEl.Label(d.title()).Style(imgStyle)
				syncImageFit(imgEl, z)
				return
			}
			if d.edit == nil {
				return
			}
			// Parse the current SVG, including unsaved changes, off the UI thread.
			svg := ui.NewAsync(d.contentVersion, func(_ context.Context, _ uint64) (*imagePreview, error) {
				return decodeImagePreview(d.path, []byte(d.edit.Buffer.String()))
			})
			ui.Watch(func() ui.Size {
				if svg.Err() != nil {
					return ui.Size{}
				}
				img := svg.Get()
				if img == nil {
					return ui.Size{}
				}
				if sv, ok := img.src.(*ui.SVG); ok {
					w, h := sv.Size()
					if w > 0 && h > 0 {
						return ui.Size{Width: w, Height: h}
					}
				}
				return ui.Size{Width: float32(img.width), Height: float32(img.height)}
			}, func(sz, _ ui.Size) {
				z.svgSize.Set(sz)
			})
			scaleSig := ui.Current().Scale()
			ui.Errored(func(err error, _ func()) { hint(err.Error()) }, func() {
				var cache svgRasterCache
				imgEl := ui.Image(func() ui.ImageSource {
					img := svg.Get()
					if img == nil {
						return nil
					}
					sv, ok := img.src.(*ui.SVG)
					if !ok {
						return img.src
					}
					m := z.mode.Get()
					if m.fit {
						return sv
					}
					w, h := sv.Size()
					if w <= 0 || h <= 0 {
						w, h = float32(img.width), float32(img.height)
					}
					dw, dh := zoomedImageDimensions(ui.Size{Width: w, Height: h}, m.scale)
					return cache.sourceFor(sv, dw, dh, scaleSig.Get())
				})
				imgEl.Label(d.title()).Style(imgStyle)
				syncImageFit(imgEl, z)
			})
		})
	})
}

func (a *app) pickImageZoom(d *document) {
	if d == nil {
		return
	}
	nat := d.peekImageNaturalSize()
	if nat.Width <= 0 || nat.Height <= 0 {
		return
	}
	z := d.ensureImageZoom()
	curMode := z.mode.Peek()
	curPct := int(math.Round(float64(curMode.scale) * 100))
	en := loc.In("en")
	items := make([]pickItem, 0, len(imageZoomPresets)+1)
	for _, pct := range imageZoomPresets {
		label := fmt.Sprintf("%d%%", pct)
		item := pickItem{
			ID:       strconv.Itoa(pct),
			Title:    label,
			Keywords: strconv.Itoa(pct) + " " + label,
		}
		if !curMode.fit && curPct == pct {
			item.Hint = loc.ImageZoomCurrent()
		}
		items = append(items, item)
	}
	fitItem := pickItem{
		ID:       "fit",
		Title:    loc.ImageZoomWholeImage(),
		Keywords: en.ImageZoomWholeImage() + " fit reset whole image",
	}
	if curMode.fit {
		fitItem.Hint = loc.ImageZoomCurrent()
	}
	items = append(items, fitItem)

	c := ui.Current()
	restoreFocus := func() {
		c.Post(func() {
			if a.current() == d {
				z.focus()
			}
		})
	}
	a.showPicker(&statusPicker{
		title: loc.ImageZoomSelect(),
		items: items,
		choose: func(id string) {
			if id == "fit" {
				z.setFit()
			} else if pct, err := strconv.Atoi(id); err == nil && pct > 0 {
				z.setScaleCentered(d.peekImageNaturalSize(), float32(pct)/100)
			}
			restoreFocus()
		},
		onCancel: restoreFocus,
	})
}
