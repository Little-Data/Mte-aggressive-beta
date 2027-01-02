package app

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/hexdoc"
	"mte/internal/loc"
)

var hexSelectedControlStyle = s.Checked(
	s.Background(blue),
	s.BorderColor(blue),
	s.TextColor(s.Palette.AccentText),
)

func hexColorSchemeLabel(scheme hexdoc.ColorScheme) string {
	switch scheme {
	case hexdoc.ColorSchemeDimZeros:
		return loc.HexColorSchemeDimZeros()
	case hexdoc.ColorSchemeRainbow:
		return loc.HexColorSchemeRainbow()
	case hexdoc.ColorSchemeGradient:
		return loc.HexColorSchemeGradient()
	case hexdoc.ColorSchemeNone:
		return loc.HexColorSchemeNone()
	default:
		return loc.HexColorSchemeCategories()
	}
}

// --- Hex Editor Pane ---

type hexEditorPane struct{}

func (hexEditorPane) ID() editorID { return editorHex }

func (hexEditorPane) Mount(a *app, g *editorGroup, d *document) {
	if d == nil || d.hexModel == nil {
		return
	}
	a.breadcrumbs(g, documentView{doc: d, kind: editorHex, rendered: true})
	a.hexEditorPage(g, d)
}

func (hexEditorPane) RenderActions(a *app, _ *editorGroup, d *document, _ func(float32) bool) {
	if d == nil || d.hex == nil {
		return
	}
	st := d.hex
	iconButton(searchIcon, loc.CmdFind(), st.openFind)
	iconButton(headingIcon, loc.HexGoToOffset(), st.openGoToOffset)

	// Byte color scheme & display options popover.
	ui.ButtonBase().Label(loc.HexColorScheme()).Tooltip(loc.HexColorScheme()).KeepFocus().
		Checked(func() bool { return st.colorScheme.Get() != hexdoc.ColorSchemeNone }).
		Style(tool, s.BorderWidth(1), s.BorderColor(s.Transparent), hexSelectedControlStyle).
		PopoverMenuButton(func(m *ui.Menu) {
			cur := st.colorScheme.Peek()
			for _, scheme := range []hexdoc.ColorScheme{
				hexdoc.ColorSchemeCategories,
				hexdoc.ColorSchemeDimZeros,
				hexdoc.ColorSchemeRainbow,
				hexdoc.ColorSchemeGradient,
				hexdoc.ColorSchemeNone,
			} {
				scheme := scheme
				m.Item(hexColorSchemeLabel(scheme)).Checked(cur == scheme).OnClick(func() {
					st.setColorScheme(scheme)
				})
			}
			m.Separator()
			m.Item(loc.HexDecodedTextToggle()).Checked(st.showDecodedText.Peek()).OnClick(st.toggleDecodedText)
			m.Item(loc.HexRenderControlChars()).Checked(st.renderControlChars.Peek()).OnClick(st.toggleRenderControlChars)
		}, ui.PopoverMenuButtonOptions{
			Placement: ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4},
			Panel:     s.Of(s.MinWidth(188), s.Padding(4), s.Radius(8), s.Shadow(manageMenuShadow(a.platform()))),
			Item:      s.Of(s.Height(26), s.Radius(5), s.FontSize(12)),
			Separator: popupMenuSepStyle,
		}).Children(func() {
		icon(previewIcon, 16)
	})

	// Toggle Data Inspector side panel.
	ui.ButtonBase().Label(loc.HexInspectorToggle()).Tooltip(loc.HexInspectorToggle()).KeepFocus().
		Checked(st.showInspector).
		Style(tool, s.BorderWidth(1), s.BorderColor(s.Transparent), hexSelectedControlStyle).
		OnClick(st.toggleInspector).Children(func() {
		icon(layoutRightOnIcon, 16)
	})

	// Quick switch back to Text Editor (matching VS Code's Open Active File in Text Editor button).
	if a.canReopenEditorWith(d) {
		iconButton(codeIcon, loc.EditorOpenWithText(), func() {
			a.reopenTabWithEditor(d, editorText, false)
		})
	}
}

func (hexEditorPane) RenderStatus(a *app, d *document) {
	if d == nil || d.hexModel == nil || d.hex == nil {
		return
	}
	st := d.hex
	ui.Text(func() string {
		d.hexModel.version.Get()
		return formatSize64(d.hexModel.size())
	}).Style(s.NoWrap(true))

	button := func(label string, run func()) ui.Element {
		return ui.ButtonBase().Style(a.themeStyle(tpStatusAction)).
			Label(label).Tooltip(label).KeepFocus().OnClick(run)
	}

	button(loc.HexGoToOffset(), st.openGoToOffset).Children(func() {
		ui.Text(func() string { return a.hexStatusText(d) }).Style(s.NoWrap(true))
	})

	ui.Show(func() bool {
		st.rev.Get()
		return st.hoverActive
	}, func() {
		ui.Text(func() string {
			st.rev.Get()
			if !st.hoverActive {
				return ""
			}
			return loc.HexHoverOffset(hexdoc.FormatOffset(st.hoverOffset, st.offsetDigits()), strconv.FormatInt(st.hoverOffset, 10))
		}).Style(s.NoWrap(true), s.TextColor(muted))
	})

	ui.Box().Style(flex)
	ui.Text(loc.Saving()).Hidden(func() bool { return !d.hexModel.saving.Get() })

	ui.Row().Style(fixedRow, s.Height(s.Fill)).Children(func() {
		button(loc.HexModeToggleTooltip(), st.toggleInsertMode).Children(func() {
			ui.Text(func() string {
				if st.insertMode.Get() {
					return loc.HexModeInsert()
				}
				return loc.HexModeOverwrite()
			}).Style(s.NoWrap(true))
		})
		ui.ButtonBase().Style(a.themeStyle(tpStatusAction)).
			Label(loc.HexDecodedEncoding()).Tooltip(loc.HexDecodedEncoding()).KeepFocus().
			PopoverMenuButton(func(m *ui.Menu) {
				cur := st.decodedEncoding.Peek()
				for _, enc := range hexdoc.DecodedEncodings {
					enc := enc
					m.Item(enc.Label()).Checked(cur == enc).OnClick(func() {
						st.setDecodedEncoding(enc)
					})
				}
			}, ui.PopoverMenuButtonOptions{
				Placement: ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 4},
				Panel:     s.Of(s.MinWidth(148), s.Padding(4), s.Radius(8), s.Shadow(manageMenuShadow(a.platform()))),
				Item:      s.Of(s.Height(26), s.Radius(5), s.FontSize(12)),
			}).Children(func() {
			ui.Text(func() string { return st.decodedEncoding.Get().Label() }).Style(s.NoWrap(true))
		})
		ui.ButtonBase().Style(a.themeStyle(tpStatusAction)).
			Label(loc.HexBytesPerGroupSelect()).Tooltip(loc.HexBytesPerGroupSelect()).KeepFocus().
			PopoverMenuButton(func(m *ui.Menu) {
				cur := st.bytesPerGroup.Peek()
				for _, n := range []int{1, 2, 4, 8, 16} {
					n := n
					m.Item(loc.HexBytesPerGroup(strconv.Itoa(n))).Checked(cur == n).OnClick(func() {
						st.setBytesPerGroup(n)
					})
				}
			}, ui.PopoverMenuButtonOptions{
				Placement: ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 4},
				Panel:     s.Of(s.MinWidth(132), s.Padding(4), s.Radius(8), s.Shadow(manageMenuShadow(a.platform()))),
				Item:      s.Of(s.Height(26), s.Radius(5), s.FontSize(12)),
			}).Children(func() {
			ui.Text(func() string {
				return loc.HexBytesPerGroup(strconv.Itoa(st.bytesPerGroup.Get()))
			}).Style(s.NoWrap(true))
		})
		ui.ButtonBase().Style(a.themeStyle(tpStatusAction)).
			Label(loc.HexBytesPerRowSelect()).Tooltip(loc.HexBytesPerRowSelect()).KeepFocus().
			PopoverMenuButton(func(m *ui.Menu) {
				cur := st.bytesPerRow.Peek()
				for _, n := range []int{8, 16, 24, 32} {
					n := n
					m.Item(loc.HexBytesPerRow(strconv.Itoa(n))).Checked(cur == n).OnClick(func() {
						st.setBytesPerRow(n)
					})
				}
			}, ui.PopoverMenuButtonOptions{
				Placement: ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 4},
				Panel:     s.Of(s.MinWidth(132), s.Padding(4), s.Radius(8), s.Shadow(manageMenuShadow(a.platform()))),
				Item:      s.Of(s.Height(26), s.Radius(5), s.FontSize(12)),
			}).Children(func() {
			ui.Text(func() string {
				return loc.HexBytesPerRow(strconv.Itoa(st.bytesPerRow.Get()))
			}).Style(s.NoWrap(true))
		})
	})

	ui.Text(loc.EditorHexName()).Style(s.NoWrap(true))
}

func (hexEditorPane) Focus(g *editorGroup, d *document) {
	if d != nil && d.hex != nil && d.hex.focus() {
		return
	}
	g.body.Focus()
}

func (hexEditorPane) Clone(_ *app, source *document) *document {
	if source == nil || source.hexModel == nil {
		return source
	}
	source.hexModel.retain()
	view := *source
	view.preview = ui.NewSignal(false)
	view.pinned = ui.NewSignal(false)
	view.editorKind = ui.NewSignal(editorHex)
	view.rendered = ui.NewSignal(false)
	if source.hex != nil {
		view.hex = source.hex.cloneFor(&view)
	} else {
		view.hex = newHexEditorState(&view, source.hexModel)
	}
	return &view
}

func (hexEditorPane) AllowSplit(_ *document) bool { return true }

// --- Hex Editor Page View ---

func (a *app) hexEditorPage(g *editorGroup, d *document) {
	if d == nil || d.hexModel == nil {
		return
	}
	if d.hex == nil {
		d.hex = newHexEditorState(d, d.hexModel)
	}
	st := d.hex
	st.appRef = a
	c := ui.Current()
	st.ctx = c

	ui.OnCleanup(func() {
		st.dispose()
		st.ctx = nil
	})

	// Apply and reactively follow hexeditor.* settings.
	type hexPrefSnap struct {
		colWidth   string
		groupSize  string
		decoded    string
		decodedEnc string
		renderCtrl string
		copyType   string
		endian     string
		editMode   string
		inspector  string
		colorStyle string
	}
	readHexPrefs := func() hexPrefSnap {
		if a.prefs == nil {
			return hexPrefSnap{}
		}
		return hexPrefSnap{
			colWidth:   a.prefs.get(hexColumnWidth, workspaceScope),
			groupSize:  a.prefs.get(hexBytesPerGroup, workspaceScope),
			decoded:    a.prefs.get(hexShowDecodedText, workspaceScope),
			decodedEnc: a.prefs.get(hexDecodedEncoding, workspaceScope),
			renderCtrl: a.prefs.get(hexRenderControlChars, workspaceScope),
			copyType:   a.prefs.get(hexCopyType, workspaceScope),
			endian:     a.prefs.get(hexDefaultEndianness, workspaceScope),
			editMode:   a.prefs.get(hexDefaultEditMode, workspaceScope),
			inspector:  a.prefs.get(hexShowInspector, workspaceScope),
			colorStyle: a.prefs.get(hexColorSchemePref, workspaceScope),
		}
	}
	ui.Watch(readHexPrefs, func(cur, prev hexPrefSnap) {
		if cur.colWidth != prev.colWidth {
			if n, err := strconv.Atoi(cur.colWidth); err == nil {
				st.setBytesPerRow(n)
			}
		}
		if cur.groupSize != prev.groupSize {
			if n, err := strconv.Atoi(cur.groupSize); err == nil {
				st.setBytesPerGroup(n)
			}
		}
		if cur.decoded != prev.decoded {
			st.showDecodedText.Set(cur.decoded != "false")
			st.clampCursor()
			st.clampScroll()
			st.bump()
		}
		if cur.decodedEnc != prev.decodedEnc {
			st.setDecodedEncoding(hexdoc.NormalizeDecodedEncoding(cur.decodedEnc))
		}
		if cur.renderCtrl != prev.renderCtrl {
			st.renderControlChars.Set(cur.renderCtrl == "true")
			st.bump()
		}
		if cur.copyType != prev.copyType {
			st.defaultCopyType.Set(hexdoc.NormalizeCopyFormat(cur.copyType))
		}
		if cur.endian != prev.endian {
			st.bigEndian.Set(cur.endian == "big")
			st.bump()
		}
		if cur.editMode != prev.editMode {
			st.insertMode.Set(cur.editMode == "insert")
			st.clampCursor()
			st.bump()
		}
		if cur.inspector != prev.inspector {
			st.showInspector.Set(cur.inspector != "false")
		}
		if cur.colorStyle != prev.colorStyle {
			st.setColorScheme(hexdoc.NormalizeColorScheme(cur.colorStyle))
		}
	})

	resolveFontSize := func() float32 {
		raw := a.prefs.get(fontSize, workspaceScope)
		sz, err := strconv.Atoi(raw)
		if err != nil || sz <= 0 {
			return hexDefaultFontSize
		}
		return float32(sz)
	}
	ui.Watch(resolveFontSize, func(sz, _ float32) {
		st.setFontSize(sz)
	})

	ui.Watch(d.hexModel.version.Get, func(_, _ uint64) {
		st.clampCursor()
		st.clampScroll()
		st.bump()
	})

	ui.Watch(a.theme.sig.Get, func(_, _ *themePalette) {
		if st.gridEl.Valid() {
			st.gridEl.Repaint()
		}
	})

	// Reactive streaming search trigger whenever find options or query change.
	type hexFindRequest struct {
		open                          bool
		query                         string
		hexMode, caseSensitive, regex bool
	}
	readFindRequest := func() hexFindRequest {
		return hexFindRequest{
			open:          st.findOpen.Get(),
			query:         st.findQuery.Get(),
			hexMode:       st.findModeHex.Get(),
			caseSensitive: st.findCase.Get(),
			regex:         st.findRegex.Get(),
		}
	}
	ui.Watch(readFindRequest, func(cur, _ hexFindRequest) {
		if !cur.open {
			return
		}
		st.runSearch(c, true)
	})

	ui.Watch(st.showDecodedText.Get, func(show, _ bool) {
		if !show && st.pane == hexPaneASCII {
			st.pane = hexPaneHex
		}
		st.clampScroll()
		st.bump()
	})

	ui.Row().Style(fill, s.Height(0), s.Overflow(s.Clip), a.innerCanvasBG()).Children(func() {
		// Left/Main hex canvas area with floating Find & Replace, Go-to-Offset, and Fill bars.
		ui.Box().Style(flex, s.Width(0), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
			client := &hexGridClient{st: st, c: c}
			grid := ui.Box().
				Label(loc.EditorHexName()).
				Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).
				TextClient(client).
				OnFocus(func(in bool) {
					st.focused = in
					st.bump()
				}).
				OnHover(func(in bool) {
					if !in && (st.hoverVScroll || st.hoverHScroll || st.hoverActive) {
						st.hoverVScroll, st.hoverHScroll, st.hoverActive = false, false, false
						st.bump()
					}
				}).
				OnScroll(func(ev ui.ScrollEvent) bool {
					dx, dy := ev.Distance()
					if c.Modifiers()&ui.Shift != 0 && dx == 0 {
						dx, dy = dy, 0
					}
					if dx == 0 && dy == 0 {
						return false
					}
					rowDelta := float64(dy) / float64(max(float32(16), st.rowH))
					return st.setScroll(st.scrollX+dx, st.scrollRow+rowDelta)
				}).
				OnPointer(func(ev ui.PointerEvent) {
					a.selectGroup(g)
					st.handlePointer(ev, c.Theme())
				}).
				OnMenuPress(func(at ui.Point) {
					a.selectGroup(g)
					st.prepareContextMenu(at, c.Theme())
				}).
				ContextMenu(func(m *ui.Menu) {
					st.buildContextMenu(a, c, m)
				}).
				OnKey(func(k ui.KeyEvent) bool {
					return st.handleKey(c, k)
				}).
				Draw(func(p *ui.Painter, r ui.Rect) {
					st.draw(p, r)
				})
			st.gridEl = grid
			a.bindEditorFileDrop(grid, g, d)

			ui.Effect(func() {
				st.rev.Get()
				st.bytesPerRow.Get()
				st.bytesPerGroup.Get()
				st.showDecodedText.Get()
				st.decodedEncoding.Get()
				st.renderControlChars.Get()
				st.offsetDecimal.Get()
				st.colorScheme.Get()
				st.insertMode.Get()
				if grid.Valid() {
					grid.Repaint()
				}
			})

			// Top-left corner gear button opening quick view settings popover (matching VS Code).
			ui.ButtonBase().
				Label(loc.HexQuickSettings()).
				Tooltip(loc.HexQuickSettings()).
				KeepFocus().
				Checked(st.settingsOpen).
				Style(
					action,
					s.Position(s.Absolute),
					s.Left(s.Length(3)),
					s.Top(s.Length(2)),
					s.Width(22),
					s.Height(22),
					s.TextColor(muted),
					s.BorderWidth(1),
					s.BorderColor(s.Transparent),
					hexSelectedControlStyle,
				).
				OnClick(st.toggleQuickSettings).
				Children(func() {
					icon(gearIcon, 14)
				})

			// Floating Quick View Settings Popover (top-left, below header).
			ui.Show(st.settingsOpen.Get, func() {
				a.hexQuickSettingsPanel(st)
			})

			// Floating Find & Replace Bar (top-right).
			ui.Show(st.findOpen.Get, func() {
				a.hexFindBar(st)
			})

			// Floating Go-to-Offset Bar (top-right).
			ui.Show(st.gotoOpen.Get, func() {
				a.hexGoToBar(st)
			})

			// Floating Select-Between-Offsets Bar (top-right).
			ui.Show(st.selectOpen.Get, func() {
				a.hexSelectBetweenBar(st)
			})

			// Floating Fill-Selection Bar (top-right).
			ui.Show(st.fillOpen.Get, func() {
				a.hexFillBar(st)
			})
		})

		// Collapsible Data Inspector side panel.
		ui.Show(st.showInspector.Get, func() {
			a.hexInspectorPanel(st, c)
		})
	})

	if a.tabs.active.Peek() == g {
		st.focus()
	}
}

func (a *app) hexQuickSettingsPanel(st *hexEditorState) {
	encSig := ui.NewSignal(string(st.decodedEncoding.Peek()))
	ui.Watch(encSig.Get, func(v, _ string) {
		st.setDecodedEncoding(hexdoc.NormalizeDecodedEncoding(v))
	})
	ui.Watch(st.decodedEncoding.Get, func(v, _ hexdoc.DecodedEncoding) {
		if encSig.Peek() != string(v) {
			encSig.Set(string(v))
		}
	})

	groupSig := ui.NewSignal(strconv.Itoa(st.bpg()))
	ui.Watch(groupSig.Get, func(v, _ string) {
		if n, err := strconv.Atoi(v); err == nil {
			st.setBytesPerGroup(n)
		}
	})
	ui.Watch(st.bytesPerGroup.Get, func(v, _ int) {
		sVal := strconv.Itoa(v)
		if groupSig.Peek() != sVal {
			groupSig.Set(sVal)
		}
	})

	colorSig := ui.NewSignal(string(st.colorScheme.Peek()))
	ui.Watch(colorSig.Get, func(v, _ string) {
		st.setColorScheme(hexdoc.NormalizeColorScheme(v))
	})
	ui.Watch(st.colorScheme.Get, func(v, _ hexdoc.ColorScheme) {
		if colorSig.Peek() != string(v) {
			colorSig.Set(string(v))
		}
	})

	encOptions := make([]string, len(hexdoc.DecodedEncodings))
	for i, enc := range hexdoc.DecodedEncodings {
		encOptions[i] = string(enc)
	}
	groupOptions := []string{"1", "2", "4", "8", "16"}
	colorOptions := []string{
		string(hexdoc.ColorSchemeNone),
		string(hexdoc.ColorSchemeDimZeros),
		string(hexdoc.ColorSchemeCategories),
		string(hexdoc.ColorSchemeRainbow),
		string(hexdoc.ColorSchemeGradient),
	}

	const (
		labelColW   = float32(152)
		controlColW = float32(168)
	)
	settingRow := func(label string, control func()) {
		ui.Row().Style(fixedRow, s.Width(s.Fill), s.Height(30), s.Gap(10)).Children(func() {
			ui.Text(label).Style(single, s.Width(labelColW), s.FontSize(12.5), s.TextColor(ink))
			ui.Row().Style(fixedRow, s.Width(controlColW), s.Justify(s.Center)).Children(control)
		})
	}

	ui.Column().Label(loc.HexQuickSettings()).Style(
		s.Position(s.Absolute),
		s.Top(s.Length(st.headerH+2)),
		s.Left(s.Length(4)),
		s.Width(374),
		s.MaxWidth(s.Percent(94)),
		s.Padding(10, 12),
		s.Gap(6),
		s.Radius(6),
		s.BorderWidth(1),
		s.BorderColor(pickBorder),
		a.bg(tpPanelBG),
		s.TextColor(ink),
		s.FontSize(13),
		s.Shadow(s.BoxShadow{Y: 4, Blur: 14, Color: s.RGBA(0, 0, 0, .28)}),
	).MaterialFunc(a.overlayGlassMaterial).OnKey(func(k ui.KeyEvent) bool {
		if k.Key == ui.KeyEscape && k.Mods == 0 {
			st.closeQuickSettings()
			return true
		}
		return false
	}).Children(func() {
		// Row 1: Show Decoded Text + top-right close button.
		ui.Row().Style(fixedRow, s.Width(s.Fill), s.Height(30), s.Gap(10)).Children(func() {
			ui.Text(loc.HexSettingShowDecodedText()).Style(single, s.Width(labelColW), s.FontSize(12.5), s.TextColor(ink))
			ui.Row().Style(fixedRow, s.Width(controlColW), s.Justify(s.Center)).Children(func() {
				ui.Checkbox(st.showDecodedText, "").Label(loc.HexSettingShowDecodedText())
			})
			ui.Box().Style(flex)
			iconButton(closeIcon, loc.Close(), st.closeQuickSettings).Style(findButtonStyle)
		})

		// Row 2: Decoded text encoding.
		settingRow(loc.HexSettingDecodedEncoding(), func() {
			a.settingsSelect(encSig, encOptions, func(v string) string {
				return hexdoc.NormalizeDecodedEncoding(v).Label()
			}, settingsSelectConfig{matchWidth: true}).
				Label(loc.HexSettingDecodedEncoding()).
				Style(s.Width(s.Fill), s.Height(26))
		})

		// Row 3: Bytes per row (free integer input 1–512).
		settingRow(loc.HexSettingColumnWidth(), func() {
			ui.Row().Style(
				searchFieldStyle, s.Width(s.Fill), s.Height(26),
				s.When(st.settingsBPRError, s.BorderColor(red), s.FocusWithin(s.BorderColor(red))),
			).Children(func() {
				in := ui.TextInputBase(st.settingsBPRDraft).
					OnSubmit(func() { st.commitQuickSettingsBPR() })
				in.Label(loc.HexSettingColumnWidth()).
					Style(flex, s.Width(0), s.PaddingX(8), s.FontSize(12.5), s.Font("monospace")).
					OnFocus(func(inFocus bool) {
						if !inFocus {
							st.commitQuickSettingsBPR()
						}
					})
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						st.closeQuickSettings()
						return true
					}
					return false
				})
			})
		})

		// Row 4: Bytes per group.
		settingRow(loc.HexSettingBytesPerGroup(), func() {
			a.settingsSelect(groupSig, groupOptions, nil, settingsSelectConfig{matchWidth: true}).
				Label(loc.HexSettingBytesPerGroup()).
				Style(s.Width(s.Fill), s.Height(26))
		})

		// Row 5: Byte colors.
		settingRow(loc.HexSettingColorScheme(), func() {
			a.settingsSelect(colorSig, colorOptions, func(v string) string {
				return hexColorSchemeLabel(hexdoc.NormalizeColorScheme(v))
			}, settingsSelectConfig{matchWidth: true}).
				Label(loc.HexSettingColorScheme()).
				Style(s.Width(s.Fill), s.Height(26))
		})

		// Row 6: Render control characters.
		settingRow(loc.HexSettingRenderControlChars(), func() {
			ui.Checkbox(st.renderControlChars, "").Label(loc.HexSettingRenderControlChars())
		})
	})
}

func (a *app) hexFindBar(st *hexEditorState) {
	hasMatches := func() bool {
		st.rev.Get()
		return len(st.findMatches) > 0
	}
	noMatches := func() bool {
		return !hasMatches()
	}
	ui.Row().Label(loc.FindInFile()).Style(
		s.Position(s.Absolute),
		s.Top(s.Length(4)),
		s.Right(s.Length(14)),
		s.Width(480),
		s.MaxWidth(s.Percent(92)),
		s.Padding(4, 6),
		s.Gap(4),
		s.Align(s.Stretch),
		s.Radius(5),
		s.BorderWidth(1),
		s.BorderColor(pickBorder),
		a.bg(tpPanelBG),
		s.TextColor(ink),
		s.FontSize(13),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(0, 0, 0, .23)}),
	).MaterialFunc(a.overlayGlassMaterial).Children(func() {
		// Left chevron toggle for Replace row (matching text editor FindBar).
		ui.ButtonBase().
			Label(loc.SearchToggleReplace()).
			Tooltip(loc.SearchToggleReplace()).
			KeepFocus().
			Expanded(st.findReplacing).
			Style(action, s.Width(18)).
			OnClick(func() {
				next := !st.findReplacing.Peek()
				st.findReplacing.Set(next)
				if next && st.replaceInput != nil && st.replaceInput.Valid() {
					st.replaceInput.Focus()
				} else if st.findInput != nil && st.findInput.Valid() {
					st.findInput.Focus()
				}
			}).
			Children(func() {
				icon(rightIcon, 16).Style(s.When(st.findReplacing, s.Rotate(90)))
			})

		ui.Column().Style(flex, s.Width(0), s.Gap(4)).Children(func() {
			// Row 1: Find controls.
			ui.Row().Style(fixedRow, s.Width(s.Fill), s.Gap(4)).Children(func() {
				// Hex / Text search mode toggle button.
				ui.ButtonBase().
					Label(loc.HexFindModeToggle()).
					Tooltip(loc.HexFindModeToggle()).
					KeepFocus().
					Checked(st.findModeHex).
					Style(
						s.Height(22), s.PaddingX(6), s.Radius(3),
						s.BorderWidth(1), s.BorderColor(s.Palette.Border),
						s.FontSize(11), s.FontWeight(s.Semibold),
						hexSelectedControlStyle,
					).
					OnClick(func() {
						st.findModeHex.Set(!st.findModeHex.Peek())
						st.findReplaceInvalid.Set(false)
						if st.findInput != nil && st.findInput.Valid() {
							st.findInput.Focus()
						}
					}).
					Children(func() {
						ui.Text(func() string {
							if st.findModeHex.Get() {
								return loc.HexFindModeHex()
							}
							return loc.HexFindModeText()
						}).Style(s.NoWrap(true))
					})

				// Query input + text options (Aa / .*) when in Text mode.
				ui.Row().Style(searchFieldStyle, flex, s.Width(0),
					s.When(st.findInvalid, s.BorderColor(red), s.FocusWithin(s.BorderColor(red)))).Children(func() {
					in := ui.TextInputBase(st.findQuery).
						Placeholder(func() string {
							if st.findModeHex.Get() {
								return loc.HexFindPlaceholderHexWildcard()
							}
							return loc.HexFindPlaceholderText()
						}).
						OnSubmit(st.nextMatch)
					in.Label(loc.CmdFind()).
						Style(flex, s.Width(0), s.PaddingX(6), s.FontSize(12), s.Font("monospace"))
					in.OnTextKey(func(k ui.TextKey) bool {
						switch k.Key {
						case ui.KeyEscape:
							if k.Mods == 0 {
								st.closeFind()
								return true
							}
						case ui.KeyEnter:
							if k.Mods == ui.Shift {
								st.prevMatch()
								return true
							}
						case ui.KeyF3:
							if k.Mods == ui.Shift {
								st.prevMatch()
							} else if k.Mods == 0 {
								st.nextMatch()
							}
							return true
						case ui.KeyUp:
							if k.Mods == 0 && st.stepFindHistory(-1) {
								return true
							}
						case ui.KeyDown:
							if k.Mods == 0 && st.stepFindHistory(1) {
								return true
							}
						}
						return false
					})
					st.findInput = in
					if !st.findReplacing.Peek() {
						in.Focus()
					}

					ui.Show(func() bool { return !st.findModeHex.Get() }, func() {
						searchToggle(loc.SearchMatchCase(), st.findCase, func() {
							ui.Text("Aa").Style(s.FontSize(12))
						})
						searchToggle(loc.SearchRegex(), st.findRegex, func() {
							icon(regexSearchIcon, 15)
						})
					})
				})

				// Match counter & navigation buttons.
				ui.Text(st.findStatus).Role(ui.RoleStatus).Style(
					single, s.MinWidth(52), s.FontSize(11), s.TextAlign(s.Center),
					s.TextColor(muted),
					s.When(st.findInvalid, s.TextColor(red)),
				)
				iconButton(findPreviousIcon, loc.CmdFindPrevious(), st.prevMatch).Style(findButtonStyle).Disabled(noMatches)
				iconButton(findNextIcon, loc.CmdFindNext(), st.nextMatch).Style(findButtonStyle).Disabled(noMatches)
				iconButton(closeIcon, loc.Close(), st.closeFind).Style(findButtonStyle)
			})

			// Row 2: Replace controls (visible when expanded).
			ui.Show(st.findReplacing.Get, func() {
				ui.Row().Style(fixedRow, s.Width(s.Fill), s.Gap(4)).Children(func() {
					ui.Row().Style(searchFieldStyle, flex, s.Width(0),
						s.When(st.findReplaceInvalid, s.BorderColor(red), s.FocusWithin(s.BorderColor(red)))).Children(func() {
						rin := ui.TextInputBase(st.findReplacement).
							Placeholder(func() string {
								if st.findModeHex.Get() {
									return loc.HexReplacePlaceholderHex()
								}
								return loc.HexReplacePlaceholderText()
							}).
							OnSubmit(func() { st.replaceOne() })
						rin.Label(loc.CmdReplace()).
							Style(flex, s.Width(0), s.PaddingX(6), s.FontSize(12), s.Font("monospace"))
						rin.OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape && k.Mods == 0 {
								st.closeFind()
								return true
							}
							return false
						})
						st.replaceInput = rin
					})
					iconButton(replaceHitIcon, loc.SearchReplaceOne(), func() { st.replaceOne() }).
						Style(findButtonStyle).Disabled(noMatches)
					iconButton(replaceAllIcon, loc.SearchReplaceAll(), func() { st.replaceAll() }).
						Style(findButtonStyle).Disabled(noMatches)
				})
			})
		})
	})
}

func (a *app) hexGoToBar(st *hexEditorState) {
	ui.Column().Label(loc.HexGoToOffset()).Style(
		s.Position(s.Absolute),
		s.Top(s.Length(4)),
		s.Right(s.Length(14)),
		s.Width(320),
		s.MaxWidth(s.Percent(90)),
		s.Padding(6, 8),
		s.Gap(4),
		s.Radius(5),
		s.BorderWidth(1),
		s.BorderColor(pickBorder),
		a.bg(tpPanelBG),
		s.TextColor(ink),
		s.FontSize(12),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(0, 0, 0, .23)}),
	).MaterialFunc(a.overlayGlassMaterial).Children(func() {
		ui.Row().Style(fixedRow, s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Row().Style(searchFieldStyle, flex, s.Width(0),
				s.When(func() bool { return st.gotoError.Get() != "" }, s.BorderColor(red))).Children(func() {
				in := ui.TextInputBase(st.gotoDraft).
					Placeholder(loc.HexGoToOffsetPlaceholder()).
					OnSubmit(st.submitGoToOffset)
				in.Label(loc.HexGoToOffset()).
					Style(flex, s.Width(0), s.PaddingX(6), s.FontSize(12), s.Font("monospace"))
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						st.closeGoToOffset()
						return true
					}
					return false
				})
				st.gotoInput = in
				in.Focus()
				in.SetTextSelection(0, len([]rune(st.gotoDraft.Peek())))
			})
			iconButton(closeIcon, loc.Close(), st.closeGoToOffset).Style(findButtonStyle)
		})
		ui.Show(func() bool { return st.gotoError.Get() != "" }, func() {
			ui.Text(st.gotoError).Style(s.FontSize(11), s.TextColor(red))
		})
	})
}

func (a *app) hexSelectBetweenBar(st *hexEditorState) {
	ui.Column().Label(loc.HexSelectBetweenOffsets()).Style(
		s.Position(s.Absolute),
		s.Top(s.Length(4)),
		s.Right(s.Length(14)),
		s.Width(336),
		s.MaxWidth(s.Percent(90)),
		s.Padding(6, 8),
		s.Gap(4),
		s.Radius(5),
		s.BorderWidth(1),
		s.BorderColor(pickBorder),
		a.bg(tpPanelBG),
		s.TextColor(ink),
		s.FontSize(12),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(0, 0, 0, .23)}),
	).MaterialFunc(a.overlayGlassMaterial).Children(func() {
		ui.Row().Style(fixedRow, s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Row().Style(searchFieldStyle, flex, s.Width(0),
				s.When(func() bool { return st.selectError.Get() != "" }, s.BorderColor(red))).Children(func() {
				in := ui.TextInputBase(st.selectDraft).
					Placeholder(loc.HexSelectBetweenPlaceholder()).
					OnSubmit(st.submitSelectBetween)
				in.Label(loc.HexSelectBetweenOffsets()).
					Style(flex, s.Width(0), s.PaddingX(6), s.FontSize(12), s.Font("monospace"))
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						st.closeSelectBetween()
						return true
					}
					return false
				})
				st.selectInput = in
				in.Focus()
				in.SetTextSelection(0, len([]rune(st.selectDraft.Peek())))
			})
			iconButton(closeIcon, loc.Close(), st.closeSelectBetween).Style(findButtonStyle)
		})
		ui.Show(func() bool { return st.selectError.Get() != "" }, func() {
			ui.Text(st.selectError).Style(s.FontSize(11), s.TextColor(red))
		})
	})
}

func (a *app) hexFillBar(st *hexEditorState) {
	ui.Column().Label(loc.HexFillSelection()).Style(
		s.Position(s.Absolute),
		s.Top(s.Length(4)),
		s.Right(s.Length(14)),
		s.Width(300),
		s.MaxWidth(s.Percent(90)),
		s.Padding(6, 8),
		s.Gap(4),
		s.Radius(5),
		s.BorderWidth(1),
		s.BorderColor(pickBorder),
		a.bg(tpPanelBG),
		s.TextColor(ink),
		s.FontSize(12),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 10, Color: s.RGBA(0, 0, 0, .23)}),
	).MaterialFunc(a.overlayGlassMaterial).Children(func() {
		ui.Row().Style(fixedRow, s.Width(s.Fill), s.Gap(4)).Children(func() {
			ui.Row().Style(searchFieldStyle, flex, s.Width(0),
				s.When(func() bool { return st.fillError.Get() != "" }, s.BorderColor(red))).Children(func() {
				in := ui.TextInputBase(st.fillDraft).
					Placeholder(loc.HexFillPlaceholder()).
					OnSubmit(st.submitFillSelection)
				in.Label(loc.HexFillSelection()).
					Style(flex, s.Width(0), s.PaddingX(6), s.FontSize(12), s.Font("monospace"))
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						st.closeFillSelection()
						return true
					}
					return false
				})
				st.fillInput = in
				in.Focus()
				in.SetTextSelection(0, len([]rune(st.fillDraft.Peek())))
			})
			iconButton(closeIcon, loc.Close(), st.closeFillSelection).Style(findButtonStyle)
		})
		ui.Show(func() bool { return st.fillError.Get() != "" }, func() {
			ui.Text(st.fillError).Style(s.FontSize(11), s.TextColor(red))
		})
	})
}

func (a *app) hexInspectorPanel(st *hexEditorState, c *ui.Context) {
	inspected := ui.NewMemo(func() hexdoc.InspectorValues {
		st.rev.Get()
		if st.model != nil && st.model.version != nil {
			st.model.version.Get()
		}
		big := st.bigEndian.Get()
		return hexdoc.Inspect(st.inspectBytes(), big)
	})

	ui.Column().Label(loc.HexInspectorTitle()).Style(
		s.Width(hexInspectorPanelWidth),
		s.Height(s.Fill),
		s.BorderWidth(0, 0, 0, 1),
		s.BorderColor(s.Palette.Border),
		a.innerBG(tpPanelBG),
		s.Overflow(s.Clip),
	).Children(func() {
		// Inspector header bar with Endianness toggle.
		ui.Row().Style(
			fixedRow, s.Width(s.Fill), s.Height(28), s.PaddingX(10), s.Gap(6),
			a.innerBG(func(*themePalette) s.Color { return hexInspectorHeaderBG }),
			s.BorderWidth(0, 0, 1, 0),
			s.BorderColor(s.Palette.Border),
		).Children(func() {
			ui.Text(loc.HexInspectorTitle()).Style(single, flex, s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(ink))
			ui.ButtonBase().
				Label(loc.HexEndianToggle()).
				Tooltip(loc.HexEndianToggle()).
				KeepFocus().
				Style(
					s.Height(20), s.PaddingX(6), s.Radius(3),
					s.BorderWidth(1), s.BorderColor(s.Palette.Border),
					s.FontSize(11), s.TextColor(ink),
					s.Hover(s.Background(s.Palette.SurfaceHover)),
				).
				OnClick(st.toggleEndian).
				Children(func() {
					ui.Text(func() string {
						if st.bigEndian.Get() {
							return loc.HexEndianBig()
						}
						return loc.HexEndianLittle()
					}).Style(s.NoWrap(true))
				})
		})

		// Inline error notice when user submits an invalid Data Inspector value.
		ui.Show(func() bool { return st.inspectEditError.Get() != "" }, func() {
			ui.Text(st.inspectEditError).Style(s.Padding(4, 10), s.FontSize(11), s.TextColor(red))
		})

		// Decoded primitive values list (click to copy, edit button to overwrite bytes).
		ui.Column().Style(flex, s.Width(s.Fill), s.Height(0), s.Overflow(s.Scroll), s.Padding(6, 0)).Children(func() {
			type inspectorRow struct {
				field hexdoc.InspectorField
				label string
				val   func(hexdoc.InspectorValues) string
			}
			rows := []inspectorRow{
				{hexdoc.FieldBinary, "Binary (8b)", func(v hexdoc.InspectorValues) string { return v.Binary }},
				{hexdoc.FieldOctal, "Octal (8b)", func(v hexdoc.InspectorValues) string { return v.Octal }},
				{hexdoc.FieldUint8, "uint8", func(v hexdoc.InspectorValues) string { return v.Uint8 }},
				{hexdoc.FieldInt8, "int8", func(v hexdoc.InspectorValues) string { return v.Int8 }},
				{hexdoc.FieldUint16, "uint16", func(v hexdoc.InspectorValues) string { return v.Uint16 }},
				{hexdoc.FieldInt16, "int16", func(v hexdoc.InspectorValues) string { return v.Int16 }},
				{hexdoc.FieldUint24, "uint24", func(v hexdoc.InspectorValues) string { return v.Uint24 }},
				{hexdoc.FieldInt24, "int24", func(v hexdoc.InspectorValues) string { return v.Int24 }},
				{hexdoc.FieldUint32, "uint32", func(v hexdoc.InspectorValues) string { return v.Uint32 }},
				{hexdoc.FieldInt32, "int32", func(v hexdoc.InspectorValues) string { return v.Int32 }},
				{hexdoc.FieldUint64, "uint64", func(v hexdoc.InspectorValues) string { return v.Uint64 }},
				{hexdoc.FieldInt64, "int64", func(v hexdoc.InspectorValues) string { return v.Int64 }},
				{hexdoc.FieldULEB128, "ULEB128", func(v hexdoc.InspectorValues) string { return v.ULEB128 }},
				{hexdoc.FieldSLEB128, "SLEB128", func(v hexdoc.InspectorValues) string { return v.SLEB128 }},
				{hexdoc.FieldFloat16, "float16", func(v hexdoc.InspectorValues) string { return v.Float16 }},
				{hexdoc.FieldBFloat16, "bfloat16", func(v hexdoc.InspectorValues) string { return v.BFloat16 }},
				{hexdoc.FieldFloat32, "float32", func(v hexdoc.InspectorValues) string { return v.Float32 }},
				{hexdoc.FieldFloat64, "float64", func(v hexdoc.InspectorValues) string { return v.Float64 }},
				{hexdoc.FieldGUID, "GUID", func(v hexdoc.InspectorValues) string { return v.GUID }},
				{hexdoc.FieldUTF8, "UTF-8", func(v hexdoc.InspectorValues) string { return v.UTF8 }},
				{hexdoc.FieldUTF16, "UTF-16", func(v hexdoc.InspectorValues) string { return v.UTF16 }},
			}
			for _, row := range rows {
				row := row
				isEditing := func() bool {
					return st.inspectEditField.Get() == row.field
				}
				valueText := func() string {
					val := row.val(inspected.Get())
					if val == "" {
						return "—"
					}
					return val
				}
				ui.Row().Style(fixedRow, s.Width(s.Fill), s.Height(25), s.PaddingX(8), s.Gap(4)).Children(func() {
					ui.Text(row.label).Style(single, s.Width(68), s.FontSize(11), s.TextColor(muted))
					ui.Show(isEditing, func() {
						in := ui.TextInputBase(st.inspectEditDraft).
							OnSubmit(func() { st.commitInspectorEdit() })
						in.Label(row.label).Style(
							flex, s.Width(0), s.Height(20), s.PaddingX(5),
							s.Font("monospace"), s.FontSize(12), s.TextColor(ink),
							s.Background(canvas), s.BorderWidth(1), s.BorderColor(hexCursorBorder), s.Radius(3),
							s.When(func() bool { return st.inspectEditError.Get() != "" }, s.BorderColor(red)),
						)
						in.OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape && k.Mods == 0 {
								st.cancelInspectorEdit()
								st.focus()
								return true
							}
							return false
						})
						in.Focus()
						in.SetTextSelection(0, len([]rune(st.inspectEditDraft.Peek())))
					}, func() {
						ui.ButtonBase().
							Label(row.label).
							Tooltip(loc.HexInspectorEditHint()).
							KeepFocus().
							Style(
								fixedRow, flex, s.Width(0), s.Height(22), s.PaddingX(4), s.Radius(3),
								s.Hover(s.Background(s.Palette.SurfaceHover)),
							).
							OnClick(func() {
								val := row.val(inspected.Peek())
								if val != "" && c != nil {
									c.Clipboard().SetText(val)
								}
							}).
							OnPointer(func(ev ui.PointerEvent) {
								if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks >= 2 && row.field.Editable() {
									st.startInspectorEdit(row.field, row.val(inspected.Peek()))
								}
							}).
							Children(func() {
								ui.Text(valueText).Style(single, flex, s.Width(0), s.Font("monospace"), s.FontSize(12), s.TextAlign(s.End), s.TextColor(ink))
							})
						if row.field.Editable() {
							ui.ButtonBase().
								Label(row.label+" edit").
								Tooltip(loc.HexInspectorEditHint()).
								KeepFocus().
								Style(action, s.Width(18), s.Height(18), s.Opacity(0.6), s.Hover(s.Opacity(1))).
								OnClick(func() {
									st.startInspectorEdit(row.field, row.val(inspected.Peek()))
								}).
								Children(func() {
									icon(exclusionEditIcon, 12)
								})
						}
					})
				})
			}
		})
	})
}

func (a *app) hexStatusText(d *document) string {
	if d == nil || d.hex == nil || d.hexModel == nil {
		return ""
	}
	st := d.hex
	st.rev.Get()
	d.hexModel.version.Get()
	sz := d.hexModel.size()
	if sz == 0 {
		return loc.HexStatusEmpty()
	}
	digits := st.offsetDigits()
	if st.hasRange {
		start, end, ok := st.selectionRange()
		if ok && end > start {
			return loc.HexStatusSelection(
				strconv.FormatInt(end-start+1, 10),
				hexdoc.FormatOffset(start, digits),
				hexdoc.FormatOffset(end, digits),
			)
		}
	}
	return loc.HexStatusOffset(hexdoc.FormatOffset(st.cursor, digits), strconv.FormatInt(st.cursor, 10))
}
