package app

import (
	"errors"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"mte/internal/loc"
)

func (a *app) videoPreviewPage(d *document) {
	if d == nil || d.video == nil {
		return
	}
	v := d.video
	c := ui.Current()

	vp := ui.Column().TabStop(false).FocusRing(false).Label(d.title()).Style(
		fill, s.Height(0), s.Background(canvas), s.Overflow(s.Clip),
	)
	v.el = vp
	ui.OnCleanup(func() {
		if v.el == vp {
			v.el = ui.Element{}
		}
		// Pause playback when switching away from this tab so audio does not
		// continue playing unseen from a background tab.
		if p := v.player.Peek(); p != nil && p.Playing() {
			p.Pause()
		}
	})

	if !v.opened && !v.closed {
		c.Post(func() { v.ensureOpen(a) })
	}

	vpSize := vp.Size()

	vp.OnKey(func(k ui.KeyEvent) bool {
		if v.player.Peek() == nil {
			return false
		}
		noMods := k.Mods == 0
		shiftOnly := k.Mods == ui.Shift
		switch k.Key {
		case ui.KeySpace, ui.KeyK:
			if noMods {
				v.togglePlay()
				return true
			}
		case ui.KeyLeft:
			if noMods {
				v.stepSeek(-5 * time.Second)
				return true
			}
			if shiftOnly {
				v.stepSeek(-1 * time.Second)
				return true
			}
		case ui.KeyRight:
			if noMods {
				v.stepSeek(5 * time.Second)
				return true
			}
			if shiftOnly {
				v.stepSeek(1 * time.Second)
				return true
			}
		case ui.KeyHome, ui.Key0:
			if noMods {
				v.seekTo(0)
				return true
			}
		case ui.KeyM:
			if noMods {
				v.toggleMute()
				return true
			}
		case ui.KeyL:
			if noMods {
				v.toggleLoop()
				return true
			}
		case ui.KeyUp:
			if noMods {
				v.adjustVolume(0.1)
				return true
			}
		case ui.KeyDown:
			if noMods {
				v.adjustVolume(-0.1)
				return true
			}
		}
		return false
	})

	vp.Children(func() {
		ui.DynamicOn(v.player.Get, func(p *ui.VideoPlayer) {
			if p == nil {
				ui.Show(func() bool { return v.openErr.Get() != nil }, func() {
					a.videoErrorNotice(d, v.openErr.Get)
				}, func() {
					ui.Column().Style(fill, s.Height(0), s.Padding(24), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
						hint(loc.VideoLoading())
					})
				})
				return
			}

			// Sync seek slider with playback position and seek player on user drag.
			ui.Watch(func() float64 { return p.Position().Seconds() }, func(sec, _ float64) {
				v.lastSeek = sec
				v.seek.Set(sec)
			})
			ui.Watch(v.seek.Get, func(sec, _ float64) {
				if sec == v.lastSeek {
					return
				}
				v.lastSeek = sec
				p.Seek(time.Duration(sec * float64(time.Second)))
			})

			// Sync volume slider drags to the active player and mute state.
			lastVol := v.volume.Peek()
			ui.Watch(v.volume.Get, func(vol, _ float64) {
				if vol == lastVol {
					return
				}
				lastVol = vol
				p.SetVolume(vol)
				if vol > 0 {
					v.lastVolume = vol
					if v.muted.Peek() {
						v.muted.Set(false)
						p.SetMuted(false)
					}
				} else if !v.muted.Peek() {
					v.muted.Set(true)
					p.SetMuted(true)
				}
			})

			stage := ui.Box().Style(fill, s.Height(0), s.Padding(12, 16, 12, 16), s.Align(s.Center), s.Justify(s.Center))
			stage.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress && ev.Button == 0 {
					vp.Focus()
					if ui.Untrack(p.Err) == nil {
						v.togglePlay()
					}
				}
			})
			stage.Children(func() {
				ui.Video(p).Fit(ui.Contain).Label(d.title()).Style(s.Width(s.Fill), s.Height(s.Fill)).
					Hidden(func() bool { return p.Err() != nil })

				ui.Show(func() bool {
					return p.Err() == nil && (!p.Ready() || p.Buffering())
				}, func() {
					ui.Row().Style(s.Position(s.Absolute), fixedRow, s.Gap(8), s.Padding(8, 14), s.Radius(6),
						a.bg(tpPanelBG), s.BorderWidth(1), a.border(tpLine)).Children(func() {
						ui.Text(func() string {
							if p.Buffering() {
								return loc.VideoBuffering()
							}
							return loc.VideoLoading()
						}).Style(s.FontSize(12), s.TextColor(muted))
					})
				})

				ui.Show(func() bool { return p.Err() != nil }, func() {
					a.videoErrorNotice(d, p.Err)
				})
			})

			ui.Show(func() bool { return p.Err() == nil }, func() {
				a.videoControlBar(vp, v, p, vpSize)
			})
		})
	})
}

func (a *app) videoControlBar(vp ui.Element, v *videoPreview, p *ui.VideoPlayer, vpSize ui.Reader[ui.Size]) {
	playLabel := func() string {
		if p.IsPlaying() {
			return loc.VideoPause()
		}
		if p.Ended() {
			return loc.VideoReplay()
		}
		return loc.VideoPlay()
	}
	muteLabel := func() string {
		if v.muted.Get() || v.volume.Get() <= 0 {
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
				v.togglePlay()
			}).Children(func() {
			ui.Icon(func() *ui.SVG {
				if p.IsPlaying() {
					return videoPauseIcon.svg()
				}
				if p.Ended() {
					return refreshIcon.svg()
				}
				return videoPlayIcon.svg()
			}).Style(s.Width(16), s.Height(16), s.NoShrink(true))
		})

		ui.Text(func() string { return formatVideoDuration(p.Position()) }).
			Style(s.FontSize(12), s.Font("monospace"), s.TextColor(muted), s.NoWrap(true), s.NoShrink(true))

		ui.DynamicOn(func() float64 {
			if dur := p.Duration().Seconds(); dur > 0 {
				return dur
			}
			return 0.001
		}, func(maxSec float64) {
			ui.Slider(v.seek, 0, maxSec).Label(loc.VideoSeek()).
				Disabled(func() bool { return p.Duration() <= 0 }).
				Style(s.Grow(1), s.MinWidth(60))
		})

		ui.Text(func() string { return formatVideoDuration(p.Duration()) }).
			Style(s.FontSize(12), s.Font("monospace"), s.TextColor(muted), s.NoWrap(true), s.NoShrink(true))

		ui.ButtonBase().KeepFocus().Label(muteLabel).Tooltip(muteLabel).
			Style(tool, s.Width(28), s.Height(28)).
			OnClick(func() {
				vp.Focus()
				v.toggleMute()
			}).Children(func() {
			ui.Icon(func() *ui.SVG {
				if v.muted.Get() || v.volume.Get() <= 0 {
					return videoMutedIcon.svg()
				}
				return videoVolumeIcon.svg()
			}).Style(s.Width(16), s.Height(16), s.NoShrink(true))
		})

		ui.Slider(v.volume, 0, 1).Label(loc.VideoVolume()).
			Style(s.Width(68), s.NoShrink(true)).
			Hidden(narrow)

		ui.ButtonBase().KeepFocus().Label(loc.VideoSpeed()).Tooltip(loc.VideoSpeed()).
			Style(action, s.Height(26), s.PaddingX(7), s.NoShrink(true)).
			PopoverMenuButton(func(m *ui.Menu) {
				for _, rate := range videoPlaybackRates {
					r := rate
					m.Item(formatVideoRate(r)).Checked(v.rate.Peek() == r).OnClick(func() {
						v.setRate(r)
						vp.Focus()
					})
				}
			}, ui.PopoverMenuButtonOptions{
				Placement: ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 4},
				Panel:     s.Of(s.MinWidth(96), s.Padding(4), s.Radius(8), s.Shadow(manageMenuShadow(a.platform()))),
				Item:      s.Of(s.Height(26), s.Radius(5), s.FontSize(12)),
				Separator: popupMenuSepStyle,
			}).Children(func() {
			ui.Text(func() string { return formatVideoRate(v.rate.Get()) }).
				Style(s.FontSize(12), s.TextColor(muted), s.NoWrap(true))
		})

		ui.ButtonBase().KeepFocus().Label(loc.VideoLoop()).Tooltip(loc.VideoLoop()).
			Checked(v.loop).
			Style(tool, s.Width(28), s.Height(28),
				s.Checked(s.TextColor(blue), s.Background(s.Palette.SurfaceHover))).
			OnClick(func() {
				vp.Focus()
				v.toggleLoop()
			}).Children(func() {
			icon(videoLoopIcon, 15)
		})
	})
}

func (a *app) videoErrorNotice(d *document, getErr func() error) {
	ui.Column().Label(loc.VideoPlaybackFailed()).Style(fill, s.Height(0), s.Padding(32),
		s.Justify(s.Center), s.Align(s.Center), s.Gap(12)).Children(func() {
		icon(confirmWarningIcon, 44).Style(s.TextColor(func() s.Color { return a.theme.sig.Get().amber }))
		ui.Text(loc.VideoPlaybackFailed()).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.TextAlign(s.Center), s.TextColor(ink))
		ui.Text(func() string {
			err := getErr()
			if err == nil {
				return ""
			}
			if errors.Is(err, video.ErrUnsupported) {
				return loc.VideoUnsupportedSystem()
			}
			return err.Error()
		}).Style(s.FontSize(12), s.LineHeight(1.5), s.TextAlign(s.Center), s.MaxWidth(520), s.TextColor(muted))
		ui.Row().Style(fixedRow, s.Gap(8), s.PaddingTop(4)).Children(func() {
			ui.PrimaryButton(loc.VideoRetry()).Style(s.Height(30), s.PaddingX(16), s.Radius(4)).
				OnClick(func() {
					if d != nil && d.video != nil {
						d.video.reload(a)
					}
				})
			if a.canReopenEditorWith(d) {
				ui.Button(loc.FilesOpenWith()).Style(s.Height(30), s.PaddingX(14), s.Radius(4)).
					OnClick(func() { a.pickEditorForTab(d) })
			}
		})
	})
}
