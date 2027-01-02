package app

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
)

const (
	settingsSelectVirtualThreshold = 50
	settingsSelectRowHeight        = 26
	settingsSelectMaxHeight        = 320
)

var (
	settingsDropdownTriggerBase = s.Of(
		fixedRow, s.Justify(s.SpaceBetween), s.Height(28), s.Padding(0, 8), s.Gap(6), s.Radius(4),
	)
	settingsDropdownRowBase = s.Of(
		fixedRow, s.Width(s.Fill), s.Height(settingsSelectRowHeight), s.Padding(0, 8), s.Gap(8),
		s.Radius(0), s.FontSize(13),
	)
)

type settingsSelectConfig struct {
	defaultValue string
	matchWidth   bool
}

type settingsDropdownItem struct {
	id        string
	label     string
	subtitle  string
	tooltip   string
	separator bool
	onSelect  func()
}

// settingsSelect renders a VS Code-style settings dropdown built on SelectBase:
// no checkmark icon or gutter, flush popup beneath the trigger, full-width
// list selection highlight, and an optional right-aligned "Default" badge.
func (a *app) settingsSelect(selected *ui.Signal[string], options []string, name func(string) string, cfg settingsSelectConfig) ui.Element {
	sel := ui.SelectBase(selected)
	shown := func(v string) string {
		if name == nil {
			return v
		}
		return name(v)
	}

	el := sel.Trigger.FocusRing(false).Style(
		settingsDropdownTriggerBase,
		a.themeStyle(tpDropdownTrigger),
	)
	el.Children(func() {
		ui.Text(func() string { return shown(selected.Get()) }).Style(single, flex, s.FontSize(13))
		icon(downIcon, 12).Style(s.TextColor(muted), s.NoShrink(true))
	})

	place := ui.Placement{
		Side:       ui.SideBottom,
		Offset:     0,
		MatchWidth: cfg.matchWidth,
	}
	sel.Popup(func(panel ui.Element) {
		panel.FocusRing(false)
		fill := func(o string, item ui.Element) {
			item.Label(func() string { return shown(o) }).Group().FocusRing(false).
				Style(settingsDropdownRowBase, a.themeStyle(tpDropdownItem)).
				Children(func() {
					ui.Text(func() string { return shown(o) }).Style(single, flex)
					if cfg.defaultValue != "" && o == cfg.defaultValue {
						ui.Text(loc.ProfileDefault()).Style(single, s.FontSize(12), s.NoShrink(true), a.themeStyle(tpDropdownDefaultBadge))
					}
				})
		}
		if len(options) > settingsSelectVirtualThreshold {
			panel.Style(a.themeStyle(tpDropdownPanel), s.MaxHeight(settingsSelectMaxHeight), s.Overflow(s.Clip))
			list := sel.Items(options, fill)
			list.RowHeight(settingsSelectRowHeight)
			list.ItemLabel(shown)
			return
		}
		panel.Style(a.themeStyle(tpDropdownPanel), s.MaxHeight(settingsSelectMaxHeight), s.Overflow(s.Scroll))
		for _, o := range options {
			fill(o, sel.Item(o))
		}
	}, place)

	return el
}

// settingsRichSelect renders a VS Code-style dropdown with optional subtitles,
// tooltips, separators, and per-item action callbacks (used by LSP and
// Formatting tool selectors in Settings).
func (a *app) settingsRichSelect(label, buttonText, activeID string, buildItems func() []settingsDropdownItem) ui.Element {
	selected := ui.NewSignal(activeID)
	sel := ui.SelectBase(selected)

	el := sel.Trigger.Label(label).FocusRing(false).Style(
		settingsDropdownTriggerBase, s.Height(26), s.MinWidth(148), s.MaxWidth(216), s.NoShrink(true),
		a.themeStyle(tpDropdownTrigger),
	)
	el.Children(func() {
		ui.Text(buttonText).Style(single, flex, s.FontSize(12))
		icon(downIcon, 11).Style(s.TextColor(muted), s.NoShrink(true))
	})

	sel.Popup(func(panel ui.Element) {
		panel.FocusRing(false).MaterialFunc(a.overlayGlassMaterial).Style(
			a.themeStyle(tpDropdownPanel), s.MinWidth(220), s.MaxWidth(420),
			s.MaxHeight(settingsSelectMaxHeight), s.Overflow(s.Scroll),
		)
		for _, it := range buildItems() {
			it := it
			if it.separator {
				ui.Box().Role(ui.RoleSeparator).Style(s.Width(s.Fill), s.Height(1), s.MarginY(2), s.NoShrink(true), a.bg(tpLine))
				continue
			}
			item := sel.Item(it.id).Label(it.label).Group().FocusRing(false).
				Style(settingsDropdownRowBase, s.FontSize(12.5), a.themeStyle(tpDropdownItem))
			if it.tooltip != "" {
				item.Tooltip(it.tooltip)
			}
			if it.onSelect != nil {
				item.OnClick(it.onSelect)
			}
			item.Children(func() {
				ui.Text(it.label).Style(single, s.NoShrink(true))
				if it.subtitle != "" {
					ui.Box().Style(flex, s.MinWidth(12))
					ui.Text(it.subtitle).Style(single, s.FontSize(11.5), s.MaxWidth(220), a.themeStyle(tpDropdownSubtitle))
				}
			})
		}
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 0})

	return el
}

// settingsLanguagePickerButton renders the compact dropdown chevron attached to
// a language text input in Settings (LSP and Formatting custom command forms),
// opening a VS Code-style language option list without checkmarks.
func (a *app) settingsLanguagePickerButton(langSig *ui.Signal[string], onPicked func(langID string)) ui.Element {
	sel := ui.SelectBase(langSig)

	el := sel.Trigger.KeepFocus().Label(loc.LspChooseLanguage()).Tooltip(loc.LspChooseLanguage()).FocusRing(false).
		Style(fixedRow, s.Width(24), s.Height(s.Fill), s.Justify(s.Center),
			s.BorderWidth(0, 0, 0, 1), s.BorderColor(s.Palette.Border), a.themeStyle(tpHoverBG), s.NoShrink(true))
	el.Children(func() {
		icon(downIcon, 11).Style(s.TextColor(muted))
	})

	sel.Popup(func(panel ui.Element) {
		panel.FocusRing(false).MaterialFunc(a.overlayGlassMaterial).Style(
			a.themeStyle(tpDropdownPanel), s.MinWidth(220), s.MaxWidth(320),
			s.MaxHeight(settingsSelectMaxHeight), s.Overflow(s.Scroll),
		)
		for _, opt := range a.lspLanguageOptions() {
			opt := opt
			item := sel.Item(opt.id).Label(opt.label).Group().FocusRing(false).
				Style(settingsDropdownRowBase, s.FontSize(12.5), a.themeStyle(tpDropdownItem)).
				OnClick(func() {
					if onPicked != nil {
						onPicked(opt.id)
					}
				})
			item.Children(func() {
				ui.Text(opt.label).Style(single, s.NoShrink(true))
				if strings.TrimSpace(opt.id) != "" {
					ui.Box().Style(flex, s.MinWidth(12))
					ui.Text(opt.id).Style(single, s.FontSize(11.5), a.themeStyle(tpDropdownSubtitle))
				}
			})
		}
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 0})

	return el
}
