package app

import (
	"context"
	"log"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mte/internal/icontheme"
	"mte/internal/languages"
	"mte/internal/loc"
	"mte/internal/locpack"
	"mte/internal/osutil"
	"mte/internal/plugins"
	"mte/internal/settings"
	"mte/internal/theme"
)

type pluginUninstallRequest struct {
	pluginID   string
	pluginName string
	isDev      bool
	accept     func()
}

type pluginInputPrompt struct {
	title       string
	placeholder string
	initial     string
	submit      func(string)
	cancel      func()
}

type pluginManager struct {
	mu           sync.RWMutex
	configDir    string
	appVersion   string
	goos         string
	reg          *plugins.Registry
	locpacks     *locpack.Registry
	snippets     []snippetTemplate
	keywords     map[string][]string
	lspServers   []builtinLSPServer
	formatters   []builtinFormatter
	fixers       []builtinFormatter
	projectCache *plugins.ProjectFileCache

	revision         *ui.Signal[int]
	uninstallConfirm *ui.Signal[*pluginUninstallRequest]
	inputPrompt      *ui.Signal[*pluginInputPrompt]
	uiCtx            *ui.Context
	postFunc         func(func())

	iconMu      sync.RWMutex
	customIcons map[string]*ui.SVG

	bgMu      sync.Mutex
	nextBG    uint64
	bgCancels map[uint64]context.CancelFunc
	bgWG      sync.WaitGroup
	opMu      sync.Mutex
	reloadSeq atomic.Uint64

	// Optional test overrides for file/folder pickers.
	pickFolder func(title string, done func(string))
	pickZip    func(title string, done func(string))
}

func newPluginManager(configDir, appVersion, goos string, output *outputManager) *pluginManager {
	return newPluginManagerFromRegistry(nil, nil, configDir, appVersion, goos, output)
}

func newPluginManagerFromRegistry(preloaded *plugins.Registry, preloadedErrs []error, configDir, appVersion, goos string, output *outputManager) *pluginManager {
	if goos == "" {
		goos = runtime.GOOS
	}
	reg := preloaded
	errs := preloadedErrs
	if reg == nil {
		reg, errs = plugins.Load(configDir, appVersion, goos)
	}
	for _, err := range errs {
		log.Printf("plugin load: %v", err)
		if output != nil {
			output.log(outputChannelApp, outputLevelWarning, "plugin load: "+err.Error())
		}
	}
	pm := &pluginManager{
		configDir:        strings.TrimSpace(configDir),
		appVersion:       strings.TrimSpace(appVersion),
		goos:             goos,
		reg:              reg,
		projectCache:     plugins.NewProjectFileCache(3 * time.Second),
		revision:         ui.NewSignal(0),
		uninstallConfirm: ui.NewSignal[*pluginUninstallRequest](nil),
		inputPrompt:      ui.NewSignal[*pluginInputPrompt](nil),
		customIcons:      make(map[string]*ui.SVG),
		bgCancels:        make(map[uint64]context.CancelFunc),
	}
	pm.rebuildContributionsLocked(output)
	return pm
}

func (pm *pluginManager) bind(c *ui.Context) {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	pm.uiCtx = c
	pm.mu.Unlock()
}

func (pm *pluginManager) post(fn func()) {
	if pm == nil || fn == nil {
		return
	}
	pm.mu.RLock()
	c := pm.uiCtx
	postFn := pm.postFunc
	pm.mu.RUnlock()
	if postFn != nil {
		postFn(fn)
		return
	}
	if c != nil {
		c.Post(fn)
	}
	// Never run UI signal mutations directly on a background goroutine when no
	// UI context is bound (e.g. after window close or in headless tests).
}

func (pm *pluginManager) hasUI() bool {
	if pm == nil {
		return false
	}
	pm.mu.RLock()
	ok := pm.uiCtx != nil
	pm.mu.RUnlock()
	return ok
}

func (pm *pluginManager) bump() {
	if pm == nil || pm.revision == nil {
		return
	}
	pm.revision.Update(func(n int) int { return n + 1 })
}

func (pm *pluginManager) dialogOpen() bool {
	if pm == nil {
		return false
	}
	return pm.uninstallConfirm.Peek() != nil || pm.inputPrompt.Peek() != nil
}

func (pm *pluginManager) registry() *plugins.Registry {
	if pm == nil {
		return nil
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return pm.reg
}

func (pm *pluginManager) locpackRegistry() *locpack.Registry {
	if pm == nil {
		return nil
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return pm.locpacks
}

func (pm *pluginManager) snippetSnapshot() []snippetTemplate {
	if pm == nil {
		return nil
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return slices.Clone(pm.snippets)
}

func (pm *pluginManager) keywordsFor(langName string) []string {
	if pm == nil || langName == "" {
		return nil
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return slices.Clone(pm.keywords[langName])
}

func (pm *pluginManager) lspServerSnapshot() []builtinLSPServer {
	if pm == nil {
		return nil
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return slices.Clone(pm.lspServers)
}

func (pm *pluginManager) formatterSnapshot() []builtinFormatter {
	if pm == nil {
		return nil
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return slices.Clone(pm.formatters)
}

func (pm *pluginManager) fixerSnapshot() []builtinFormatter {
	if pm == nil {
		return nil
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return slices.Clone(pm.fixers)
}

func (pm *pluginManager) rebuildContributionsLocked(output *outputManager) {
	if pm == nil || pm.reg == nil {
		return
	}
	logWarn := func(prefix string, errs []error) {
		for _, err := range errs {
			log.Printf("%s: %v", prefix, err)
			if output != nil {
				output.log(outputChannelApp, outputLevelWarning, prefix+": "+err.Error())
			}
		}
	}

	// Localizations (dual source: plugins + <configDir>/locales/).
	lpInputs, locCollectErrs := pluginLocpackInputs(pm.reg)
	logWarn("plugin localization", locCollectErrs)
	lpReg, lpErrs := locpack.New(pm.configDir, lpInputs)
	logWarn("locpack load", lpErrs)
	pm.locpacks = lpReg
	if pm.configDir != "" || len(lpInputs) > 0 {
		if err := lpReg.ApplyTo(loc.Catalog); err != nil {
			logWarn("locpack apply", []error{err})
		}
	}

	// Snippets.
	snips, snipErrs := pm.reg.CollectSnippets()
	logWarn("plugin snippets", snipErrs)
	pm.snippets = make([]snippetTemplate, 0, len(snips))
	for _, s := range snips {
		pm.snippets = append(pm.snippets, snippetTemplate{
			Language: s.Language,
			Prefix:   s.Prefix,
			Body:     s.Body,
		})
	}

	// Completion keywords.
	pm.keywords = pm.reg.CollectKeywords()

	// Language servers, formatters, and fixers.
	pm.lspServers = nil
	pm.formatters = nil
	pm.fixers = nil
	for _, p := range pm.reg.EnabledPlugins() {
		pid := p.Manifest.ID
		for _, srv := range p.Manifest.Contributes.LanguageServers {
			res := srv.ResolvedForOS(pm.goos)
			if len(res.Command) == 0 {
				continue
			}
			ways := make([]lspInstallWay, 0, len(res.InstallWays))
			for _, w := range res.InstallWays {
				ways = append(ways, lspInstallWay{
					via:     w.Via,
					command: slices.Clone(w.Command),
					os:      slices.Clone(w.OS),
				})
			}
			pm.lspServers = append(pm.lspServers, builtinLSPServer{
				name:        res.Name,
				command:     slices.Clone(res.Command),
				languages:   slices.Clone(res.Languages),
				section:     res.Section,
				rootMarkers: slices.Clone(res.RootMarkers),
				localPaths:  slices.Clone(res.LocalPaths),
				auto:        res.EffectiveAuto(),
				auxiliary:   res.Auxiliary,
				versionArgs: slices.Clone(res.VersionArgs),
				installWays: ways,
				pluginID:    pid,
				initOptions: res.InitOptions,
				settings:    res.Settings,
				env:         plugins.SanitizePluginEnv(res.Env),
			})
		}
		pm.formatters = append(pm.formatters, convertPluginFormatters(pid, p.Dir, pm.goos, p.Manifest.Contributes.Formatters)...)
		pm.fixers = append(pm.fixers, convertPluginFormatters(pid, p.Dir, pm.goos, p.Manifest.Contributes.Fixers)...)
	}

	// Clear cached custom SVGs so dev plugin reloads pick up edited SVGs.
	pm.iconMu.Lock()
	clear(pm.customIcons)
	pm.iconMu.Unlock()
}

func convertPluginFormatters(pid, pluginDir, goos string, list []plugins.FormatterContribution) []builtinFormatter {
	if len(list) == 0 {
		return nil
	}
	out := make([]builtinFormatter, 0, len(list))
	for _, f := range list {
		res := f.ResolvedForOS(goos)
		if len(res.Command) == 0 {
			continue
		}
		out = append(out, builtinFormatter{
			name:           res.Name,
			command:        slices.Clone(res.Command),
			languages:      slices.Clone(res.Languages),
			configMarkers:  slices.Clone(res.ConfigMarkers),
			packageJSONKey: res.PackageJSONKey,
			pyprojectMark:  res.PyprojectMark,
			localPaths:     slices.Clone(res.LocalPaths),
			rootMarkers:    slices.Clone(res.RootMarkers),
			pluginID:       pid,
			pluginDir:      pluginDir,
			env:            plugins.SanitizePluginEnv(res.Env),
		})
	}
	return out
}

func pluginLocpackInputs(reg *plugins.Registry) ([]locpack.PluginPack, []error) {
	if reg == nil {
		return nil, nil
	}
	raw, errs := reg.CollectLocalizations()
	out := make([]locpack.PluginPack, 0, len(raw))
	for _, pl := range raw {
		out = append(out, locpack.PluginPack{
			PluginID: pl.PluginID,
			Locale:   pl.Locale,
			Label:    pl.Label,
			Fallback: pl.Fallback,
			FilePath: pl.FilePath,
		})
	}
	return out, errs
}

func pluginIconThemeEntries(reg *plugins.Registry, locale string) ([]icontheme.ExternalEntry, []error) {
	if reg == nil {
		return nil, nil
	}
	raw, errs := reg.CollectIconThemes(locale)
	out := make([]icontheme.ExternalEntry, 0, len(raw))
	for _, it := range raw {
		out = append(out, icontheme.ExternalEntry{
			Meta: icontheme.Meta{
				ID:         it.ID,
				Label:      it.Label,
				Kind:       icontheme.KindTheme,
				SourcePath: it.DirOrFile,
			},
			DirOrFile:   it.DirOrFile,
			JSONRelPath: it.JSONRelPath,
			IsArchive:   it.IsArchive,
		})
	}
	return out, errs
}

func (pm *pluginManager) collectThemeFiles() ([]theme.File, []error) {
	if pm == nil || pm.reg == nil {
		return nil, nil
	}
	return pm.reg.CollectThemes(i18n.Locale())
}

func (pm *pluginManager) collectIconThemeEntries() ([]icontheme.ExternalEntry, []error) {
	if pm == nil {
		return nil, nil
	}
	return pluginIconThemeEntries(pm.reg, i18n.Locale())
}

func (pm *pluginManager) collectLanguages() ([]languages.UserLanguageConfig, []error) {
	if pm == nil || pm.reg == nil {
		return nil, nil
	}
	return pm.reg.CollectLanguages()
}

func (pm *pluginManager) cancelAllBackground() {
	if pm == nil {
		return
	}
	pm.bgMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(pm.bgCancels))
	for id, fn := range pm.bgCancels {
		cancels = append(cancels, fn)
		delete(pm.bgCancels, id)
	}
	pm.bgMu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

const maxConcurrentPluginBG = 16

func (pm *pluginManager) tryTrackBackground(cancel context.CancelFunc) (uint64, bool) {
	pm.bgMu.Lock()
	if len(pm.bgCancels) >= maxConcurrentPluginBG {
		pm.bgMu.Unlock()
		return 0, false
	}
	pm.bgWG.Add(1)
	pm.nextBG++
	id := pm.nextBG
	pm.bgCancels[id] = cancel
	pm.bgMu.Unlock()
	return id, true
}

func (pm *pluginManager) untrackBackground(id uint64) {
	if pm == nil {
		return
	}
	pm.bgMu.Lock()
	delete(pm.bgCancels, id)
	pm.bgMu.Unlock()
	pm.bgWG.Done()
}

func (pm *pluginManager) waitBackground() {
	if pm == nil {
		return
	}
	pm.bgWG.Wait()
}

type pluginReloadSnapshot struct {
	reg        *plugins.Registry
	locpacks   *locpack.Registry
	snippets   []snippetTemplate
	keywords   map[string][]string
	lspServers []builtinLSPServer
	formatters []builtinFormatter
	fixers     []builtinFormatter
	themes     *theme.Registry
	iconThemes *icontheme.Registry
	langs      *languages.Registry
	warnings   []string
}

func buildPluginToolContributions(reg *plugins.Registry, goos string) ([]builtinLSPServer, []builtinFormatter, []builtinFormatter) {
	if reg == nil {
		return nil, nil, nil
	}
	var (
		lspServers []builtinLSPServer
		formatters []builtinFormatter
		fixers     []builtinFormatter
	)
	for _, p := range reg.EnabledPlugins() {
		pid := p.Manifest.ID
		for _, srv := range p.Manifest.Contributes.LanguageServers {
			res := srv.ResolvedForOS(goos)
			if len(res.Command) == 0 {
				continue
			}
			ways := make([]lspInstallWay, 0, len(res.InstallWays))
			for _, w := range res.InstallWays {
				ways = append(ways, lspInstallWay{
					via:     w.Via,
					command: slices.Clone(w.Command),
					os:      slices.Clone(w.OS),
				})
			}
			lspServers = append(lspServers, builtinLSPServer{
				name:        res.Name,
				command:     slices.Clone(res.Command),
				languages:   slices.Clone(res.Languages),
				section:     res.Section,
				rootMarkers: slices.Clone(res.RootMarkers),
				localPaths:  slices.Clone(res.LocalPaths),
				auto:        res.EffectiveAuto(),
				auxiliary:   res.Auxiliary,
				versionArgs: slices.Clone(res.VersionArgs),
				installWays: ways,
				pluginID:    pid,
				initOptions: res.InitOptions,
				settings:    res.Settings,
				env:         plugins.SanitizePluginEnv(res.Env),
			})
		}
		formatters = append(formatters, convertPluginFormatters(pid, p.Dir, goos, p.Manifest.Contributes.Formatters)...)
		fixers = append(fixers, convertPluginFormatters(pid, p.Dir, goos, p.Manifest.Contributes.Fixers)...)
	}
	return lspServers, formatters, fixers
}

// buildPluginReloadSnapshot performs all plugin/theme/icon/language/locpack
// disk I/O, validation, and active icon theme prewarming off the UI thread so
// applying a reload on the UI thread only swaps in-memory registries and updates
// signals without blocking on disk or archive decompression.
func buildPluginReloadSnapshot(configDir, appVersion, goos, locale string, warmIconThemeIDs []string) pluginReloadSnapshot {
	var snap pluginReloadSnapshot
	addWarns := func(prefix string, errs []error) {
		for _, err := range errs {
			snap.warnings = append(snap.warnings, prefix+": "+err.Error())
		}
	}

	reg, regErrs := plugins.Load(configDir, appVersion, goos)
	snap.reg = reg
	addWarns("plugin load", regErrs)

	lpInputs, locCollectErrs := pluginLocpackInputs(reg)
	addWarns("plugin localization", locCollectErrs)
	lpReg, lpErrs := locpack.New(configDir, lpInputs)
	addWarns("locpack load", lpErrs)
	snap.locpacks = lpReg

	snips, snipErrs := reg.CollectSnippets()
	addWarns("plugin snippets", snipErrs)
	snap.snippets = make([]snippetTemplate, 0, len(snips))
	for _, sn := range snips {
		snap.snippets = append(snap.snippets, snippetTemplate{
			Language: sn.Language,
			Prefix:   sn.Prefix,
			Body:     sn.Body,
		})
	}
	snap.keywords = reg.CollectKeywords()
	snap.lspServers, snap.formatters, snap.fixers = buildPluginToolContributions(reg, goos)

	pluginThemes, themeCollectErrs := reg.CollectThemes(locale)
	addWarns("plugin theme", themeCollectErrs)
	themes, themeErrs := theme.NewWithPlugins(configDir, pluginThemes)
	addWarns("theme load", themeErrs)
	snap.themes = themes

	pluginIcons, iconCollectErrs := pluginIconThemeEntries(reg, locale)
	addWarns("plugin icon theme load", iconCollectErrs)
	iconThemes, iconThemeErrs := icontheme.NewWithPlugins(configDir, materialArchive, pluginIcons)
	addWarns("icon theme load", iconThemeErrs)
	if iconThemes != nil {
		seen := make(map[string]bool, len(warmIconThemeIDs)+1)
		warm := func(id string) {
			if id == "" {
				id = icontheme.DefaultID
			}
			if seen[id] {
				return
			}
			seen[id] = true
			if _, ok := iconThemes.Lookup(id); ok {
				_, _, _ = iconThemes.Load(id)
			} else if !seen[icontheme.DefaultID] {
				seen[icontheme.DefaultID] = true
				_, _, _ = iconThemes.Load(icontheme.DefaultID)
			}
		}
		if len(warmIconThemeIDs) == 0 {
			warm(icontheme.DefaultID)
		} else {
			for _, id := range warmIconThemeIDs {
				warm(id)
			}
		}
	}
	snap.iconThemes = iconThemes

	pluginLangs, langCollectErrs := reg.CollectLanguages()
	addWarns("plugin language", langCollectErrs)
	langs, langErrs := languages.NewWithPlugins(configDir, pluginLangs)
	addWarns("language override", langErrs)
	snap.langs = langs

	return snap
}

func (a *app) pluginConfigDir() string {
	if a == nil {
		return ""
	}
	if dir := strings.TrimSpace(a.baseStore().Dir); dir != "" {
		return dir
	}
	if a.plugins != nil {
		return a.plugins.configDir
	}
	return ""
}

func (a *app) activeIconThemeIDs() []string {
	if a == nil {
		return nil
	}
	if a.manager != nil && len(a.manager.windows) > 0 {
		ids := make([]string, 0, len(a.manager.windows))
		for _, w := range a.manager.windows {
			if w != nil && !w.windowClosing.Load() && !w.tornDown.Load() {
				ids = append(ids, w.pref(iconTheme))
			}
		}
		if len(ids) > 0 {
			return ids
		}
	}
	return []string{a.pref(iconTheme)}
}

// reloadPlugins reloads all plugins from disk and refreshes every downstream
// registry (themes, icon themes, languages, localizations, snippets, keywords,
// LSP, formatters, keybindings) in place. When bound to a live UI, disk scanning
// runs on a background goroutine so the UI thread never blocks.
func (a *app) reloadPlugins() {
	a.reloadPluginsLocal(true)
}

func (a *app) reloadPluginsLocal(broadcast bool) {
	if a == nil || a.plugins == nil {
		return
	}
	pm := a.plugins
	cfgDir := a.pluginConfigDir()
	appVer := pm.appVersion
	goos := pm.goos
	locale := i18n.Locale()
	warmIcons := a.activeIconThemeIDs()
	seq := pm.reloadSeq.Add(1)

	if pm.hasUI() {
		go func() {
			pm.opMu.Lock()
			if pm.reloadSeq.Load() != seq {
				pm.opMu.Unlock()
				return
			}
			snap := buildPluginReloadSnapshot(cfgDir, appVer, goos, locale, warmIcons)
			pm.opMu.Unlock()
			pm.post(func() {
				if pm.reloadSeq.Load() != seq {
					return
				}
				a.applyPluginReloadSnapshot(snap, broadcast)
			})
		}()
		return
	}

	snap := buildPluginReloadSnapshot(cfgDir, appVer, goos, locale, warmIcons)
	a.applyPluginReloadSnapshot(snap, broadcast)
}

func (a *app) applyPluginReloadSnapshot(snap pluginReloadSnapshot, broadcast bool) {
	if a == nil || a.plugins == nil || snap.reg == nil {
		return
	}
	if a.windowClosing.Load() || a.tornDown.Load() {
		return
	}
	pm := a.plugins
	for _, msg := range snap.warnings {
		log.Printf("%s", msg)
		if a.output != nil {
			a.output.log(outputChannelApp, outputLevelWarning, msg)
		}
	}

	pm.mu.Lock()
	pm.reg = snap.reg
	pm.locpacks = snap.locpacks
	pm.snippets = snap.snippets
	pm.keywords = snap.keywords
	pm.lspServers = snap.lspServers
	pm.formatters = snap.formatters
	pm.fixers = snap.fixers
	pm.mu.Unlock()

	if snap.locpacks != nil && (pm.configDir != "" || len(snap.locpacks.All()) > 2) {
		if err := snap.locpacks.ApplyTo(loc.Catalog); err != nil {
			log.Printf("locpack apply: %v", err)
			if a.output != nil {
				a.output.log(outputChannelApp, outputLevelWarning, "locpack apply: "+err.Error())
			}
		}
	}

	pm.iconMu.Lock()
	clear(pm.customIcons)
	pm.iconMu.Unlock()

	if pm.projectCache != nil {
		pm.projectCache.Invalidate()
	}

	// 1. Apply rebuilt color themes (safe fallback if active plugin theme disappeared).
	if a.theme != nil && snap.themes != nil {
		a.theme.reg = snap.themes
	}
	if a.prefs != nil {
		if snap.themes != nil {
			a.prefs.themes = snap.themes
		}
		a.prefs.locpacks = snap.locpacks
		// If the active display language came from a disabled/removed plugin pack,
		// cleanly fall back to "system" so settings and UI stay consistent.
		// Only the initiating window persists settings.json (which broadcasts via
		// syncUserPreference); sibling windows update their local fallback in-memory.
		if curLang := a.pref(displayLanguage); curLang != "" && curLang != "system" && a.prefs.locpacks != nil {
			if _, ok := a.prefs.locpacks.Lookup(curLang); !ok {
				if broadcast && pm.hasUI() {
					a.changePreference(userScope, displayLanguage, "system")
				} else {
					next := maps.Clone(a.prefs.layers[userScope].Peek())
					if next == nil {
						next = settings.Values{}
					}
					delete(next, displayLanguage)
					a.prefs.layers[userScope].Set(next)
					if a.setLocale != nil {
						a.setLocale("")
					}
				}
			}
		}
	}
	if pm.hasUI() {
		a.applyTheme()
	} else if a.theme != nil {
		next := a.resolveCurrentTheme()
		if a.liquidGlassOn() {
			next = glassThemePalette(next, a.glassTintPercent())
		}
		a.theme.sig.Set(next)
	}

	// 2. Apply rebuilt icon themes (prewarmed off-thread -> zero disk I/O on UI thread).
	if a.iconTheme != nil && snap.iconThemes != nil {
		a.iconTheme.setRegistry(snap.iconThemes)
	}
	if a.prefs != nil && snap.iconThemes != nil {
		a.prefs.iconThemes = snap.iconThemes
	}
	a.applyIconTheme()

	// 3. Apply rebuilt languages registry and re-resolve open document languages.
	if snap.langs != nil {
		prevLangs := a.langs.Load()
		a.setRegistry(snap.langs)
		if a.prefs != nil {
			a.prefs.langs = snap.langs
		}
		a.refreshOpenDocumentLanguages(prevLangs)
	}

	// 4. Refresh plugin keybindings.
	a.refreshPluginKeybindings()

	// 5. Stop any LSP servers belonging to disabled/uninstalled plugins,
	//    then reconcile active documents.
	if a.lsp != nil {
		a.lsp.syncPluginServers(a)
		a.lsp.reconcile(a)
	}
	if a.formatter != nil {
		a.formatter.bump()
	}

	pm.bump()

	if broadcast && a.manager != nil {
		a.manager.syncPluginSnapshot(a, snap)
	}
}

func (a *app) refreshOpenDocumentLanguages(prevLangs *languages.Registry) {
	if a == nil {
		return
	}
	curLangs := a.langs.Load()
	if curLangs == nil {
		return
	}
	for d := range a.tabs.views {
		if d == nil || d.textModel == nil || d.edit == nil || d.buffer == nil {
			continue
		}
		cur := d.edit.Buffer.Language()
		var head string
		if d.path != "" {
			head = d.buffer.Slice(0, min(d.buffer.Len(), 512))
		}
		// Preserve a user's manual language choice when it differed from what
		// the previous registry auto-detected for this document.
		manualOverride := false
		if prevLangs != nil && d.path != "" {
			prevAuto := prevLangs.For(d.path)
			if prevAuto == nil {
				prevAuto = prevLangs.ForText(d.path, head)
			}
			if cur != prevAuto {
				manualOverride = true
			}
		}
		var nextLang *editor.Language
		if manualOverride {
			if cur != nil {
				nextLang = curLangs.Named(cur.Name)
			}
		} else {
			nextLang = curLangs.For(d.path)
			if nextLang == nil && d.path != "" {
				nextLang = curLangs.ForText(d.path, head)
			}
			if nextLang == nil && cur != nil {
				nextLang = curLangs.Named(cur.Name)
			}
		}
		d.edit.Buffer.SetLanguage(nextLang)
		if d.language != nil {
			d.language.Set(nextLang)
		}
		d.edit.Refresh()
	}
}

// runPluginMutation runs a plugin disk mutation (enable/disable, install, link,
// uninstall) followed by a full snapshot reload. When bound to a live UI, disk
// work is serialized off the UI thread via pm.opMu and applied via pm.post; in
// headless tests (!pm.hasUI), it executes synchronously.
func (a *app) runPluginMutation(mutate func(cfgDir string) (onSuccess func(), err error)) {
	if a == nil || a.plugins == nil || mutate == nil {
		return
	}
	pm := a.plugins
	cfgDir := a.pluginConfigDir()
	appVer := pm.appVersion
	goos := pm.goos
	warmIcons := a.activeIconThemeIDs()

	if pm.hasUI() {
		go func() {
			pm.opMu.Lock()
			onSuccess, err := mutate(cfgDir)
			if err != nil {
				pm.opMu.Unlock()
				pm.post(func() {
					a.notifyError("", loc.PluginsActionFailed(err.Error()), "")
				})
				return
			}
			seq := pm.reloadSeq.Add(1)
			snap := buildPluginReloadSnapshot(cfgDir, appVer, goos, i18n.Locale(), warmIcons)
			pm.opMu.Unlock()
			pm.post(func() {
				if pm.reloadSeq.Load() == seq {
					a.applyPluginReloadSnapshot(snap, true)
				}
				if onSuccess != nil {
					onSuccess()
				}
			})
		}()
		return
	}

	onSuccess, err := mutate(cfgDir)
	if err != nil {
		a.notifyError("", loc.PluginsActionFailed(err.Error()), "")
		return
	}
	seq := pm.reloadSeq.Add(1)
	snap := buildPluginReloadSnapshot(cfgDir, appVer, goos, i18n.Locale(), warmIcons)
	if pm.reloadSeq.Load() == seq {
		a.applyPluginReloadSnapshot(snap, true)
	}
	if onSuccess != nil {
		onSuccess()
	}
}

func (a *app) setPluginEnabled(id string, enabled bool) {
	if a == nil || a.plugins == nil || a.plugins.registry() == nil {
		return
	}
	a.runPluginMutation(func(_ string) (func(), error) {
		reg := a.plugins.registry()
		if reg == nil {
			return nil, nil
		}
		return nil, reg.SetEnabled(id, enabled)
	})
}

func (a *app) installPluginFromFolder(srcDir string) {
	if a == nil || a.plugins == nil {
		return
	}
	a.runPluginMutation(func(cfgDir string) (func(), error) {
		m, _, err := plugins.InstallFromDir(cfgDir, srcDir)
		if err != nil {
			return nil, err
		}
		return func() {
			a.notifyInfo("", loc.PluginsInstalledNotice(m.Name.Resolve(i18n.Locale())))
		}, nil
	})
}

func (a *app) installPluginFromZip(zipPath string) {
	if a == nil || a.plugins == nil {
		return
	}
	a.runPluginMutation(func(cfgDir string) (func(), error) {
		m, _, err := plugins.InstallFromZip(cfgDir, zipPath)
		if err != nil {
			return nil, err
		}
		return func() {
			a.notifyInfo("", loc.PluginsInstalledNotice(m.Name.Resolve(i18n.Locale())))
		}, nil
	})
}

func (a *app) linkDevPluginFolder(dir string) {
	if a == nil || a.plugins == nil {
		return
	}
	a.runPluginMutation(func(cfgDir string) (func(), error) {
		m, err := plugins.LinkDevDir(cfgDir, dir)
		if err != nil {
			return nil, err
		}
		return func() {
			a.notifyInfo("", loc.PluginsDevLinkedNotice(m.Name.Resolve(i18n.Locale())))
		}, nil
	})
}

func (a *app) uninstallPlugin(id, displayName string) {
	if a == nil || a.plugins == nil {
		return
	}
	if displayName == "" {
		displayName = id
	}
	a.runPluginMutation(func(cfgDir string) (func(), error) {
		if err := plugins.Uninstall(cfgDir, id); err != nil {
			return nil, err
		}
		return func() {
			a.notifyInfo("", loc.PluginsUninstalledNotice(displayName))
		}, nil
	})
}

func (a *app) promptPluginPickerMutation(opts mygo.OpenDialogOptions, mutate func(cfgDir, picked string) (func(), error)) {
	pm := a.plugins
	cfgDir := a.pluginConfigDir()
	appVer := pm.appVersion
	goos := pm.goos
	warmIcons := a.activeIconThemeIDs()
	go func() {
		paths, err := mygo.Dialog.Open(opts)
		if err != nil || len(paths) == 0 || paths[0] == "" {
			return
		}
		pm.opMu.Lock()
		onSuccess, mutErr := mutate(cfgDir, paths[0])
		if mutErr != nil {
			pm.opMu.Unlock()
			pm.post(func() {
				a.notifyError("", loc.PluginsActionFailed(mutErr.Error()), "")
			})
			return
		}
		seq := pm.reloadSeq.Add(1)
		snap := buildPluginReloadSnapshot(cfgDir, appVer, goos, i18n.Locale(), warmIcons)
		pm.opMu.Unlock()
		pm.post(func() {
			if pm.reloadSeq.Load() == seq {
				a.applyPluginReloadSnapshot(snap, true)
			}
			if onSuccess != nil {
				onSuccess()
			}
		})
	}()
}

func (a *app) promptInstallPluginFromFolder() {
	if a == nil || a.plugins == nil {
		return
	}
	if a.plugins.pickFolder != nil {
		a.plugins.pickFolder(loc.PluginsInstallFromFolder(), a.installPluginFromFolder)
		return
	}
	a.promptPluginPickerMutation(mygo.OpenDialogOptions{
		Parent:      a.win,
		Title:       loc.PluginsInstallFromFolder(),
		ButtonLabel: loc.Open(),
		Directory:   true,
	}, func(cfgDir, picked string) (func(), error) {
		m, _, err := plugins.InstallFromDir(cfgDir, picked)
		if err != nil {
			return nil, err
		}
		return func() {
			a.notifyInfo("", loc.PluginsInstalledNotice(m.Name.Resolve(i18n.Locale())))
		}, nil
	})
}

func (a *app) promptLoadDevPluginFolder() {
	if a == nil || a.plugins == nil {
		return
	}
	if a.plugins.pickFolder != nil {
		a.plugins.pickFolder(loc.PluginsLoadDevFolder(), a.linkDevPluginFolder)
		return
	}
	a.promptPluginPickerMutation(mygo.OpenDialogOptions{
		Parent:      a.win,
		Title:       loc.PluginsLoadDevFolder(),
		ButtonLabel: loc.Open(),
		Directory:   true,
	}, func(cfgDir, picked string) (func(), error) {
		m, err := plugins.LinkDevDir(cfgDir, picked)
		if err != nil {
			return nil, err
		}
		return func() {
			a.notifyInfo("", loc.PluginsDevLinkedNotice(m.Name.Resolve(i18n.Locale())))
		}, nil
	})
}

func (a *app) promptInstallPluginFromZip() {
	if a == nil || a.plugins == nil {
		return
	}
	if a.plugins.pickZip != nil {
		a.plugins.pickZip(loc.PluginsInstallFromZip(), a.installPluginFromZip)
		return
	}
	a.promptPluginPickerMutation(mygo.OpenDialogOptions{
		Parent:      a.win,
		Title:       loc.PluginsInstallFromZip(),
		ButtonLabel: loc.Open(),
		Filters:     []mygo.FileFilter{{Name: "ZIP Archive", Extensions: []string{"zip"}}},
	}, func(cfgDir, picked string) (func(), error) {
		m, _, err := plugins.InstallFromZip(cfgDir, picked)
		if err != nil {
			return nil, err
		}
		return func() {
			a.notifyInfo("", loc.PluginsInstalledNotice(m.Name.Resolve(i18n.Locale())))
		}, nil
	})
}

func (a *app) openPluginsFolder() {
	if a == nil || a.plugins == nil {
		return
	}
	reg := a.plugins.registry()
	if reg == nil {
		return
	}
	dir := reg.PluginsDir()
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o700)
	a.files.reveal(dir)
}

func (a *app) pluginUninstallDialog() {
	if a.plugins == nil {
		return
	}
	confirmDialog(a, a.plugins.uninstallConfirm, func(req *pluginUninstallRequest) confirmation {
		title := loc.PluginsConfirmUninstallTitle(req.pluginName)
		detail := loc.PluginsConfirmUninstallDetail()
		actionLabel := loc.PluginsUninstall()
		if req.isDev {
			title = loc.PluginsConfirmUnlinkTitle(req.pluginName)
			detail = loc.PluginsConfirmUnlinkDetail()
			actionLabel = loc.PluginsUnlink()
		}
		return confirmation{
			body: func() confirmBody {
				return confirmBody{
					message: title,
					detail:  detail,
					warning: true,
				}
			},
			action: actionLabel,
			accept: func() {
				if req.accept != nil {
					req.accept()
				}
			},
		}
	})
}

func (a *app) resolvePluginIcon(p *plugins.Plugin, iconSpec string) *ui.SVG {
	iconSpec = strings.TrimSpace(iconSpec)
	if iconSpec == "" {
		return nil
	}
	// 1. Check relative .svg file inside plugin directory.
	if p != nil && strings.HasSuffix(strings.ToLower(iconSpec), ".svg") {
		full, err := plugins.SafeRelPath(p.Dir, iconSpec)
		if err != nil {
			return nil
		}
		if a.plugins != nil {
			a.plugins.iconMu.RLock()
			cached, found := a.plugins.customIcons[full]
			a.plugins.iconMu.RUnlock()
			if found {
				return cached
			}
		}
		data, err := osutil.ReadRegularFileLimited(full, plugins.MaxAssetFileBytes)
		if err != nil {
			if a.plugins != nil {
				a.plugins.iconMu.Lock()
				a.plugins.customIcons[full] = nil
				a.plugins.iconMu.Unlock()
			}
			return nil
		}
		svg, err := ui.ParseSVG(data)
		if err != nil {
			if a.plugins != nil {
				a.plugins.iconMu.Lock()
				a.plugins.customIcons[full] = nil
				a.plugins.iconMu.Unlock()
			}
			return nil
		}
		if a.plugins != nil {
			a.plugins.iconMu.Lock()
			a.plugins.customIcons[full] = svg
			a.plugins.iconMu.Unlock()
		}
		return svg
	}
	// 2. Match any embedded Microsoft Codicon by name (e.g. "play", "terminal", "beaker").
	name := strings.TrimPrefix(strings.TrimSuffix(iconSpec, ".svg"), "codicons/")
	assetPath := "assets/codicons/" + name + ".svg"
	if _, err := uiIconsFS.ReadFile(assetPath); err == nil {
		return uiIcon("codicons/" + name).svg()
	}
	return nil
}

// pluginDisplayName returns the localized display name for pluginID, falling
// back to pluginID when unavailable.
func (a *app) pluginDisplayName(pluginID string) string {
	if a != nil && a.plugins != nil {
		if reg := a.plugins.registry(); reg != nil {
			if p := reg.Get(pluginID); p != nil {
				if name := strings.TrimSpace(p.Manifest.Name.Resolve(i18n.Locale())); name != "" {
					return name
				}
			}
		}
	}
	return pluginID
}

// Helper for current app version string.
func currentAppVersion() string {
	return strings.TrimSpace(mygo.App.Version())
}
