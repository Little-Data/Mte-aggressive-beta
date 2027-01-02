package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
	"mte/internal/osutil"
	"mte/internal/plugins"
)

func (a *app) currentGOOS() string {
	if a != nil && a.goos != "" {
		return a.goos
	}
	return runtime.GOOS
}

// resolveCommandProgram resolves a bare command name against env's PATH (not
// the parent GUI process's PATH) so macOS Finder launches and Windows .cmd/.bat
// wrappers work reliably, and resolves Windows powershell.exe from SystemRoot.
func resolveCommandProgram(prog string, env []string, goos string) string {
	if prog == "" || filepath.IsAbs(prog) {
		return prog
	}
	if goos == "windows" && strings.EqualFold(prog, "powershell.exe") {
		sysRoot := ""
		for _, entry := range env {
			if k, v, ok := strings.Cut(entry, "="); ok && strings.EqualFold(k, "SystemRoot") && v != "" {
				sysRoot = v
				break
			}
		}
		if sysRoot == "" {
			sysRoot = os.Getenv("SystemRoot")
		}
		if sysRoot != "" {
			cand := filepath.Join(sysRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
			if info, err := os.Stat(cand); err == nil && !info.IsDir() {
				return cand
			}
		}
	}
	if resolved, ok := findExecutableInPath(prog, env); ok {
		return resolved
	}
	return prog
}

func (a *app) pluginEvalContext(targetPath string) plugins.EvalContext {
	isGitRepo := false
	if a.git != nil && a.git.Peek() != nil {
		isGitRepo = true
	} else if a.scm.repo != nil && a.scm.repo.Peek() != "" {
		isGitRepo = true
	}
	ctx := plugins.EvalContext{
		WorkspaceRoot: a.root.Peek(),
		OS:            a.currentGOOS(),
		IsGitRepo:     isGitRepo,
	}
	if a.plugins != nil && a.plugins.projectCache != nil {
		ctx.ProjectFileExists = a.plugins.projectCache.Exists
	}
	d := ui.Untrack(a.current)
	if targetPath != "" {
		ctx.FilePath = targetPath
		if d != nil && d.path == targetPath && d.textModel != nil && d.language != nil {
			if lang := d.language.Peek(); lang != nil {
				ctx.Language = lang.Name
				ctx.LanguageID = lspLanguageID(lang, targetPath)
			}
		} else if reg := a.langs.Load(); reg != nil {
			if lang := reg.For(targetPath); lang != nil {
				ctx.Language = lang.Name
				ctx.LanguageID = lspLanguageID(lang, targetPath)
			}
		}
		if d != nil && d.path == targetPath && d.edit != nil {
			sel := ui.Untrack(d.edit.Selection)
			ctx.HasSelection = sel.Start() != sel.End()
		}
	} else if d != nil {
		ctx.FilePath = d.path
		if d.textModel != nil && d.language != nil {
			if lang := d.language.Peek(); lang != nil {
				ctx.Language = lang.Name
				ctx.LanguageID = lspLanguageID(lang, d.path)
			}
		}
		if d.edit != nil {
			sel := ui.Untrack(d.edit.Selection)
			ctx.HasSelection = sel.Start() != sel.End()
		}
	}
	return ctx
}

func (a *app) pluginTemplateVars(p *plugins.Plugin, targetPath string, inputs map[string]string) plugins.TemplateVars {
	vars := plugins.TemplateVars{
		Root:      a.root.Peek(),
		PluginDir: p.Dir,
		TabSize:   4,
		Inputs:    inputs,
	}
	d := a.current()
	if targetPath != "" {
		vars.File = targetPath
		if info, err := os.Stat(targetPath); err == nil && info.IsDir() {
			vars.Dir = targetPath
		} else {
			vars.Dir = filepath.Dir(targetPath)
		}
	} else if d != nil {
		vars.File = d.path
		if d.path != "" {
			vars.Dir = filepath.Dir(d.path)
		}
	}
	if d != nil && d.edit != nil && (targetPath == "" || d.path == targetPath) {
		pos := d.edit.CursorPos()
		vars.Line = pos.Line + 1
		vars.Selection = d.edit.SelectedText()
		if d.indent != nil {
			if w := d.indent.Peek().Width; w > 0 {
				vars.TabSize = w
			}
		}
	}
	return vars
}

func (a *app) findPluginCommand(fullID string) (*plugins.Plugin, plugins.CommandContribution, bool) {
	if a == nil || a.plugins == nil {
		return nil, plugins.CommandContribution{}, false
	}
	reg := a.plugins.registry()
	if reg == nil {
		return nil, plugins.CommandContribution{}, false
	}
	for _, p := range reg.EnabledPlugins() {
		for _, cmd := range p.Manifest.Contributes.Commands {
			if plugins.FullCommandID(p.ID(), cmd.ID) == fullID {
				return p, cmd, true
			}
		}
	}
	return nil, plugins.CommandContribution{}, false
}

func (a *app) matchPluginCommandForKey(fullIDs []string) (*plugins.Plugin, plugins.CommandContribution, bool) {
	ctx := a.pluginEvalContext("")
	for _, fullID := range fullIDs {
		p, cmd, ok := a.findPluginCommand(fullID)
		if ok && cmd.When.Matches(ctx) {
			return p, cmd, true
		}
	}
	return nil, plugins.CommandContribution{}, false
}

func (a *app) runPluginCommandByFullID(fullID string) bool {
	p, cmd, ok := a.findPluginCommand(fullID)
	if !ok {
		return false
	}
	ctx := a.pluginEvalContext("")
	if !cmd.When.Matches(ctx) {
		return false
	}
	a.runPluginCommand(p, cmd, "")
	return true
}

// checkPluginCommandTrust verifies single-layer Workspace Trust for both the
// active workspace root (if any) and the target file's directory (when outside
// the workspace root). Returns (untrustedRoot, trusted).
func (a *app) checkPluginCommandTrust(targetPath string) (string, bool) {
	wsRoot := a.root.Peek()
	fileForTrust := targetPath
	if fileForTrust == "" {
		if d := a.current(); d != nil {
			fileForTrust = d.path
		}
	}
	fileDir := ""
	if fileForTrust != "" {
		if info, err := os.Stat(fileForTrust); err == nil && info.IsDir() {
			fileDir = fileForTrust
		} else {
			fileDir = filepath.Dir(fileForTrust)
		}
	}
	if wsRoot == "" {
		if !a.isWorkspaceTrusted(fileDir) {
			return fileDir, false
		}
		return "", true
	}
	if !a.isWorkspaceTrusted(wsRoot) {
		return wsRoot, false
	}
	if fileDir != "" && !pathInside(fileDir, wsRoot) && !a.isWorkspaceTrusted(fileDir) {
		return fileDir, false
	}
	return "", true
}

func (a *app) runPluginCommand(p *plugins.Plugin, cmd plugins.CommandContribution, targetPath string) {
	if a == nil || a.plugins == nil || p == nil {
		return
	}
	resolved := cmd.ResolvedForOS(a.currentGOOS())
	if len(resolved.Command) == 0 {
		return
	}
	if err := plugins.ValidateProgramName(resolved.Command[0]); err != nil {
		a.notifyError("", loc.PluginsActionFailed(err.Error()), "")
		return
	}
	pluginName := p.Manifest.Name.Resolve(i18n.Locale())
	if pluginName == "" {
		pluginName = p.ID()
	}

	// Single security boundary: Workspace Trust. Both the workspace root and
	// any external target file directory must be trusted before execution.
	if untrustedRoot, ok := a.checkPluginCommandTrust(targetPath); !ok {
		a.notifyWarn("", loc.PluginsRestrictedWorkspace(pluginName))
		if untrustedRoot != "" {
			a.promptWorkspaceTrust(untrustedRoot)
		}
		return
	}

	wasRegistered := false
	if reg := a.plugins.registry(); reg != nil && reg.Get(p.ID()) != nil {
		wasRegistered = true
	}
	a.runPluginCommandApproved(p, resolved, targetPath, wasRegistered)
}

func (a *app) runPluginCommandApproved(p *plugins.Plugin, cmd plugins.CommandContribution, targetPath string, wasRegistered bool) {
	keys := plugins.ExtractInputKeys(cmd.Command, cmd.Cwd, cmd.Env)
	if len(keys) == 0 {
		a.saveAndExecutePluginCommand(p, cmd, targetPath, nil, wasRegistered)
		return
	}
	inputsByKey := make(map[string]plugins.InputContribution, len(p.Manifest.Contributes.Inputs))
	for _, inp := range p.Manifest.Contributes.Inputs {
		inputsByKey[inp.Key] = inp
	}
	collected := make(map[string]string, len(keys))
	var askNext func(idx int)
	askNext = func(idx int) {
		if idx >= len(keys) {
			a.saveAndExecutePluginCommand(p, cmd, targetPath, collected, wasRegistered)
			return
		}
		key := keys[idx]
		inp, ok := inputsByKey[key]
		if !ok {
			collected[key] = ""
			askNext(idx + 1)
			return
		}
		locale := i18n.Locale()
		title := inp.Title.Resolve(locale)
		if title == "" {
			title = inp.Key
		}
		if len(inp.Options) > 0 {
			items := make([]pickItem, 0, len(inp.Options))
			for _, opt := range inp.Options {
				lbl := opt.Label.Resolve(locale)
				if lbl == "" {
					lbl = opt.Value
				}
				items = append(items, pickItem{
					ID:     opt.Value,
					Title:  lbl,
					Detail: opt.Detail.Resolve(locale),
				})
			}
			a.showPicker(&statusPicker{
				title:   title,
				items:   items,
				initial: inp.Default,
				choose: func(val string) {
					collected[key] = val
					askNext(idx + 1)
				},
			})
			return
		}
		a.plugins.inputPrompt.Set(&pluginInputPrompt{
			title:       title,
			placeholder: inp.Placeholder.Resolve(locale),
			initial:     inp.Default,
			submit: func(val string) {
				collected[key] = val
				askNext(idx + 1)
			},
		})
	}
	askNext(0)
}

func (a *app) saveAndExecutePluginCommand(p *plugins.Plugin, cmd plugins.CommandContribution, targetPath string, inputs map[string]string, wasRegistered bool) {
	execNow := func() {
		a.executePluginCommand(p, cmd, targetPath, inputs, wasRegistered)
	}
	switch cmd.Save {
	case "file":
		var targetDoc *document
		if targetPath != "" {
			for d := range a.tabs.views {
				if d != nil && d.path == targetPath {
					targetDoc = d
					break
				}
			}
		}
		if targetDoc == nil {
			targetDoc = a.current()
		}
		if targetDoc != nil && targetDoc.dirty() && targetDoc.canSave() {
			a.saveDocuments([]*document{targetDoc}, execNow)
			return
		}
	case "all":
		var dirty []*document
		seen := make(map[*textModel]bool)
		for d := range a.tabs.views {
			if d != nil && d.dirty() && d.canSave() {
				if d.textModel != nil {
					if seen[d.textModel] {
						continue
					}
					seen[d.textModel] = true
				}
				dirty = append(dirty, d)
			}
		}
		if len(dirty) > 0 {
			a.saveDocuments(dirty, execNow)
			return
		}
	}
	execNow()
}

func (a *app) executePluginCommand(p *plugins.Plugin, cmd plugins.CommandContribution, targetPath string, inputs map[string]string, wasRegistered bool) {
	if len(cmd.Command) == 0 || plugins.ValidateProgramName(cmd.Command[0]) != nil {
		return
	}
	// Re-verify Workspace Trust and plugin active state after any async input
	// prompts or document saves so revoked trust or disabled/uninstalled plugins
	// never run.
	if a.plugins != nil && p != nil {
		if reg := a.plugins.registry(); reg != nil {
			cur := reg.Get(p.ID())
			if cur == nil {
				if wasRegistered {
					return
				}
			} else if !cur.Active() {
				return
			}
		}
	}
	if untrustedRoot, ok := a.checkPluginCommandTrust(targetPath); !ok {
		pluginName := p.Manifest.Name.Resolve(i18n.Locale())
		if pluginName == "" {
			pluginName = p.ID()
		}
		a.notifyWarn("", loc.PluginsRestrictedWorkspace(pluginName))
		if untrustedRoot != "" {
			a.promptWorkspaceTrust(untrustedRoot)
		}
		return
	}

	vars := a.pluginTemplateVars(p, targetPath, inputs)
	expandedEnv := plugins.ExpandEnv(plugins.SanitizePluginEnv(cmd.Env), vars)
	var argv []string
	if cmd.Shell {
		// Pass dynamic placeholder values via POSIX positional args or Windows
		// delayed-expansion env vars to prevent shell injection under any quoting.
		var shellExtraEnv map[string]string
		argv, shellExtraEnv = plugins.BuildShellCommand(cmd.Command, vars, a.currentGOOS())
		if len(shellExtraEnv) > 0 {
			if expandedEnv == nil {
				expandedEnv = make(map[string]string, len(shellExtraEnv))
			}
			for k, v := range shellExtraEnv {
				expandedEnv[k] = v
			}
		}
	} else {
		argv = append([]string{cmd.Command[0]}, plugins.ExpandArgs(cmd.Command[1:], vars)...)
	}
	cwd := strings.TrimSpace(plugins.ExpandString(cmd.Cwd, vars))
	if cwd == "" {
		if vars.Dir != "" {
			cwd = vars.Dir
		} else {
			cwd = vars.Root
		}
	}
	if cwd != "" && !a.isWorkspaceTrusted(cwd) {
		pluginName := p.Manifest.Name.Resolve(i18n.Locale())
		if pluginName == "" {
			pluginName = p.ID()
		}
		a.notifyWarn("", loc.PluginsRestrictedWorkspace(pluginName))
		a.promptWorkspaceTrust(cwd)
		return
	}

	locale := i18n.Locale()
	title := cmd.Title.Resolve(locale)
	if title == "" {
		title = cmd.ID
	}
	pluginName := p.Manifest.Name.Resolve(locale)
	if pluginName == "" {
		pluginName = p.ID()
	}

	var envFunc func() []string
	if a.formatter != nil && a.formatter.envFunc != nil {
		envFunc = a.formatter.envFunc
	}
	if cmd.RunIn == "background" {
		a.runBackgroundPluginCommand(p.ID(), pluginName, title, cwd, argv, expandedEnv, envFunc)
		return
	}
	baseEnv := loginShellEnv()
	if envFunc != nil {
		baseEnv = envFunc()
	}
	mergedEnv := mergeEnv(baseEnv, expandedEnv)
	a.runTerminalCommand(cwd, title, argv, mergedEnv, nil)
}

func (a *app) runBackgroundPluginCommand(pluginID, pluginName, title, cwd string, argv []string, envOverrides map[string]string, envFunc func() []string) {
	chID := "plugin:" + pluginID
	if a.output != nil {
		a.output.ensureChannel(outputChannelMeta{
			id:   chID,
			name: pluginName,
			kind: outputKindGeneral,
		})
		a.output.log(chID, outputLevelInfo, "$ "+strings.Join(argv, " "))
		a.showOutputChannel(chID)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var bgID uint64
	if a.plugins != nil {
		var ok bool
		bgID, ok = a.plugins.tryTrackBackground(cancel)
		if !ok {
			cancel()
			a.notifyWarn("", loc.PluginsCommandFailed(title, "too many concurrent background plugin commands"))
			return
		}
	}
	post := func(fn func()) {
		if a.plugins != nil {
			a.plugins.post(fn)
		} else {
			fn()
		}
	}

	go func() {
		defer func() {
			cancel()
			if a.plugins != nil {
				a.plugins.untrackBackground(bgID)
			}
		}()

		baseEnv := loginShellEnv()
		if envFunc != nil {
			baseEnv = envFunc()
		}
		env := mergeEnv(baseEnv, envOverrides)

		prog := resolveCommandProgram(argv[0], env, a.currentGOOS())
		ec := exec.CommandContext(ctx, prog, argv[1:]...)
		if cwd != "" {
			ec.Dir = cwd
		}
		if len(env) > 0 {
			ec.Env = env
		}
		ec.WaitDelay = 3 * time.Second
		osutil.HideWindow(ec)
		osutil.PrepareProcessGroup(ec)

		stdout, err := ec.StdoutPipe()
		if err != nil {
			if a.output != nil {
				a.output.logBackground(chID, outputLevelError, err.Error())
			}
			post(func() { a.notifyError("", loc.PluginsCommandFailed(title, err.Error()), "") })
			return
		}
		stderr, err := ec.StderrPipe()
		if err != nil {
			if a.output != nil {
				a.output.logBackground(chID, outputLevelError, err.Error())
			}
			post(func() { a.notifyError("", loc.PluginsCommandFailed(title, err.Error()), "") })
			return
		}
		if err := ec.Start(); err != nil {
			if a.output != nil {
				a.output.logBackground(chID, outputLevelError, err.Error())
			}
			post(func() { a.notifyError("", loc.PluginsCommandFailed(title, err.Error()), "") })
			return
		}

		const maxStreamLineBytes = 256 << 10
		var wg sync.WaitGroup
		stream := func(r io.Reader, lvl outputLevel) {
			defer wg.Done()
			br := bufio.NewReaderSize(r, 4096)
			var lineBuf []byte
			truncated := false
			flush := func() {
				if len(lineBuf) == 0 && !truncated {
					return
				}
				msg := string(lineBuf)
				if truncated {
					msg += " …(truncated)"
				}
				if a.output != nil {
					a.output.logBackground(chID, lvl, msg)
				}
				lineBuf = lineBuf[:0]
				truncated = false
			}
			for {
				frag, isPrefix, readErr := br.ReadLine()
				if len(frag) > 0 && !truncated {
					rem := maxStreamLineBytes - len(lineBuf)
					if len(frag) > rem {
						lineBuf = append(lineBuf, frag[:rem]...)
						truncated = true
					} else {
						lineBuf = append(lineBuf, frag...)
					}
				}
				if !isPrefix {
					flush()
				}
				if readErr != nil {
					flush()
					return
				}
			}
		}
		wg.Add(2)
		go stream(stdout, outputLevelInfo)
		go stream(stderr, outputLevelWarning)
		wg.Wait()

		waitErr := ec.Wait()
		if ctx.Err() != nil {
			return
		}
		if waitErr != nil {
			if a.output != nil {
				a.output.logBackground(chID, outputLevelError, fmt.Sprintf("exit: %v", waitErr))
			}
			post(func() { a.notifyError("", loc.PluginsCommandFailed(title, waitErr.Error()), "") })
			return
		}
		if a.output != nil {
			a.output.logBackground(chID, outputLevelInfo, "done")
		}
		post(func() { a.notifyInfo("", loc.PluginsCommandFinished(title)) })
	}()
}

// pluginInputDialog renders the text prompt modal for {input.<key>} values.
func (a *app) pluginInputDialog() {
	if a.plugins == nil {
		return
	}
	ui.DynamicOn(a.plugins.inputPrompt.Get, func(p *pluginInputPrompt) {
		if p == nil {
			return
		}
		open := ui.NewSignal(true)
		submitted := false
		a.quickPickPanel(open, p.title, func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(6)).Children(func() {
				value := ui.NewSignal(p.initial)
				ui.TextInputBase(value).Placeholder(p.placeholder).OnSubmit(func() {
					submitted = true
					text := value.Peek()
					open.Set(false)
					if a.plugins.inputPrompt.Peek() == p {
						a.plugins.inputPrompt.Set(nil)
					}
					if p.submit != nil {
						p.submit(text)
					}
				}).Label(p.title).Style(a.themeStyle(tpPickInput)).FocusRing(false).Focus()
			})
		})
		ui.Watch(open.Get, func(shown, _ bool) {
			if !shown && a.plugins.inputPrompt.Peek() == p {
				a.plugins.inputPrompt.Set(nil)
				if !submitted && p.cancel != nil {
					p.cancel()
				}
			}
		})
	})
}

// appendPluginCommands appends matching enabled plugin commands to the Command Palette.
func (a *app) appendPluginCommands(cmds *commandList) {
	if a == nil || a.plugins == nil || a.plugins.reg == nil {
		return
	}
	a.plugins.revision.Get()
	ctx := a.pluginEvalContext("")
	locale := i18n.Locale()
	for _, p := range a.plugins.reg.EnabledPlugins() {
		p := p
		group := p.Manifest.Name.Resolve(locale)
		if group == "" {
			group = p.ID()
		}
		for _, cmd := range p.Manifest.Contributes.Commands {
			cmd := cmd
			if !cmd.When.Matches(ctx) {
				continue
			}
			title := cmd.Title.Resolve(locale)
			if title == "" {
				title = cmd.ID
			}
			fullID := plugins.FullCommandID(p.ID(), cmd.ID)
			aliases := strings.Join(append([]string{p.ID(), cmd.ID, fullID}, cmd.Title.AllTexts()...), " ")
			cmds.addWithID(fullID, group, title, aliases, a.keys.text(fullID), func() {
				a.runPluginCommand(p, cmd, "")
			})
		}
	}
}

// hasPluginMenus reports whether any enabled plugin registers a menu entry for location.
func (a *app) hasPluginMenus(location string) bool {
	if a == nil || a.plugins == nil || a.plugins.reg == nil {
		return false
	}
	for _, p := range a.plugins.reg.EnabledPlugins() {
		for _, item := range p.Manifest.Contributes.Menus {
			if slices.Contains(item.Locations, location) {
				return true
			}
		}
	}
	return false
}

// appendPluginMenus appends matching plugin menu items for location ("editor",
// "explorerFile", "explorerDir", "tab", "git") to m. When needSep is true, a
// separator is inserted before the first appended plugin item.
func (a *app) appendPluginMenus(m *ui.Menu, location, targetPath string, needSep bool) {
	if a == nil || m == nil || a.plugins == nil || a.plugins.reg == nil {
		return
	}
	ctx := a.pluginEvalContext(targetPath)
	locale := i18n.Locale()
	addedSep := !needSep
	for _, p := range a.plugins.reg.EnabledPlugins() {
		p := p
		cmdByID := make(map[string]plugins.CommandContribution, len(p.Manifest.Contributes.Commands))
		for _, c := range p.Manifest.Contributes.Commands {
			cmdByID[c.ID] = c
		}
		for _, entry := range p.Manifest.Contributes.Menus {
			if !slices.Contains(entry.Locations, location) {
				continue
			}
			cmd, ok := cmdByID[entry.Command]
			if !ok {
				continue
			}
			if !cmd.When.Matches(ctx) || !entry.When.Matches(ctx) {
				continue
			}
			if !addedSep {
				m.Separator()
				addedSep = true
			}
			title := cmd.Title.Resolve(locale)
			if title == "" {
				title = cmd.ID
			}
			fullID := plugins.FullCommandID(p.ID(), cmd.ID)
			it := m.Item(title)
			if hint := a.keys.text(fullID); hint != "" {
				it.Trailing(hint)
			}
			it.OnClick(func() {
				a.runPluginCommand(p, cmd, targetPath)
			})
		}
	}
}

type pluginButtonEntry struct {
	key    string
	plugin *plugins.Plugin
	cmd    plugins.CommandContribution
	btn    plugins.ButtonContribution
	title  string
	icon   *ui.SVG
}

func (a *app) matchingPluginButtons(location, targetPath string) []pluginButtonEntry {
	if a == nil || a.plugins == nil || a.plugins.reg == nil {
		return nil
	}
	ctx := a.pluginEvalContext(targetPath)
	locale := i18n.Locale()
	var out []pluginButtonEntry
	for _, p := range a.plugins.reg.EnabledPlugins() {
		cmdByID := make(map[string]plugins.CommandContribution, len(p.Manifest.Contributes.Commands))
		for _, c := range p.Manifest.Contributes.Commands {
			cmdByID[c.ID] = c
		}
		for i, btn := range p.Manifest.Contributes.Buttons {
			if btn.Location != location {
				continue
			}
			cmd, ok := cmdByID[btn.Command]
			if !ok {
				continue
			}
			if !cmd.When.Matches(ctx) || !btn.When.Matches(ctx) {
				continue
			}
			title := btn.Title.Resolve(locale)
			if title == "" {
				title = cmd.Title.Resolve(locale)
			}
			if title == "" {
				title = cmd.ID
			}
			out = append(out, pluginButtonEntry{
				key:    fmt.Sprintf("%s:%s:%d", p.ID(), btn.Command, i),
				plugin: p,
				cmd:    cmd,
				btn:    btn,
				title:  title,
				icon:   a.resolvePluginIcon(p, btn.Icon),
			})
		}
	}
	return out
}

func (a *app) hasPluginButtons(location string) bool {
	if a == nil || a.plugins == nil || a.plugins.reg == nil {
		return false
	}
	for _, p := range a.plugins.reg.EnabledPlugins() {
		for _, btn := range p.Manifest.Contributes.Buttons {
			if btn.Location == location {
				return true
			}
		}
	}
	return false
}

func (a *app) pluginTabBarButtons(d *document) {
	if a == nil || a.plugins == nil {
		return
	}
	ui.DynamicOn(func() string {
		rev := a.plugins.revision.Get()
		if !a.hasPluginButtons("tabBar") {
			return ""
		}
		root := a.root.Get()
		isGit := (a.git != nil && a.git.Get() != nil) || (a.scm.repo != nil && a.scm.repo.Get() != "")
		langName := ""
		docPath := ""
		hasSel := false
		if d != nil {
			docPath = d.path
			if d.textModel != nil && d.language != nil {
				if l := d.language.Get(); l != nil {
					langName = l.Name
				}
			}
			if d.edit != nil {
				sel := d.edit.Selection()
				hasSel = sel.Start() != sel.End()
			}
		}
		return fmt.Sprintf("%d|%s|%s|%s|%t|%t", rev, root, docPath, langName, hasSel, isGit)
	}, func(key string) {
		if key == "" {
			return
		}
		targetPath := ""
		if d != nil {
			targetPath = d.path
		}
		for _, item := range a.matchingPluginButtons("tabBar", targetPath) {
			item := item
			fullID := plugins.FullCommandID(item.plugin.ID(), item.cmd.ID)
			btn := ui.ButtonBase().Style(tool).KeepFocus().Label(item.title).
				Tooltip(a.keys.hint(item.title, fullID)).
				OnClick(func() { a.runPluginCommand(item.plugin, item.cmd, targetPath) })
			btn.Children(func() {
				if item.icon != nil {
					ui.Icon(item.icon).Style(s.Width(16), s.Height(16), s.NoShrink(true))
				} else {
					icon(videoPlayIcon, 15)
				}
			})
		}
	})
}

func (a *app) pluginStatusBarButtons() {
	if a == nil || a.plugins == nil {
		return
	}
	ui.DynamicOn(func() string {
		rev := a.plugins.revision.Get()
		if !a.hasPluginButtons("statusBar") {
			return ""
		}
		root := a.root.Get()
		isGit := (a.git != nil && a.git.Get() != nil) || (a.scm.repo != nil && a.scm.repo.Get() != "")
		langName := ""
		path := ""
		hasSel := false
		if view := a.tabs.mainCurrentView(); view.doc != nil {
			path = view.doc.path
			if view.doc.textModel != nil && view.doc.language != nil {
				if l := view.doc.language.Get(); l != nil {
					langName = l.Name
				}
			}
			if view.doc.edit != nil {
				sel := view.doc.edit.Selection()
				hasSel = sel.Start() != sel.End()
			}
		}
		return fmt.Sprintf("%d|%s|%s|%s|%t|%t", rev, root, path, langName, hasSel, isGit)
	}, func(key string) {
		if key == "" {
			return
		}
		for _, item := range a.matchingPluginButtons("statusBar", "") {
			item := item
			fullID := plugins.FullCommandID(item.plugin.ID(), item.cmd.ID)
			ui.ButtonBase().Style(a.themeStyle(tpStatusAction), s.Gap(4)).KeepFocus().
				Label(item.title).Tooltip(a.keys.hint(item.title, fullID)).
				OnClick(func() { a.runPluginCommand(item.plugin, item.cmd, "") }).
				Children(func() {
					if item.icon != nil {
						ui.Icon(item.icon).Style(s.Width(13), s.Height(13), s.NoShrink(true))
					}
					ui.Text(item.title).Style(s.NoWrap(true))
				})
		}
	})
}

// pluginKeySpecs returns keySpec entries for all enabled plugin commands so they
// appear in the Keyboard Shortcuts UI and can be customized or unbound by users.
func (a *app) pluginKeySpecs() []keySpec {
	if a == nil || a.plugins == nil {
		return nil
	}
	reg := a.plugins.registry()
	if reg == nil {
		return nil
	}
	locale := i18n.Locale()
	var specs []keySpec
	for _, p := range reg.EnabledPlugins() {
		group := p.Manifest.Name.Resolve(locale)
		if group == "" {
			group = p.ID()
		}
		for _, cmd := range p.Manifest.Contributes.Commands {
			fullID := plugins.FullCommandID(p.ID(), cmd.ID)
			title := cmd.Title.Resolve(locale)
			if title == "" {
				title = cmd.ID
			}
			var defaults []hotkey
			for _, rawKey := range p.Manifest.Contributes.Keybindings[cmd.ID] {
				if h, ok := parseHotkey(rawKey); ok && validBinding(fullID, h) {
					defaults = append(defaults, h)
				}
			}
			aliases := strings.Join(append([]string{p.ID(), cmd.ID, fullID}, cmd.Title.AllTexts()...), " ")
			specs = append(specs, keySpec{
				id:       fullID,
				group:    group,
				title:    title,
				when:     loc.Workbench(),
				aliases:  aliases,
				defaults: defaults,
			})
		}
	}
	return specs
}

func (a *app) refreshPluginKeybindings() {
	if a == nil || a.keys == nil {
		return
	}
	if a.keys.setPluginSpecs(a.pluginKeySpecs()) {
		a.keys.version.Set(a.keys.version.Peek() + 1)
	}
}
