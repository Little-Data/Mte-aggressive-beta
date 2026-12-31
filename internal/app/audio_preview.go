package app

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
)

func (a *app) audioPreviewPage(d *document) {
	if d == nil || d.audio == nil {
		return
	}
	au := d.audio
	c := ui.Current()

	vp := ui.Column().TabStop(false).FocusRing(false).Label(d.title()).Style(
		fill, s.Height(0), s.Background(canvas), s.Overflow(s.Clip),
	)
	au.el = vp
	ui.OnCleanup(func() {
		if au.el == vp {
			au.el = ui.Element{}
		}
		// Pause playback when switching away from this tab so audio does not
		// continue playing unseen from a background tab.
		au.pause()
	})

	if !au.opened && !au.closed {
		c.Post(func() { au.ensureOpen(a) })
	}

	vpSize := vp.Size()

	vp.OnKey(func(k ui.KeyEvent) bool {
		if au.player.Peek() == nil {
			return false
		}
		noMods := k.Mods == 0
		shiftOnly := k.Mods == ui.Shift
		switch k.Key {
		case ui.KeySpace, ui.KeyK:
			if noMods {
				au.togglePlay()
				return true
			}
		case ui.KeyLeft:
			if noMods {
				au.stepSeek(-5 * time.Second)
				return true
			}
			if shiftOnly {
				au.stepSeek(-1 * time.Second)
				return true
			}
		case ui.KeyRight:
			if noMods {
				au.stepSeek(5 * time.Second)
				return true
			}
			if shiftOnly {
				au.stepSeek(1 * time.Second)
				return true
			}
		case ui.KeyHome, ui.Key0:
			if noMods {
				au.seekTo(0)
				return true
			}
		case ui.KeyM:
			if noMods {
				au.toggleMute()
				return true
			}
		case ui.KeyL:
			if noMods {
				au.toggleLoop()
				return true
			}
		case ui.KeyUp:
			if noMods {
				au.adjustVolume(0.1)
				return true
			}
		case ui.KeyDown:
			if noMods {
				au.adjustVolume(-0.1)
				return true
			}
		}
		return false
	})

	vp.Children(func() {
		ui.DynamicOn(au.player.Get, func(p audioPlayback) {
			if p == nil {
				ui.Show(func() bool { return au.openErr.Get() != nil }, func() {
					a.audioErrorNotice(d, au.openErr.Get)
				}, func() {
					ui.Column().Style(fill, s.Height(0), s.Padding(24), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
						hint(loc.AudioLoading())
					})
				})
				return
			}

			// Poll playback position smoothly while active; cancel automatically on pause/unmount.
			ui.Effect(func() {
				if !au.playing.Get() {
					return
				}
				var cancel func()
				var tick func()
				tick = func() {
					if au.closed || au.player.Peek() != p {
						return
					}
					au.syncFromPlayer()
					if au.playing.Peek() {
						cancel = c.After(100*time.Millisecond, tick)
					}
				}
				cancel = c.After(100*time.Millisecond, tick)
				ui.OnCleanup(func() {
					if cancel != nil {
						cancel()
					}
				})
			})

			// Sync seek slider drags to the active player.
			ui.Watch(au.seek.Get, func(sec, _ float64) {
				if sec == au.lastSeek {
					return
				}
				au.seekTo(time.Duration(sec * float64(time.Second)))
			})

			// Sync volume slider drags to the active player and mute state.
			lastVol := au.volume.Peek()
			ui.Watch(au.volume.Get, func(vol, _ float64) {
				if vol == lastVol {
					return
				}
				lastVol = vol
				au.applyVolume(vol)
			})

			ui.Show(func() bool { return au.playErr.Get() != nil }, func() {
				a.audioErrorNotice(d, au.playErr.Get)
			}, func() {
				stage := ui.Column().Style(fill, s.Height(0), s.Padding(32), s.Justify(s.Center), s.Align(s.Center))
				stage.OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress && ev.Button == 0 {
						vp.Focus()
						if ev.Clicks >= 2 {
							au.togglePlay()
						}
					}
				})
				stage.Children(func() {
					a.audioWaveformStage(vp, au)
				})
				a.audioControlBar(vp, au, vpSize)
			})
		})
	})
}

func resampleWaveformBars(src []float32, count int) []float32 {
	if count <= 0 || len(src) == 0 {
		return nil
	}
	if len(src) == count {
		return src
	}
	out := make([]float32, count)
	scale := float64(len(src)) / float64(count)
	for i := range count {
		start := int(float64(i) * scale)
		end := int(float64(i+1) * scale)
		if end <= start {
			end = start + 1
		}
		if start >= len(src) {
			start = len(src) - 1
		}
		if end > len(src) {
			end = len(src)
		}
		var sum, mx float32
		for j := start; j < end; j++ {
			v := src[j]
			sum += v
			if v > mx {
				mx = v
			}
		}
		avg := sum / float32(end-start)
		out[i] = 0.45*avg + 0.55*mx
	}
	return out
}

func (a *app) audioWaveformStage(vp ui.Element, au *audioPreview) {
	hoverRatio := ui.NewSignal(float32(-1))

	// Seamless floating gradient-bar waveform directly on the canvas (no card box,
	// border, or backdrop rectangle that could create a hard edge).
	wave := ui.Box().Label(loc.FilesAudioPreview()).Style(
		s.Width(s.Fill), s.MaxWidth(780), s.Height(168), s.Cursor(s.CursorPointer),
	)
	wave.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 16 || r.H <= 36 {
			return
		}
		const (
			padX       float32 = 8
			topReserve float32 = 24 // Room for floating hover timestamp pill.
			botReserve float32 = 10
		)
		innerX := r.X + padX
		innerW := r.W - padX*2
		waveTop := r.Y + topReserve
		waveH := r.H - topReserve - botReserve
		axisY := waveTop + waveH*0.62
		topMaxH := axisY - waveTop - 4
		botMaxH := (waveTop + waveH) - axisY - 4

		dur := au.duration.Peek().Seconds()
		pos := au.position.Peek().Seconds()
		playing := au.playing.Peek()
		if playing {
			if pl := au.player.Peek(); pl != nil {
				pos = pl.Position().Seconds()
			}
			p.AnimationFrame()
		}
		progress := 0.0
		if dur > 0 {
			progress = min(max(pos/dur, 0), 1)
		}
		hr := hoverRatio.Peek()

		playX := innerX + float32(progress)*innerW
		hoverX := float32(-1)
		if hr >= 0 {
			hoverX = innerX + hr*innerW
		}

		// Subtle center reflection hairline fading smoothly at both ends.
		p.FillGradient(ui.Rect{X: innerX, Y: axisY, W: innerW, H: 1}, ui.LinearGradient{
			Angle: 90,
			Stops: []ui.GradientStop{
				{Color: s.Transparent, At: 0},
				{Color: muted.Alpha(0.20), At: 0.10},
				{Color: muted.Alpha(0.20), At: 0.90},
				{Color: s.Transparent, At: 1},
			},
		}, 0)

		rawBars := au.peaks.Peek()
		if len(rawBars) == 0 {
			return
		}

		// Adaptive bar density: crisp ~3 DIP rounded pill bars with ~2.5 DIP gaps.
		const targetPitch float32 = 5.5
		count := int(innerW / targetPitch)
		if count < 28 {
			count = 28
		}
		if count > 140 {
			count = 140
		}
		bars := resampleWaveformBars(rawBars, count)
		step := innerW / float32(len(bars))
		barW := clampFloat32(step*0.56, 2, 3.5)
		radius := barW / 2

		accentHi := s.LightDark(s.Hex("#0284c7"), s.Hex("#38bdf8"))
		if pal := ui.Untrack(a.currentPalette); pal != nil && pal.link.IsSet() {
			if l, dk, ok := pal.link.Pair(); ok {
				accentHi = s.LightDark(l.MixOklab(s.Hex("#0284c7"), 0.45), dk.MixOklab(s.Hex("#38bdf8"), 0.45))
			} else if !pal.link.Themed() {
				accentHi = pal.link.MixOklab(s.Hex("#38bdf8"), 0.45)
			}
		}

		// Draw one full pass of bars inside a clip region with the given upper/lower gradients.
		drawBars := func(upperGrad, lowerGrad ui.LinearGradient, highlightNearPlayhead bool) {
			for i, amp := range bars {
				x := innerX + (float32(i)+0.5)*step - barW/2
				upH := max(float32(3), amp*topMaxH)
				downH := max(float32(2), amp*botMaxH)
				upRect := ui.Rect{X: x, Y: axisY - 1.5 - upH, W: barW, H: upH}
				loRect := ui.Rect{X: x, Y: axisY + 2.5, W: barW, H: downH}

				ug := upperGrad
				if highlightNearPlayhead && playing {
					dist := playX - (x + barW/2)
					if dist >= 0 && dist < 16 {
						ug = ui.LinearGradient{
							Angle: 180,
							Oklab: true,
							From:  accentHi,
							To:    blue,
						}
					}
				}
				p.FillGradient(upRect, ug, radius)
				p.FillGradient(loRect, lowerGrad, radius)
			}
		}

		// 1. Unplayed bars (pixel-exact clip right of playhead).
		unplayedClip := ui.Rect{X: playX, Y: r.Y, W: max(0, r.X+r.W-playX), H: r.H}
		if unplayedClip.W > 0 {
			p.Clip(unplayedClip, 0, func() {
				drawBars(
					ui.LinearGradient{
						Angle: 180,
						Stops: []ui.GradientStop{
							{Color: ink.Alpha(0.26), At: 0},
							{Color: ink.Alpha(0.18), At: 1},
						},
					},
					ui.LinearGradient{
						Angle: 180,
						Stops: []ui.GradientStop{
							{Color: ink.Alpha(0.12), At: 0},
							{Color: s.Transparent, At: 1},
						},
					},
					false,
				)
			})
		}

		// 2. Hover preview bars (between playhead and hover cursor).
		if hoverX > playX {
			hoverClip := ui.Rect{X: playX, Y: r.Y, W: hoverX - playX, H: r.H}
			p.Clip(hoverClip, 0, func() {
				drawBars(
					ui.LinearGradient{
						Angle: 180,
						Oklab: true,
						Stops: []ui.GradientStop{
							{Color: accentHi.Alpha(0.62), At: 0},
							{Color: blue.Alpha(0.45), At: 1},
						},
					},
					ui.LinearGradient{
						Angle: 180,
						Stops: []ui.GradientStop{
							{Color: blue.Alpha(0.20), At: 0},
							{Color: s.Transparent, At: 1},
						},
					},
					false,
				)
			})
		}

		// 3. Played bars (pixel-exact clip left of playhead, smooth vertical gradient + faded reflection).
		playedClip := ui.Rect{X: r.X, Y: r.Y, W: max(0, playX-r.X), H: r.H}
		if playedClip.W > 0 {
			p.Clip(playedClip, 0, func() {
				drawBars(
					ui.LinearGradient{
						Angle: 180,
						Oklab: true,
						Stops: []ui.GradientStop{
							{Color: accentHi, At: 0},
							{Color: blue, At: 1},
						},
					},
					ui.LinearGradient{
						Angle: 180,
						Oklab: true,
						Stops: []ui.GradientStop{
							{Color: blue.Alpha(0.34), At: 0},
							{Color: blue.Alpha(0.08), At: 0.6},
							{Color: s.Transparent, At: 1},
						},
					},
					true,
				)
			})
		}

		// 4. Hover vertical guideline + compact floating timestamp pill.
		if hoverX >= 0 && dur > 0 {
			p.FillGradient(ui.Rect{X: hoverX - 0.5, Y: waveTop, W: 1, H: waveH}, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: s.Transparent, At: 0},
					{Color: ink.Alpha(0.32), At: 0.18},
					{Color: ink.Alpha(0.32), At: 0.82},
					{Color: s.Transparent, At: 1},
				},
			}, 0)

			hoverDur := time.Duration(float64(dur) * float64(hr) * float64(time.Second))
			ts := formatVideoDuration(hoverDur)
			layout := p.ShapeText(ts, s.Of(s.FontSize(11), s.Font("monospace")), 0)
			pillW := layout.Width + 12
			pillH := layout.Height + 6
			pillX := clampFloat32(hoverX-pillW/2, r.X+2, r.X+r.W-pillW-2)
			pillY := r.Y + max(0, topReserve-pillH-4)
			pillRect := ui.Rect{X: pillX, Y: pillY, W: pillW, H: pillH}
			pal := ui.Untrack(a.currentPalette)
			pillBG := pal.tooltipBG
			pillBorder := pal.tooltipBorder
			if !pillBG.IsSet() {
				pillBG = pal.panelBG
			}
			p.Fill(pillRect, pillBG, 5)
			if pillBorder.IsSet() {
				p.Border(pillRect, pillBorder, 1, 5)
			}
			p.Text(layout, pillX+6, pillY+3, ink)
		}

		// 5. Sleek glowing playhead needle.
		if dur > 0 {
			needleRect := ui.Rect{X: playX - 0.75, Y: waveTop + 2, W: 1.5, H: waveH - 4}
			p.Shadow(needleRect, 1, 0, 0, 8, 1, blue.Alpha(0.55))
			p.FillGradient(needleRect, ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: accentHi.Alpha(0.25), At: 0},
					{Color: ink.Alpha(0.92), At: 0.2},
					{Color: accentHi, At: 0.62},
					{Color: blue.Alpha(0.18), At: 1},
				},
			}, 1)
		}
	})

	dragging := false
	didDrag := false
	hasPrevPos := false
	var prevPos time.Duration
	var lastPressAt time.Time

	ratioAt := func(x float32) float32 {
		b := wave.Bounds()
		if b.W <= 16 {
			return 0
		}
		return clampFloat32((x-8)/(b.W-16), 0, 1)
	}
	wave.OnHover(func(in bool) {
		if !in && !dragging {
			hoverRatio.Set(-1)
		}
	})
	wave.OnPointer(func(ev ui.PointerEvent) {
		dur := au.duration.Peek()
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			vp.Focus()
			if ev.Clicks >= 2 {
				dragging = false
				// Restore the playback position from before the first click of
				// this double-click so double-clicking anywhere cleanly toggles
				// play/pause without jumping the playhead.
				if hasPrevPos && !didDrag && time.Since(lastPressAt) < 500*time.Millisecond {
					au.seekTo(prevPos)
				}
				hasPrevPos = false
				au.togglePlay()
				return
			}
			if dur > 0 {
				dragging = true
				didDrag = false
				prevPos = au.position.Peek()
				hasPrevPos = true
				lastPressAt = time.Now()
				r := ratioAt(ev.X)
				hoverRatio.Set(r)
				au.seekTo(time.Duration(float64(dur) * float64(r)))
			}
		case ui.PointerMove:
			if dur <= 0 {
				return
			}
			r := ratioAt(ev.X)
			hoverRatio.Set(r)
			if dragging {
				didDrag = true
				hasPrevPos = false
				au.seekTo(time.Duration(float64(dur) * float64(r)))
			}
		case ui.PointerRelease:
			if ev.Button == 0 {
				dragging = false
			}
		}
	})

	type waveKey struct {
		pos     time.Duration
		dur     time.Duration
		playing bool
		n       int
		hover   float32
		palette *themePalette
	}
	ui.Watch(func() waveKey {
		return waveKey{au.position.Get(), au.duration.Get(), au.playing.Get(), len(au.peaks.Get()), hoverRatio.Get(), a.theme.sig.Get()}
	}, func(_, _ waveKey) {
		wave.Repaint()
	})
}

func (a *app) audioControlBar(vp ui.Element, au *audioPreview, vpSize ui.Reader[ui.Size]) {
	playLabel := func() string {
		if au.playing.Get() {
			return loc.VideoPause()
		}
		if au.ended.Get() {
			return loc.VideoReplay()
		}
		return loc.VideoPlay()
	}
	muteLabel := func() string {
		if au.muted.Get() || au.volume.Get() <= 0 {
			return loc.VideoUnmute()
		}
		return loc.VideoMute()
	}
	narrow := func() bool {
		w := vpSize.Get().Width
		return w > 0 && w < 460
	}

	ui.Row().Style(fixedRow, s.Width(s.Fill), s.Height(42), s.PaddingX(12), s.Gap(8),
		a.bg(tpPanelBG), s.BorderWidth(1, 0, 0, 0), a.border(tpLine)).Children(func() {
		ui.ButtonBase().KeepFocus().Label(playLabel).Tooltip(playLabel).
			Style(tool, s.Width(28), s.Height(28)).
			OnClick(func() {
				vp.Focus()
				au.togglePlay()
			}).Children(func() {
			ui.Icon(func() *ui.SVG {
				if au.playing.Get() {
					return videoPauseIcon.svg()
				}
				if au.ended.Get() {
					return refreshIcon.svg()
				}
				return videoPlayIcon.svg()
			}).Style(s.Width(16), s.Height(16), s.NoShrink(true))
		})

		ui.Text(func() string { return formatVideoDuration(au.position.Get()) }).
			Style(s.FontSize(12), s.Font("monospace"), s.TextColor(muted), s.NoWrap(true), s.NoShrink(true))

		ui.DynamicOn(func() float64 {
			if dur := au.duration.Get().Seconds(); dur > 0 {
				return dur
			}
			return 0.001
		}, func(maxSec float64) {
			ui.Slider(au.seek, 0, maxSec).Label(loc.VideoSeek()).
				Disabled(func() bool { return au.duration.Get() <= 0 }).
				Style(s.Grow(1), s.MinWidth(60))
		})

		ui.Text(func() string { return formatVideoDuration(au.duration.Get()) }).
			Style(s.FontSize(12), s.Font("monospace"), s.TextColor(muted), s.NoWrap(true), s.NoShrink(true))

		ui.ButtonBase().KeepFocus().Label(muteLabel).Tooltip(muteLabel).
			Style(tool, s.Width(28), s.Height(28)).
			OnClick(func() {
				vp.Focus()
				au.toggleMute()
			}).Children(func() {
			ui.Icon(func() *ui.SVG {
				if au.muted.Get() || au.volume.Get() <= 0 {
					return videoMutedIcon.svg()
				}
				return videoVolumeIcon.svg()
			}).Style(s.Width(16), s.Height(16), s.NoShrink(true))
		})

		ui.Slider(au.volume, 0, 1).Label(loc.VideoVolume()).
			Style(s.Width(68), s.NoShrink(true)).
			Hidden(narrow)

		ui.ButtonBase().KeepFocus().Label(loc.VideoSpeed()).Tooltip(loc.VideoSpeed()).
			Style(action, s.Height(26), s.PaddingX(7), s.NoShrink(true)).
			PopoverMenuButton(func(m *ui.Menu) {
				for _, rate := range audioPlaybackRates {
					r := rate
					m.Item(formatVideoRate(r)).Checked(au.rate.Peek() == r).OnClick(func() {
						au.setRate(r)
						vp.Focus()
					})
				}
			}, ui.PopoverMenuButtonOptions{
				Placement: ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 4},
				Panel:     s.Of(s.MinWidth(96), s.Padding(4), s.Radius(8), s.Shadow(manageMenuShadow(a.platform()))),
				Item:      s.Of(s.Height(26), s.Radius(5), s.FontSize(12)),
				Separator: popupMenuSepStyle,
			}).Children(func() {
			ui.Text(func() string { return formatVideoRate(au.rate.Get()) }).
				Style(s.FontSize(12), s.TextColor(muted), s.NoWrap(true))
		})

		ui.ButtonBase().KeepFocus().Label(loc.VideoLoop()).Tooltip(loc.VideoLoop()).
			Checked(au.loop).
			Style(tool, s.Width(28), s.Height(28),
				s.Checked(s.TextColor(blue), s.Background(s.Palette.SurfaceHover))).
			OnClick(func() {
				vp.Focus()
				au.toggleLoop()
			}).Children(func() {
			icon(videoLoopIcon, 15)
		})
	})
}

func (a *app) audioErrorNotice(d *document, getErr func() error) {
	ui.Column().Label(loc.AudioPlaybackFailed()).Style(fill, s.Height(0), s.Padding(32),
		s.Justify(s.Center), s.Align(s.Center), s.Gap(12)).Children(func() {
		icon(confirmWarningIcon, 44).Style(s.TextColor(func() s.Color { return a.theme.sig.Get().amber }))
		ui.Text(loc.AudioPlaybackFailed()).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextAlign(s.Center), s.TextColor(ink))
		ui.Text(func() string {
			err := getErr()
			if err == nil {
				return ""
			}
			if isUnsupportedAudioErr(err) {
				return loc.AudioUnsupportedFormat()
			}
			return err.Error()
		}).Style(s.FontSize(12), s.LineHeight(1.5), s.TextAlign(s.Center), s.MaxWidth(520), s.TextColor(muted))
		ui.Row().Style(fixedRow, s.Gap(8), s.PaddingTop(4)).Children(func() {
			ui.PrimaryButton(loc.VideoRetry()).Style(s.Height(30), s.PaddingX(16), s.Radius(4)).
				OnClick(func() {
					if d != nil && d.audio != nil {
						d.audio.reload(a)
					}
				})
			if a.canReopenEditorWith(d) {
				ui.Button(loc.FilesOpenWith()).Style(s.Height(30), s.PaddingX(14), s.Radius(4)).
					OnClick(func() { a.pickEditorForTab(d) })
			}
		})
	})
}
