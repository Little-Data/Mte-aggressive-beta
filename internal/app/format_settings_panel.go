package app

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
	"mte/internal/settings"
)

func (p *preferenceState) formatLayer(scope int) settings.FormatConfig {
	vals := p.layers[scope].Peek()
	var cfg settings.FormatConfig
	if raw := vals[settings.FormatOnSave]; raw != "" {
		v := raw == "true"
		cfg.OnSave = &v
	}
	if raw := vals[settings.FormatFixOnSave]; raw != "" {
		v := raw == "true"
		cfg.FixOnSave = &v
	}
	if excl, err := settings.ParseFormatOnSaveExclude(vals[settings.FormatOnSaveExclude]); err == nil && len(excl) > 0 {
		cfg.OnSaveExclude = excl
	}
	if cmds, err := settings.ParseFormatCommands(vals[settings.FormatCommands]); err == nil && len(cmds) > 0 {
		cfg.Commands = cmds
	}
	return cfg
}

func (p *preferenceState) formatFor(scope int) settings.FormatConfig {
	user := p.formatLayer(userScope)
	if scope == workspaceScope {
		return settings.MergeFormatConfigs(user, p.formatLayer(workspaceScope))
	}
	return user
}

type formatHealthTarget struct {
	key    string
	label  string
	langID string
	sample string
}

var formatHealthTargets = []formatHealthTarget{
	{key: "typescript", label: "TypeScript / JavaScript", langID: "typescript", sample: "index.ts"},
	{key: "vue", label: "Vue", langID: "vue", sample: "App.vue"},
	{key: "svelte", label: "Svelte", langID: "svelte", sample: "App.svelte"},
	{key: "go", label: "Go", langID: "go", sample: "main.go"},
	{key: "rust", label: "Rust", langID: "rust", sample: "main.rs"},
	{key: "python", label: "Python", langID: "python", sample: "main.py"},
	{key: "c", label: "C / C++", langID: "c", sample: "main.c"},
	{key: "lua", label: "Lua", langID: "lua", sample: "init.lua"},
	{key: "zig", label: "Zig", langID: "zig", sample: "main.zig"},
	{key: "swift", label: "Swift", langID: "swift", sample: "main.swift"},
	{key: "html", label: "HTML", langID: "html", sample: "index.html"},
	{key: "css", label: "CSS / SCSS / LESS", langID: "css", sample: "style.css"},
	{key: "json", label: "JSON", langID: "json", sample: "package.json"},
	{key: "yaml", label: "YAML", langID: "yaml", sample: "config.yaml"},
	{key: "toml", label: "TOML", langID: "toml", sample: "Cargo.toml"},
	{key: "markdown", label: "Markdown", langID: "markdown", sample: "README.md"},
	{key: "shellscript", label: "Shell / Bash", langID: "shellscript", sample: "script.sh"},
}

type formatHealthEntry struct {
	key        string
	label      string
	langID     string
	kind       formatterPlanKind
	source     formatterSource
	toolName   string
	command    string
	program    string
	configFile string
	fromProj   bool
	errText    string
	configured bool
	rawCmd     string
}

func (e formatHealthEntry) Equal(other formatHealthEntry) bool {
	return e == other
}

func probeAllFormatHealth(
	ctx context.Context,
	wsRoot string,
	userCfg, wsCfg settings.FormatConfig,
	lspConfigs, lspWSConfigs map[string]settings.LSPServerConfig,
	env []string,
) []formatHealthEntry {
	return probeAllFormatHealthWithPlugins(ctx, wsRoot, userCfg, wsCfg, lspConfigs, lspWSConfigs, env, nil, nil)
}

func formatTitleCaseLangID(langID string) string {
	if langID == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(langID)
	return string(unicode.ToUpper(r)) + langID[size:]
}

func formatHealthTargetsWithPlugins(pluginFormatters []builtinFormatter) []formatHealthTarget {
	targets := slices.Clone(formatHealthTargets)
	seen := make(map[string]bool, len(targets))
	for _, t := range targets {
		seen[t.langID] = true
		seen[lspConfigLanguageKey(t.langID)] = true
		seen[lspConfigFamilyKey(t.langID)] = true
	}
	for _, f := range pluginFormatters {
		for _, langID := range f.languages {
			if langID == "" || seen[langID] || seen[lspConfigLanguageKey(langID)] || seen[lspConfigFamilyKey(langID)] {
				continue
			}
			seen[langID] = true
			targets = append(targets, formatHealthTarget{
				key:    langID,
				label:  formatTitleCaseLangID(langID),
				langID: langID,
				sample: "file." + langID,
			})
		}
	}
	return targets
}

func probeAllFormatHealthWithPlugins(
	ctx context.Context,
	wsRoot string,
	userCfg, wsCfg settings.FormatConfig,
	lspConfigs, lspWSConfigs map[string]settings.LSPServerConfig,
	env []string,
	pluginServers []builtinLSPServer,
	pluginFormatters []builtinFormatter,
) []formatHealthEntry {
	targets := formatHealthTargetsWithPlugins(pluginFormatters)
	results := make([]formatHealthEntry, len(targets))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i, target := range targets {
		i, target := i, target
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			results[i] = probeSingleFormatHealthWithPlugins(wsRoot, target, userCfg, wsCfg, lspConfigs, lspWSConfigs, env, pluginServers, pluginFormatters)
		}()
	}
	wg.Wait()
	return results
}

func probeSingleFormatHealth(
	wsRoot string,
	target formatHealthTarget,
	userCfg, wsCfg settings.FormatConfig,
	lspConfigs, lspWSConfigs map[string]settings.LSPServerConfig,
	env []string,
) formatHealthEntry {
	return probeSingleFormatHealthWithPlugins(wsRoot, target, userCfg, wsCfg, lspConfigs, lspWSConfigs, env, nil, nil)
}

func probeSingleFormatHealthWithPlugins(
	wsRoot string,
	target formatHealthTarget,
	userCfg, wsCfg settings.FormatConfig,
	lspConfigs, lspWSConfigs map[string]settings.LSPServerConfig,
	env []string,
	pluginServers []builtinLSPServer,
	pluginFormatters []builtinFormatter,
) formatHealthEntry {
	filePath := ""
	if wsRoot != "" {
		filePath = filepath.Join(wsRoot, target.sample)
	}
	merged := settings.MergeFormatConfigs(userCfg, wsCfg)
	rawCmd, hasCmd := lookupFormatCommand(merged.Commands, target.langID)

	lspReady := false
	lspName := ""
	if res := resolveLSPServerWithPlugins(wsRoot, filePath, target.langID, lspConfigs, lspWSConfigs, env, nil, pluginServers); res.server != nil {
		lspReady = true
		lspName = res.server.name
	}

	plan := resolveFormatPlan(formatResolveInput{
		workspaceRoot:    wsRoot,
		filePath:         filePath,
		langID:           target.langID,
		tabSize:          4,
		userCfg:          userCfg,
		wsCfg:            wsCfg,
		lspReady:         lspReady,
		lspServerName:    lspName,
		env:              env,
		pluginFormatters: pluginFormatters,
	})
	return formatHealthEntry{
		key:        target.key,
		label:      target.label,
		langID:     target.langID,
		kind:       plan.kind,
		source:     plan.source,
		toolName:   plan.toolName,
		command:    plan.displayCommand(),
		program:    plan.program,
		configFile: plan.configFile,
		fromProj:   plan.fromProject,
		errText:    plan.errText,
		configured: hasCmd,
		rawCmd:     rawCmd,
	}
}

func formatSourceBadge(src formatterSource) string {
	switch src {
	case formatSourceCommand:
		return loc.FormatSourceCommand()
	case formatSourceProjectConfig:
		return loc.FormatSourceProjectConfig()
	case formatSourceLSP:
		return loc.FormatSourceLsp()
	case formatSourceAutoDetect:
		return loc.FormatSourceAutoDetect()
	default:
		return ""
	}
}

func formatSelectorLabel(entry formatHealthEntry) string {
	if entry.kind == formatPlanDisabled {
		return loc.LspDisabledLabel()
	}
	if entry.configured {
		if strings.EqualFold(strings.TrimSpace(entry.rawCmd), "lsp") {
			return loc.FormatUseLsp()
		}
		if entry.toolName != "" {
			return entry.toolName
		}
		return loc.LspCustomCommand()
	}
	if entry.kind == formatPlanExternal && entry.toolName != "" {
		return entry.toolName
	}
	if entry.kind == formatPlanLSP && entry.toolName != "" {
		return entry.toolName + " (LSP)"
	}
	return loc.AutoDetect()
}

func (a *app) formatExcludeEditor(scope int) {
	ui.DynamicOn(func() string {
		return a.prefs.layers[scope].Get()[settings.FormatOnSaveExclude]
	}, func(_ string) {
		excludes, _ := settings.ParseFormatOnSaveExclude(a.prefs.layers[scope].Peek()[settings.FormatOnSaveExclude])
		ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(6)).Children(func() {
			if len(excludes) == 0 {
				ui.Row().Style(fixedRow, s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text(loc.IconThemeNone()).Style(single, s.FontSize(12), s.TextColor(muted))
					ui.Box().Style(flex)
					a.formatAddExcludeButton(scope, excludes)
				})
				return
			}
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(6)).Children(func() {
				for _, lang := range excludes {
					lang := lang
					ui.Row().Style(fixedRow, s.Height(24), s.Padding(0, 4, 0, 8), s.Gap(4), s.Radius(4),
						s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Children(func() {
						ui.Text(lang).Style(single, s.Font("monospace"), s.FontSize(11.5), s.TextColor(pickStrong))
						iconButton(closeIcon, loc.ExcludeRemove(lang), func() {
							a.toggleFormatExclude(scope, lang)
						}).Style(s.Width(18), s.Height(18))
					})
				}
				a.formatAddExcludeButton(scope, excludes)
			})
		})
	})
}

func (a *app) formatAddExcludeButton(scope int, excluded []string) {
	ui.ButtonBase().KeepFocus().Label(loc.FormatAddExclude()).
		Style(action, s.Height(24), s.PaddingX(8), s.Radius(3), a.fg(tpLink), s.NoShrink(true)).
		Menu(func(m *ui.Menu) {
			a.stylePopupMenu(m)
			for _, opt := range a.lspLanguageOptions() {
				opt := opt
				checked := slices.Contains(excluded, opt.id)
				m.Item(opt.label).Subtitle(opt.id).Checked(checked).OnClick(func() {
					a.toggleFormatExclude(scope, opt.id)
				})
			}
		}).Children(func() {
		ui.Text(loc.FormatAddExclude()).Style(single, s.FontSize(11.5))
	})
}

func isBuiltinFormatTarget(langID string) bool {
	for _, t := range formatHealthTargets {
		if t.langID == langID {
			return true
		}
	}
	return false
}

// formatToolsEditor renders the live detected formatters table and custom
// format.commands editor for additional languages inside Settings -> Features -> Formatting.
func (a *app) formatToolsEditor(scope int) {
	editing := ui.NewSignal[*string](nil)

	// 1. Live detected formatters panel.
	a.formatHealthStatusPanel(scope, func(langID string) {
		lang := langID
		editing.Set(&lang)
	})

	// 2. Additional languages not covered by formatHealthTargets, plus inline editor
	// when editing a custom command.
	type editorState struct {
		raw       string
		editing   *string
		pluginRev int
	}
	ui.DynamicOn(func() editorState {
		pluginRev := 0
		if a.plugins != nil {
			pluginRev = a.plugins.revision.Get()
		}
		return editorState{
			raw:       a.prefs.layers[scope].Get()[settings.FormatCommands],
			editing:   editing.Get(),
			pluginRev: pluginRev,
		}
	}, func(st editorState) {
		layer := a.prefs.formatLayer(scope)
		var pluginFmts []builtinFormatter
		if a.plugins != nil {
			pluginFmts = a.plugins.formatterSnapshot()
		}
		knownTargets := formatHealthTargetsWithPlugins(pluginFmts)
		isKnownTarget := func(lang string) bool {
			if isBuiltinFormatTarget(lang) {
				return true
			}
			for _, t := range knownTargets {
				if t.key == lang || t.langID == lang {
					return true
				}
			}
			return false
		}
		keys := make([]string, 0, len(layer.Commands))
		for k := range layer.Commands {
			if !isKnownTarget(k) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		current := st.editing
		cancel := func() { editing.Set(nil) }
		ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(2), s.PaddingTop(6)).Children(func() {
			matched := false
			for _, lang := range keys {
				lang := lang
				cmd := layer.Commands[lang]
				if current != nil && *current == lang {
					matched = true
					a.formatCommandInput(scope, lang, lang, cmd, cancel)
					continue
				}
				summary := cmd
				if strings.EqualFold(cmd, "off") {
					summary = loc.LspDisabledLabel()
				} else if strings.EqualFold(cmd, "lsp") {
					summary = loc.FormatUseLsp()
				}
				ui.Row().Group().Style(fixedRow, s.Width(s.Fill), s.Height(26), s.PaddingX(5), s.Gap(8),
					a.themeStyle(tpHoverFocusBG)).Children(func() {
					ui.Text(lang).Style(s.NoWrap(true), s.Width(110), s.Font("monospace"), s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pickStrong))
					ui.Text(summary).Style(single, flex, s.Font("monospace"), s.FontSize(12), s.TextColor(muted)).Tooltip(summary)
					iconButton(exclusionEditIcon, loc.ExcludeEdit(lang), func() { editing.Set(&lang) }).Style(exclusionTool)
					iconButton(closeIcon, loc.ExcludeRemove(lang), func() { a.saveFormatCommand(scope, lang, "") }).Style(exclusionTool)
				})
			}
			if current == nil {
				ui.Row().Style(fixedRow, s.PaddingTop(2)).Children(func() {
					ui.PrimaryButton(loc.FormatAddCommand()).Style(s.Height(26), s.Radius(3), s.PaddingX(10)).
						OnClick(func() { editing.Set(new(string)) })
				})
			} else if !matched {
				a.formatCommandInput(scope, *current, *current, layer.Commands[*current], cancel)
			}
		})
	})
}

func (a *app) formatHealthStatusPanel(scope int, onEditCustom func(langID string)) {
	entries := ui.NewSignalFunc([]formatHealthEntry(nil), func(x, y []formatHealthEntry) bool {
		return slices.EqualFunc(x, y, formatHealthEntry.Equal)
	})
	checking := ui.NewSignal(false)
	var cancelProbe context.CancelFunc
	var seq uint64
	c := ui.Current()

	runProbe := func() {
		if cancelProbe != nil {
			cancelProbe()
		}
		seq++
		mySeq := seq
		ctx, cancel := context.WithCancel(context.Background())
		cancelProbe = cancel
		checking.Set(true)
		wsRoot := a.root.Peek()
		userCfg := a.prefs.formatLayer(userScope)
		var wsCfg settings.FormatConfig
		if scope == workspaceScope {
			wsCfg = a.prefs.formatLayer(workspaceScope)
		}
		lspConfigs := a.prefs.lspServersFor(scope)
		lspWSConfigs := a.prefs.lspServerLayer(workspaceScope)
		var pluginServers []builtinLSPServer
		var pluginFormatters []builtinFormatter
		if a.plugins != nil {
			pluginServers = a.plugins.lspServerSnapshot()
			pluginFormatters = a.plugins.formatterSnapshot()
		}
		go func() {
			env := a.formatter.env(a)
			res := probeAllFormatHealthWithPlugins(ctx, wsRoot, userCfg, wsCfg, lspConfigs, lspWSConfigs, env, pluginServers, pluginFormatters)
			cancel()
			c.Post(func() {
				if mySeq != seq {
					return
				}
				checking.Set(false)
				entries.Set(res)
			})
		}()
	}

	ui.OnCleanup(func() {
		seq++
		if cancelProbe != nil {
			cancelProbe()
			cancelProbe = nil
		}
	})

	type probeKey struct {
		fmtRev int
		lspRev int
		user   string
		work   string
		lspU   string
		lspW   string
	}
	ui.Watch(func() probeKey {
		return probeKey{
			fmtRev: a.formatter.revision.Get(),
			lspRev: a.lsp.revision.Get(),
			user:   a.prefs.layers[userScope].Get()[settings.FormatCommands],
			work:   a.prefs.layers[workspaceScope].Get()[settings.FormatCommands],
			lspU:   a.prefs.layers[userScope].Get()[settings.LSPServers],
			lspW:   a.prefs.layers[workspaceScope].Get()[settings.LSPServers],
		}
	}, func(_, _ probeKey) {
		runProbe()
	})
	runProbe()

	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true),
		s.BorderWidth(1), a.border(tpLine), s.Radius(4), a.bg(tpPanelBG)).Children(func() {
		ui.Row().Style(fixedRow, s.Width(s.Fill), s.Height(30), s.PaddingX(10), s.Gap(8),
			s.BorderWidth(0, 0, 1, 0), a.border(tpLine)).Children(func() {
			ui.Text(loc.FormatDetectedTools()).Style(single, s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(pickStrong))
			ui.Show(checking.Get, func() {
				ui.Text(loc.LspCheckingServers()).Style(single, s.FontSize(11), s.TextColor(muted))
			})
			ui.Box().Style(flex)
			ui.ButtonBase().KeepFocus().Label(loc.LspRecheckServers()).
				Style(action, s.Height(22), s.PaddingX(8), s.Radius(3), a.fg(tpLink)).
				OnClick(func() {
					if a.formatter.envFunc == nil && a.lsp.envFunc == nil {
						resetLoginShellEnv()
					}
					runProbe()
				}).Children(func() {
				ui.Text(loc.LspRecheckServers()).Style(single, s.FontSize(11.5))
			})
		})

		ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.PaddingY(4)).Children(func() {
			ui.For(entries.Get, func(e formatHealthEntry) string { return e.key }, func(e formatHealthEntry) {
				entry := e
				ui.Row().Style(fixedRow, s.Width(s.Fill), s.MinHeight(46), s.Padding(6, 10), s.Gap(10),
					a.themeStyle(tpHoverBG)).Children(func() {
					dotColor := tpMuted
					switch entry.kind {
					case formatPlanExternal, formatPlanLSP:
						dotColor = tpLink
					case formatPlanNone, formatPlanError:
						dotColor = tpAmber
					}

					statusText := ""
					statusTip := entry.command
					switch entry.kind {
					case formatPlanExternal:
						if entry.source == formatSourceCommand && entry.rawCmd != "" {
							statusText = entry.rawCmd
						} else if entry.program != "" {
							statusText = shortenHomePath(entry.program)
						} else {
							statusText = entry.toolName
						}
						if badge := formatSourceBadge(entry.source); badge != "" {
							statusText += " · " + badge
						}
						if entry.configFile != "" {
							statusText += " (" + filepath.Base(entry.configFile) + ")"
						}
						if entry.fromProj {
							statusText += " · " + loc.LspProjectLocalBadge()
						}
					case formatPlanLSP:
						statusText = entry.toolName + " · " + loc.FormatSourceLsp()
						statusTip = statusText
					case formatPlanDisabled:
						statusText = loc.LspDisabledLabel()
					case formatPlanError:
						statusText = loc.FormatMissingCommand(entry.errText)
						statusTip = statusText
					default:
						statusText = loc.FormatNotFound()
					}

					ui.Column().Style(flex, s.Width(0), s.Gap(2)).Children(func() {
						ui.Row().Style(fixedRow, s.Width(s.Fill), s.Gap(6)).Children(func() {
							ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), a.bg(dotColor), s.NoShrink(true))
							ui.Text(entry.label).Style(single, s.FontSize(12.5), s.FontWeight(s.Semibold), s.TextColor(pickStrong))
						})
						ui.Text(statusText).Style(single, s.Width(s.Fill), s.Font("monospace"), s.FontSize(11.5), s.TextColor(muted), s.PaddingLeft(13)).Tooltip(statusTip)
					})

					btnLabel := formatSelectorLabel(entry)
					isAuto := !entry.configured
					isLSP := entry.configured && strings.EqualFold(strings.TrimSpace(entry.rawCmd), "lsp")
					isOff := entry.kind == formatPlanDisabled
					var pluginFmts []builtinFormatter
					if a.plugins != nil {
						pluginFmts = a.plugins.formatterSnapshot()
					}
					cands := mergedFormattersForLanguage(entry.langID, pluginFmts)
					activeID := "__auto__"
					matchedCand := false
					switch {
					case isAuto:
						activeID = "__auto__"
					case isLSP:
						activeID = "__lsp__"
					case isOff:
						activeID = "__disable__"
					default:
						for _, cand := range cands {
							if cmdLine := settings.JoinCommandArgs(cand.command); entry.rawCmd == cmdLine {
								activeID = "cand:" + cmdLine
								matchedCand = true
								break
							}
						}
						if !matchedCand {
							activeID = "__custom__"
						}
					}
					a.settingsRichSelect(loc.FormatSelectTool(entry.label), btnLabel, activeID, func() []settingsDropdownItem {
						items := make([]settingsDropdownItem, 0, len(cands)+6)
						items = append(items,
							settingsDropdownItem{
								id:    "__auto__",
								label: loc.AutoDetect(),
								onSelect: func() {
									a.saveFormatCommand(scope, entry.langID, "")
								},
							},
							settingsDropdownItem{
								id:    "__lsp__",
								label: loc.FormatUseLsp(),
								onSelect: func() {
									a.saveFormatCommand(scope, entry.langID, "lsp")
								},
							},
						)
						if len(cands) > 0 {
							items = append(items, settingsDropdownItem{separator: true})
						}
						for _, cand := range cands {
							cand := cand
							cmdLine := settings.JoinCommandArgs(cand.command)
							items = append(items, settingsDropdownItem{
								id:       "cand:" + cmdLine,
								label:    cand.name,
								subtitle: cmdLine,
								onSelect: func() {
									a.saveFormatCommand(scope, entry.langID, cmdLine)
								},
							})
						}
						items = append(items, settingsDropdownItem{separator: true})
						customSub := ""
						if entry.configured && !isLSP && !isOff && !matchedCand {
							customSub = entry.rawCmd
						}
						items = append(items,
							settingsDropdownItem{
								id:       "__custom__",
								label:    loc.LspCustomCommand(),
								subtitle: customSub,
								onSelect: func() {
									if onEditCustom != nil {
										onEditCustom(entry.langID)
									}
								},
							},
							settingsDropdownItem{
								id:    "__disable__",
								label: loc.LspDisableServer(),
								onSelect: func() {
									a.saveFormatCommand(scope, entry.langID, "off")
								},
							},
						)
						return items
					})
				})
			})
		})
	})
}

func (a *app) formatCommandInput(scope int, prevLang, initialLang, initialCmd string, cancel func()) {
	langSig := ui.NewSignal(initialLang)
	cmdSig := ui.NewSignal(initialCmd)
	problem := ui.NewSignal("")
	apply := func() {
		lang := strings.ToLower(strings.TrimSpace(langSig.Peek()))
		if lang == "" {
			problem.Set(loc.LspLanguageRequired())
			return
		}
		cmd := strings.TrimSpace(cmdSig.Peek())
		if cmd == "" {
			problem.Set(loc.FormatCommandRequired("{file}"))
			return
		}
		if _, err := settings.SplitCommandArgs(cmd); err != nil {
			problem.Set(err.Error())
			return
		}
		if prevLang != "" && prevLang != lang {
			a.saveFormatCommand(scope, prevLang, "")
		}
		a.saveFormatCommand(scope, lang, cmd)
		cancel()
	}
	ui.Column().Style(s.Width(s.Fill), s.Padding(2, 0, 4, 0), s.Gap(4)).OnShortcut(0, ui.KeyEscape, cancel).Children(func() {
		var inLang, inCmd *ui.TextInputElement
		ui.Row().Style(fixedRow, s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Row().Style(fixedRow, s.Width(172), s.Height(28), s.NoShrink(true),
				s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(4),
				s.FocusWithin(s.BorderColor(s.Palette.Focus))).Children(func() {
				inLang = ui.TextInputBase(langSig).Placeholder("rust / typescript").OnSubmit(apply).OnChange(func() { problem.Set("") })
				inLang.Label(loc.StatusLanguage()).FocusRing(false).
					Style(flex, s.Width(0), s.Height(s.Fill), s.PaddingX(8), s.Font("monospace"), s.FontSize(12), a.themeStyle(tpPlaceholder))
				a.settingsLanguagePickerButton(langSig, func(_ string) {
					problem.Set("")
					inCmd.Focus()
				})
			})
			inCmd = ui.TextInputBase(cmdSig).Placeholder(loc.FormatCommandPlaceholder("{file}")).OnSubmit(apply).OnChange(func() { problem.Set("") })
			inCmd.Label(loc.FormatCommandInput()).FocusRing(false).
				Style(flex, s.Width(0), s.Height(28), s.PaddingX(8), s.Font("monospace"), s.FontSize(12),
					s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(4),
					s.Focused(s.BorderColor(s.Palette.Focus)), a.themeStyle(tpPlaceholder))
			ui.PrimaryButton(loc.QuickPickConfirm()).Style(s.Height(28), s.PaddingX(10), s.Radius(4), s.NoShrink(true)).OnClick(apply)
			ui.Button(loc.Cancel()).Style(s.Height(28), s.PaddingX(10), s.Radius(4), s.NoShrink(true)).OnClick(cancel)
			if initialLang == "" {
				inLang.Focus()
			} else {
				inCmd.Focus()
			}
		})
		ui.Show(func() bool { return problem.Get() != "" }, func() {
			ui.Text(problem).Role(ui.RoleAlert).Style(small, s.TextColor(red))
		})
	})
}

func (a *app) saveFormatCommand(scope int, lang, command string) {
	cmds, _ := settings.ParseFormatCommands(a.prefs.layers[scope].Peek()[settings.FormatCommands])
	lang = strings.ToLower(strings.TrimSpace(lang))
	command = strings.TrimSpace(command)
	if command == "" {
		delete(cmds, lang)
	} else {
		if cmds == nil {
			cmds = make(map[string]string)
		}
		cmds[lang] = command
	}
	a.changePreference(scope, settings.FormatCommands, settings.FormatFormatCommands(cmds))
	if a.formatter != nil {
		a.formatter.bump()
	}
}

func (a *app) toggleFormatExclude(scope int, lang string) {
	excludes, _ := settings.ParseFormatOnSaveExclude(a.prefs.layers[scope].Peek()[settings.FormatOnSaveExclude])
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" {
		return
	}
	if idx := slices.Index(excludes, lang); idx >= 0 {
		excludes = slices.Delete(excludes, idx, idx+1)
	} else {
		excludes = append(excludes, lang)
		slices.Sort(excludes)
	}
	a.changePreference(scope, settings.FormatOnSaveExclude, settings.FormatFormatOnSaveExclude(excludes))
	if a.formatter != nil {
		a.formatter.bump()
	}
}
