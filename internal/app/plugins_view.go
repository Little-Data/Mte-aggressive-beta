package app

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
	"mte/internal/plugins"
)

func (a *app) pluginsSettingsPanel() {
	if a.plugins == nil {
		return
	}
	pm := a.plugins
	ui.Column().Style(s.Width(s.Fill), s.Gap(12), s.Padding(4, 12, 16, 10)).Children(func() {
		ui.Text(loc.PluginsSectionDescription()).Style(s.LineHeight(1.45), s.TextColor(settingsDescription))

		// Action toolbar
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			toolbarBtn := func(label string, svg uiIcon, click func()) {
				ui.ButtonBase().Label(label).Style(
					fixedRow, s.Height(28), s.PaddingX(10), s.Gap(6), s.Radius(4),
					s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
					s.Hover(s.Background(s.Palette.SurfaceHover)), s.Pressed(s.Background(s.Palette.SurfacePressed)),
				).OnClick(click).Children(func() {
					if svg != "" {
						icon(svg, 14)
					}
					ui.Text(label).Style(single, s.FontSize(12))
				})
			}
			toolbarBtn(loc.PluginsInstallFromFolder(), openIcon, a.promptInstallPluginFromFolder)
			toolbarBtn(loc.PluginsInstallFromZip(), subRepoIcon, a.promptInstallPluginFromZip)
			toolbarBtn(loc.PluginsLoadDevFolder(), codeIcon, a.promptLoadDevPluginFolder)
			toolbarBtn(loc.PluginsReloadAll(), refreshIcon, func() {
				a.reloadPlugins()
				a.notifyInfo("", loc.PluginsReloadedNotice())
			})
			if pm.reg != nil && pm.reg.PluginsDir() != "" {
				toolbarBtn(loc.PluginsOpenFolder(), folderIcon, a.openPluginsFolder)
			}
		})

		// Reactive plugin list
		ui.DynamicOn(pm.revision.Get, func(_ int) {
			list := pm.reg.Plugins()
			if len(list) == 0 {
				ui.Box().Style(
					s.Width(s.Fill), s.Padding(16), s.Radius(6),
					s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
				).Children(func() {
					ui.Text(loc.PluginsEmpty()).Style(s.LineHeight(1.5), s.TextColor(pickMuted))
				})
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				for _, p := range list {
					a.pluginCard(p)
				}
			})
		})
	})
}

func (a *app) pluginCard(p *plugins.Plugin) {
	if p == nil {
		return
	}
	locale := i18n.Locale()
	name := p.Manifest.Name.Resolve(locale)
	if strings.TrimSpace(name) == "" {
		name = p.ID()
	}
	desc := p.Manifest.Description.Resolve(locale)
	id := p.ID()

	amberColor := func() s.Color { return a.theme.sig.Get().amber }
	badge := func(text string, fgAttr s.Attr, bg s.Color) {
		ui.Text(text).Style(
			single, s.FontSize(11), s.Padding(2, 6), s.Radius(3),
			fgAttr, s.Background(bg),
		)
	}
	smallBtn := func(label string, danger bool, click func()) {
		st := s.Of(
			fixedRow, s.Height(24), s.PaddingX(8), s.Radius(4), s.FontSize(12),
			s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
			s.Hover(s.Background(s.Palette.SurfaceHover)),
		)
		if danger {
			st = s.Of(st, s.TextColor(red))
		}
		ui.ButtonBase().Label(label).Style(st).OnClick(click).Children(func() {
			ui.Text(label).Style(single)
		})
	}

	ui.Column().Style(
		s.Width(s.Fill), s.Padding(12, 14), s.Gap(8), s.Radius(6),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
	).Children(func() {
		// Title + badges + actions
		ui.Row().Style(fixedRow, s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(name).Style(single, s.FontSize(14), s.FontWeight(s.Semibold), s.TextColor(pickStrong))
			if p.Manifest.Version != "" {
				ui.Text("v"+p.Manifest.Version).Style(single, s.FontSize(12), s.TextColor(pickMuted))
			}
			if p.IsDev {
				badge(loc.PluginsBadgeDev(), s.TextColor(blue), s.Palette.SurfaceHover)
			} else {
				badge(loc.PluginsBadgeInstalled(), s.TextColor(muted), s.Palette.SurfaceHover)
			}
			if p.LoadError != nil {
				badge(loc.PluginsBadgeError(), s.TextColor(red), s.Palette.SurfaceHover)
			} else if p.IncompatibleReason != "" {
				badge(loc.PluginsBadgeIncompatible(), s.TextColor(amberColor), s.Palette.SurfaceHover)
			} else if !p.Enabled {
				badge(loc.LspDisabledLabel(), s.TextColor(muted), s.Palette.SurfaceHover)
			}
			ui.Box().Style(flex)
			if p.LoadError == nil && p.IncompatibleReason == "" {
				if p.Enabled {
					smallBtn(loc.LspDisableServer(), false, func() { a.setPluginEnabled(id, false) })
				} else {
					smallBtn(loc.LspEnable(), false, func() { a.setPluginEnabled(id, true) })
				}
			}
			if p.IsDev {
				smallBtn(loc.VideoRetry(), false, func() {
					a.reloadPlugins()
					a.notifyInfo("", loc.PluginsReloadedNotice())
				})
			}
			removeLabel := loc.PluginsUninstall()
			if p.IsDev {
				removeLabel = loc.PluginsUnlink()
			}
			smallBtn(removeLabel, true, func() {
				a.plugins.uninstallConfirm.Set(&pluginUninstallRequest{
					pluginID:   id,
					pluginName: name,
					isDev:      p.IsDev,
					accept: func() {
						a.uninstallPlugin(id, name)
					},
				})
			})
		})

		// Metadata subtitle
		metaParts := []string{id}
		if p.Manifest.Author != "" {
			metaParts = append(metaParts, p.Manifest.Author)
		}
		if p.Dir != "" {
			metaParts = append(metaParts, shortenHomePath(p.Dir))
		}
		ui.Text(strings.Join(metaParts, " · ")).Style(single, s.FontSize(11), s.TextColor(pickMuted))

		if desc != "" {
			ui.Text(desc).Style(s.LineHeight(1.4), s.FontSize(12), s.TextColor(settingsDescription))
		}

		// Contribution summary tags
		if tags := pluginContributionSummary(p.Manifest); len(tags) > 0 {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
				for _, t := range tags {
					badge(t, s.TextColor(ink), s.Palette.SurfaceHover)
				}
			})
		}

		// Error / incompatibility / warnings
		if p.LoadError != nil {
			ui.Text(p.LoadError.Error()).Style(s.FontSize(12), s.TextColor(red), s.LineHeight(1.4))
		}
		if p.IncompatibleReason != "" {
			ui.Text(p.IncompatibleReason).Style(s.FontSize(12), s.TextColor(amberColor), s.LineHeight(1.4))
		}
		for _, w := range p.Warnings {
			ui.Text(w).Style(s.FontSize(12), s.TextColor(amberColor), s.LineHeight(1.4))
		}

		// Declared external programs (read-only transparency; gated by Workspace Trust)
		if len(p.RequiredPrograms) > 0 {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(8, 10), s.Gap(6), s.Radius(4),
				s.Background(canvas), s.BorderWidth(1), s.BorderColor(pickBorder),
			).Children(func() {
				ui.Text(loc.PluginsExternalPrograms()).Style(single, s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pickStrong))
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
					for _, req := range p.RequiredPrograms {
						label := req.Program
						if req.Shell {
							label += " · " + loc.PluginsProgramShellBadge()
							badge(label, s.TextColor(amberColor), s.Palette.SurfaceHover)
						} else {
							badge(label, s.TextColor(ink), s.Palette.SurfaceHover)
						}
					}
				})
			})
		}
	})
}

func pluginContributionSummary(m plugins.Manifest) []string {
	c := m.Contributes
	var tags []string
	if n := len(c.Themes); n > 0 {
		tags = append(tags, loc.PluginsContribThemes(strconv.Itoa(n)))
	}
	if n := len(c.IconThemes); n > 0 {
		tags = append(tags, loc.PluginsContribIconThemes(strconv.Itoa(n)))
	}
	if n := len(c.Languages); n > 0 {
		tags = append(tags, loc.PluginsContribLanguages(strconv.Itoa(n)))
	}
	if n := len(c.Localizations); n > 0 {
		tags = append(tags, loc.PluginsContribLocalizations(strconv.Itoa(n)))
	}
	if n := len(c.Snippets); n > 0 {
		tags = append(tags, loc.PluginsContribSnippets(strconv.Itoa(n)))
	}
	if n := len(c.LanguageServers); n > 0 {
		tags = append(tags, loc.PluginsContribLSP(strconv.Itoa(n)))
	}
	if n := len(c.Formatters); n > 0 {
		tags = append(tags, loc.PluginsContribFormatters(strconv.Itoa(n)))
	}
	if n := len(c.Fixers); n > 0 {
		tags = append(tags, loc.PluginsContribFixers(strconv.Itoa(n)))
	}
	if n := len(c.Commands); n > 0 {
		tags = append(tags, loc.PluginsContribCommands(strconv.Itoa(n)))
	}
	return tags
}
