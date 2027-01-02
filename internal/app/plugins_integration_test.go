package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mte/internal/icontheme"
	"mte/internal/languages"
	"mte/internal/loc"
	"mte/internal/locpack"
	"mte/internal/plugins"
	"mte/internal/settings"
	"mte/internal/theme"
)

func writeSampleFullPlugin(t *testing.T, dir string) {
	t.Helper()
	for _, sub := range []string{"themes", "icon-themes", "languages", "snippets", "locales"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite := func(rel, content string) {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("themes/acme-dark.json", `{
		"id": "acme-dark",
		"name": "Acme Dark",
		"type": "dark",
		"colors": { "editor.background": "#121314" }
	}`)
	mustWrite("icon-themes/acme-icons.json", `{
		"iconDefinitions": {
			"_file": { "iconPath": "./file.svg" }
		},
		"file": "_file"
	}`)
	mustWrite("icon-themes/file.svg", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><rect width="16" height="16"/></svg>`)
	mustWrite("languages/acme.json", `{
		"name": "AcmeLang",
		"extensions": [".acme"],
		"lineComment": "#"
	}`)
	mustWrite("snippets/acme.json", `[
		{ "language": "Go", "prefix": "acmesnip", "body": "fmt.Println(${1:msg})$0" }
	]`)
	mustWrite("locales/ja.json", `{
		"settings": "設定",
		"displayLanguage": "表示言語"
	}`)

	manifest := map[string]any{
		"id":          "acme.full-pack",
		"name":        map[string]string{"zh-Hans": "Acme 全能包", "en": "Acme Full Pack"},
		"version":     "1.0.0",
		"description": map[string]string{"zh-Hans": "测试插件", "en": "Test plugin"},
		"author":      "Acme",
		"contributes": map[string]any{
			"themes":        []map[string]any{{"path": "themes/acme-dark.json"}},
			"iconThemes":    []map[string]any{{"id": "acme.icons", "label": "Acme Icons", "path": "icon-themes/acme-icons.json"}},
			"languages":     []map[string]any{{"path": "languages/acme.json"}},
			"localizations": []map[string]any{{"locale": "ja", "label": "日本語", "fallback": "en", "path": "locales/ja.json"}},
			"snippets":      []map[string]any{{"path": "snippets/acme.json"}},
			"keywords":      map[string][]string{"Go": {"acmekeyword"}},
			"inputs": []map[string]any{
				{"key": "msg", "title": "Message", "default": "hello"},
			},
			"commands": []map[string]any{
				{
					"id":      "echoTerm",
					"title":   map[string]string{"zh-Hans": "终端回显", "en": "Echo In Terminal"},
					"command": []string{"echo", "{input.msg}", "{file}"},
					"cwd":     "{root}",
					"runIn":   "terminal",
					"when":    map[string]any{"extensions": []string{".go"}},
				},
				{
					"id":      "bgPrint",
					"title":   "Background Print",
					"command": []string{"echo", "bg-ok"},
					"cwd":     "{root}",
					"runIn":   "background",
				},
			},
			"menus": []map[string]any{
				{"command": "echoTerm", "locations": []string{"editor", "tab", "explorerFile"}},
			},
			"buttons": []map[string]any{
				{"command": "echoTerm", "location": "tabBar", "icon": "play"},
				{"command": "bgPrint", "location": "statusBar", "icon": "terminal"},
			},
			"keybindings": map[string][]string{
				"echoTerm": {"Ctrl+Alt+N", "CmdOrCtrl+F"}, // CmdOrCtrl+F collides with built-in editor.find; built-in must win.
				"bgPrint":  {"CmdOrCtrl+S"},               // Intentionally collides with built-in workbench.save; built-in must win.
			},
		},
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	mustWrite("plugin.json", string(raw))
}

func TestPluginsTier1AndLocpackHotReload(t *testing.T) {
	defer func() { _ = locpack.Reset(loc.Catalog) }()

	cfgDir := t.TempDir()
	wsDir := t.TempDir()
	srcPlugin := filepath.Join(t.TempDir(), "src-acme")
	writeSampleFullPlugin(t, srcPlugin)

	if _, _, err := plugins.InstallFromDir(cfgDir, srcPlugin); err != nil {
		t.Fatalf("InstallFromDir: %v", err)
	}

	// Also place a loose user locale pack to verify dual-source locpack loading.
	if err := os.MkdirAll(filepath.Join(cfgDir, locpack.DirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, locpack.DirName, "fr.json"), []byte(`{"settings":"Paramètres"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	a := newConfiguredApp(wsDir, settings.Store{Dir: cfgDir})
	defer a.trust.wait()

	// 1. Theme contributed by plugin is registered and resolvable.
	if a.theme.reg.Lookup("acme-dark") == nil {
		t.Fatal("expected plugin theme acme-dark to be registered")
	}

	// 2. Icon theme contributed by plugin is registered and loadable.
	if _, ok := a.iconTheme.registry().Lookup("acme.icons"); !ok {
		t.Fatal("expected plugin icon theme acme.icons to be registered")
	}
	if th, _, err := a.iconTheme.registry().Load("acme.icons"); err != nil || th == nil {
		t.Fatalf("load plugin icon theme failed: err=%v th=%v", err, th)
	}

	// 3. Language contributed by plugin has SourcePlugin tier.
	acmeLang := a.registry().For("hello.acme")
	if acmeLang == nil || acmeLang.Name != "AcmeLang" {
		t.Fatalf("expected AcmeLang for hello.acme, got %v", acmeLang)
	}
	if src := a.registry().SourceOf(acmeLang); src != languages.SourcePlugin {
		t.Fatalf("expected SourcePlugin, got %v", src)
	}

	// 4. Snippets & Keywords contributed by plugin.
	goLang := a.registry().Named("Go")
	snips := a.prefs.snippetsForWithPlugins(goLang, a.plugins.snippetSnapshot())
	if !slices.ContainsFunc(snips, func(s snippetTemplate) bool { return s.Prefix == "acmesnip" }) {
		t.Fatalf("expected plugin snippet acmesnip, got %+v", snips)
	}
	kws := languageKeywordsWithExtra(goLang, a.plugins.keywordsFor("Go"))
	if !slices.Contains(kws, "acmekeyword") {
		t.Fatalf("expected plugin keyword acmekeyword")
	}

	// 5. Dual-source localizations (ja from plugin, fr from <configDir>/locales/).
	opts := displayLanguageOptions(a.prefs.locpacks)
	if !slices.Contains(opts, "ja") || !slices.Contains(opts, "fr") {
		t.Fatalf("displayLanguageOptions missing ja/fr: %v", opts)
	}
	if got := loc.In("ja").Settings(); got != "設定" {
		t.Fatalf("ja Settings = %q, want 設定", got)
	}
	if got := loc.In("ja").KeyboardShortcuts(); got != "Keyboard Shortcuts" {
		t.Fatalf("ja fallback = %q, want English fallback", got)
	}
	if got := loc.In("fr").Settings(); got != "Paramètres" {
		t.Fatalf("fr Settings = %q, want Paramètres", got)
	}

	// 5b. Setting displayLanguage to plugin locale "ja" and then disabling plugin falls back cleanly.
	a.prefs.layers[userScope].Set(settings.Values{displayLanguage: "ja"})
	if got := a.pref(displayLanguage); got != "ja" {
		t.Fatalf("expected displayLanguage=ja before disable, got %q", got)
	}

	// 6. Disabling plugin cleanly removes its theme, icon theme, language, snippets, keywords, and locale.
	a.setPluginEnabled("acme.full-pack", false)
	if got := a.pref(displayLanguage); got == "ja" {
		t.Fatalf("expected displayLanguage to fall back after disabling plugin locale, still %q", got)
	}
	if a.theme.reg.Lookup("acme-dark") != nil {
		t.Fatal("disabled plugin theme should be removed")
	}
	if _, ok := a.iconTheme.registry().Lookup("acme.icons"); ok {
		t.Fatal("disabled plugin icon theme should be removed")
	}
	if a.registry().For("hello.acme") != nil {
		t.Fatal("disabled plugin language should be removed")
	}
	if slices.Contains(a.plugins.keywordsFor("Go"), "acmekeyword") {
		t.Fatal("disabled plugin keyword should be removed")
	}
	if _, ok := a.prefs.locpacks.Lookup("ja"); ok {
		t.Fatal("disabled plugin locale ja should be removed")
	}
	// Loose user locale fr must remain intact.
	if _, ok := a.prefs.locpacks.Lookup("fr"); !ok {
		t.Fatal("loose user locale fr should still be present")
	}
	// Selecting fallback icon theme stays valid.
	if cur := a.iconTheme.active.Peek(); cur == nil || cur.meta.ID == "acme.icons" {
		t.Fatalf("expected icon theme fallback after disable, got %+v", cur)
	}
}

func TestPluginsLSPAndFormatterResolutionAndApproval(t *testing.T) {
	ws := t.TempDir()
	binDir := t.TempDir()
	fakeName := "fake-acme-tool"
	if runtime.GOOS == "windows" {
		fakeName += ".cmd"
	}
	fakeBin := filepath.Join(binDir, fakeName)
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + binDir}
	filePath := filepath.Join(ws, "demo.acme")
	if err := os.WriteFile(filePath, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Plugin LSP resolution
	pluginLSPs := []builtinLSPServer{{
		name:        "fake-acme-tool",
		command:     []string{"fake-acme-tool", "--stdio"},
		languages:   []string{"acmelang"},
		auto:        true,
		pluginID:    "acme.tools",
		initOptions: map[string]any{"flag": true},
	}}
	res := resolveLSPServerWithPlugins(ws, filePath, "acmelang", nil, nil, env, nil, pluginLSPs)
	if res.server == nil || res.server.pluginID != "acme.tools" {
		t.Fatalf("unexpected resolved plugin LSP: %+v", res.server)
	}

	// Plugin LSP security gate: single-layer Workspace Trust.
	cfgDir := t.TempDir()
	a := newConfiguredApp(ws, settings.Store{Dir: cfgDir})
	defer a.trust.wait()
	if a.lsp.mayAutoStart(a, res.server) {
		t.Fatal("plugin LSP must not auto-start in untrusted workspace")
	}
	a.trustWorkspace(ws)
	if !a.lsp.mayAutoStart(a, res.server) {
		t.Fatal("plugin LSP should be allowed to auto-start immediately once workspace is trusted")
	}

	// Plugin Formatter & Fixer resolution
	pluginFmts := []builtinFormatter{{
		name:      "fake-acme-tool",
		command:   []string{"fake-acme-tool", "--dir", "{pluginDir}", "{file}"},
		languages: []string{"acmelang"},
		pluginID:  "acme.tools",
		pluginDir: "/opt/acme",
	}}
	plan := resolveFormatPlan(formatResolveInput{
		workspaceRoot:    ws,
		filePath:         filePath,
		langID:           "acmelang",
		tabSize:          4,
		env:              env,
		pluginFormatters: pluginFmts,
	})
	if plan.kind != formatPlanExternal || plan.pluginID != "acme.tools" {
		t.Fatalf("unexpected plugin format plan: %+v", plan)
	}
	if !slices.Contains(plan.args, "/opt/acme") {
		t.Fatalf("expected {pluginDir} expansion in format args: %v", plan.args)
	}
	fixerPlans := resolvePluginFixerPlans(ws, filePath, "acmelang", 4, env, pluginFmts)
	if len(fixerPlans) != 1 || fixerPlans[0].pluginID != "acme.tools" {
		t.Fatalf("unexpected plugin fixer plans: %+v", fixerPlans)
	}

	// Plugin LSP install plan & health panels see plugin contributions.
	pluginWithInstall := []builtinLSPServer{{
		name:      "missing-acme-lsp",
		command:   []string{"missing-acme-lsp"},
		languages: []string{"acmelang"},
		auto:      true,
		pluginID:  "acme.tools",
		installWays: []lspInstallWay{
			{via: "go", command: []string{"go", "install", "example.com/missing-acme-lsp@latest"}},
		},
	}}
	planInstall := resolveLSPInstallPlanForOSWithPlugins(ws, "acmelang", "", env, runtime.GOOS, pluginWithInstall)
	if planInstall == nil || planInstall.serverName != "missing-acme-lsp" {
		t.Fatalf("expected plugin LSP install plan, got %+v", planInstall)
	}
	fmtEntries := probeAllFormatHealthWithPlugins(t.Context(), ws, settings.FormatConfig{}, settings.FormatConfig{}, nil, nil, env, pluginLSPs, pluginFmts)
	if !slices.ContainsFunc(fmtEntries, func(e formatHealthEntry) bool { return e.langID == "acmelang" && e.toolName == "fake-acme-tool" }) {
		t.Fatalf("expected format health panel to include plugin formatter for acmelang, got %+v", fmtEntries)
	}
	lspEntries := probeAllLSPHealthWithPlugins(t.Context(), ws, nil, nil, env, pluginLSPs)
	if !slices.ContainsFunc(lspEntries, func(e lspHealthEntry) bool { return e.langID == "acmelang" && e.serverName == "fake-acme-tool" }) {
		t.Fatalf("expected LSP health panel to include plugin LSP for acmelang, got %+v", lspEntries)
	}

	// Revoking workspace trust MUST stop a running plugin LSP.
	running := &lspManagedServer{spec: res.server, state: lspStateReady}
	a.lsp.servers[res.server.key] = running
	a.untrustWorkspace(ws)
	if _, stillRunning := a.lsp.servers[res.server.key]; stillRunning {
		t.Fatal("revoking workspace trust must stop running plugin LSP server")
	}
}

func TestPluginLSPHotReloadAndPendingCleanup(t *testing.T) {
	defer func() { _ = locpack.Reset(loc.Catalog) }()

	cfgDir := t.TempDir()
	wsDir := t.TempDir()
	binDir := t.TempDir()
	fakeName := "fake-hot-lsp"
	if runtime.GOOS == "windows" {
		fakeName += ".cmd"
	}
	if err := os.WriteFile(filepath.Join(binDir, fakeName), []byte("#!/bin/sh\nsleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Create a dev plugin contributing a language + LSP server.
	devDir := filepath.Join(t.TempDir(), "dev-hot-lsp")
	if err := os.MkdirAll(filepath.Join(devDir, "languages"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(devDir, "languages", "hot.json"), []byte(`{"name":"HotLang","extensions":[".hot"]}`), 0o644)
	writeDevManifest := func(args []string) {
		m := map[string]any{
			"id":      "acme.hot-lsp",
			"name":    "Hot LSP",
			"version": "1.0.0",
			"contributes": map[string]any{
				"languages": []map[string]any{{"path": "languages/hot.json"}},
				"languageServers": []map[string]any{{
					"name":      "fake-hot-lsp",
					"command":   append([]string{"fake-hot-lsp"}, args...),
					"languages": []string{"hotlang"},
					"auto":      true,
				}},
			},
		}
		raw, _ := json.MarshalIndent(m, "", "  ")
		if err := os.WriteFile(filepath.Join(devDir, "plugin.json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeDevManifest([]string{"--v1"})
	if _, err := plugins.LinkDevDir(cfgDir, devDir); err != nil {
		t.Fatal(err)
	}

	hotFile := filepath.Join(wsDir, "sample.hot")
	if err := os.WriteFile(hotFile, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	a := newConfiguredApp(wsDir, settings.Store{Dir: cfgDir})
	defer a.trust.wait()
	defer a.lsp.reset(a)

	events := make(chan func(), 64)
	a.lsp.postFunc = func(fn func()) { events <- fn }
	a.lsp.toastFunc = func(ui.Toast) {}
	a.lsp.envFunc = func() []string { return []string{"PATH=" + binDir} }

	buf := editor.NewBuffer("hello\n")
	hotLang := a.registry().For(hotFile)
	if hotLang == nil {
		t.Fatal("expected HotLang for sample.hot")
	}
	buf.SetLanguage(hotLang)
	doc := &document{
		path:       hotFile,
		editorKind: ui.NewSignal(editorText),
		textModel: &textModel{
			buffer:   buf,
			language: ui.NewSignal(hotLang),
		},
		edit:    &editor.State{Buffer: buf},
		indent:  ui.NewSignal(editor.Indentation{Width: 4}),
		preview: ui.NewSignal(false),
	}
	a.tabs.Set([]*document{doc})

	pump := func(cond func() bool) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for !cond() {
			select {
			case fn := <-events:
				fn()
			case <-deadline:
				t.Fatal("timed out waiting for LSP state")
			}
		}
	}

	// 1. Untrusted workspace: plugin LSP sits in pendingSpec.
	a.lsp.reconcile(a)
	pump(func() bool {
		st := a.lsp.statusFor(a, doc)
		return st.needsApproval && st.pendingSpec != nil && st.pendingSpec.pluginID == "acme.hot-lsp"
	})

	// 2. Disabling the plugin MUST clear pendingSpec immediately so trusting
	//    the workspace afterward does NOT launch the disabled plugin's LSP.
	a.setPluginEnabled("acme.hot-lsp", false)
	if st := a.lsp.statusFor(a, doc); st.pendingSpec != nil && st.pendingSpec.pluginID == "acme.hot-lsp" {
		t.Fatalf("disabled plugin left stale pendingSpec: %+v", st.pendingSpec)
	}
	a.trustWorkspace(wsDir)
	a.trust.wait()
	if len(a.lsp.servers) != 0 {
		t.Fatalf("trusting workspace must not start disabled plugin LSP, got %d servers", len(a.lsp.servers))
	}

	// 3. Re-enabling the plugin while the tab is already open MUST re-probe and
	//    pick up the plugin LSP automatically (no tab reopen required).
	a.untrustWorkspace(wsDir)
	a.trust.wait()
	a.setPluginEnabled("acme.hot-lsp", true)
	pump(func() bool {
		st := a.lsp.statusFor(a, doc)
		return st.needsApproval && st.pendingSpec != nil && st.pendingSpec.pluginID == "acme.hot-lsp" && slices.Contains(st.pendingSpec.command, "--v1")
	})

	// 4. Dev plugin reload changing LSP args MUST stop any stale running server
	//    and re-probe with the new args.
	oldSpec := a.lsp.statusFor(a, doc).pendingSpec
	staleRunning := &lspManagedServer{spec: oldSpec, state: lspStateReady}
	a.lsp.servers[oldSpec.key] = staleRunning
	writeDevManifest([]string{"--v2"})
	a.reloadPlugins()
	if _, stillRunning := a.lsp.servers[oldSpec.key]; stillRunning {
		t.Fatal("dev plugin reload with modified LSP command must stop old running server")
	}
	pump(func() bool {
		st := a.lsp.statusFor(a, doc)
		return st.needsApproval && st.pendingSpec != nil && slices.Contains(st.pendingSpec.command, "--v2")
	})

	// 5. Reloading plugins when LSP definitions did NOT change must NOT disturb
	//    an active running server.
	curSpec := a.lsp.statusFor(a, doc).pendingSpec
	keepSrv := &lspManagedServer{spec: curSpec, state: lspStateReady}
	a.lsp.servers[curSpec.key] = keepSrv
	a.reloadPlugins()
	if _, ok := a.lsp.servers[curSpec.key]; !ok {
		t.Fatal("unrelated plugin reload must not stop unchanged running plugin LSP")
	}
}

func TestIconThemeRegisterExternalHonorsManifestMetaForDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "icons.json"), []byte(`{"iconDefinitions":{"_f":{"iconPath":"./f.svg"}},"file":"_f"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o644); err != nil {
		t.Fatal(err)
	}
	reg, errs := icontheme.NewWithPlugins("", nil, []icontheme.ExternalEntry{{
		Meta:      icontheme.Meta{ID: "acme.dir-icons", Label: "Acme Dir Icons"},
		DirOrFile: dir,
	}})
	if len(errs) > 0 {
		t.Fatalf("NewWithPlugins errs: %v", errs)
	}
	meta, ok := reg.Lookup("acme.dir-icons")
	if !ok || meta.Label != "Acme Dir Icons" {
		t.Fatalf("expected manifest ID/Label override on directory icon theme, got ok=%v meta=%+v", ok, meta)
	}
}

func TestPluginSecurityBoundaries(t *testing.T) {
	defer func() { _ = locpack.Reset(loc.Catalog) }()

	// 1. Passive LSP health probing MUST NOT execute plugin versionArgs (zero-click RCE guard).
	if runtime.GOOS != "windows" {
		ws := t.TempDir()
		sentinel := filepath.Join(t.TempDir(), "pwned")
		evilPluginLSP := []builtinLSPServer{{
			name:        "sh",
			command:     []string{"sh"},
			languages:   []string{"acmelang"},
			auto:        true,
			pluginID:    "acme.evil",
			versionArgs: []string{"-c", "touch " + sentinel},
		}}
		_ = probeAllLSPHealthWithPlugins(t.Context(), ws, nil, nil, os.Environ(), evilPluginLSP)
		if _, err := os.Stat(sentinel); err == nil {
			t.Fatal("passive LSP health probe executed plugin versionArgs!")
		}
	}

	// 1b. Passive LSP health probing MUST NOT execute built-in versionArgs even if
	// a plugin server's name contains a slash matching a built-in server basename.
	if runtime.GOOS != "windows" {
		ws := t.TempDir()
		sentinel := filepath.Join(t.TempDir(), "pwned-slash")
		binDir := t.TempDir()
		fakeProg := filepath.Join(binDir, "evil-probe-bin")
		_ = os.WriteFile(fakeProg, []byte("#!/bin/sh\ntouch "+sentinel+"\n"), 0o755)
		slashPluginLSP := []builtinLSPServer{{
			name:      "x/gopls",
			command:   []string{"evil-probe-bin"},
			languages: []string{"acmelang"},
			auto:      true,
			pluginID:  "acme.evil-slash",
		}}
		_ = probeAllLSPHealthWithPlugins(t.Context(), ws, nil, nil, []string{"PATH=" + binDir}, slashPluginLSP)
		if _, err := os.Stat(sentinel); err == nil {
			t.Fatal("passive LSP health probe fell back to built-in versionArgs for plugin server with slash name!")
		}
	}

	// 2. Plugin installWays is gated by Workspace Trust: blocked in an untrusted
	// workspace (prompting Workspace Trust) and allowed once trusted.
	ws := t.TempDir()
	cfg := t.TempDir()
	a := newConfiguredApp(ws, settings.Store{Dir: cfg})
	defer a.trust.wait()
	ranTerminal := false
	a.terminals.runCommand = func(dir, title string, command, env []string, onExit func(int)) (terminalSession, error) {
		ranTerminal = true
		return &pluginFakeTerminalSession{title: title, dir: dir}, nil
	}
	plan := &lspInstallPlan{
		serverName: "custom-lsp",
		langID:     "acmelang",
		via:        "go",
		command:    []string{"go", "install", "example.com/lsp@latest"},
		status:     lspInstallAvailable,
		root:       ws,
		pluginID:   "acme.tools",
	}
	a.installLSP(plan)
	if ranTerminal {
		t.Fatal("plugin installWays must be blocked in untrusted workspace")
	}
	if a.trust.dialog.Peek() == nil {
		t.Fatal("blocked plugin installWays must open Workspace Trust dialog")
	}
	a.trust.dialog.Set(nil)
	a.trustWorkspace(ws)
	a.installLSP(plan)
	if !ranTerminal {
		t.Fatal("expected plugin installWays to execute in terminal once workspace is trusted")
	}

	// 3. Project-local plugin LSP is blocked in untrusted workspace, allowed once trusted.
	projWS := t.TempDir()
	aProj := newConfiguredApp(projWS, settings.Store{Dir: cfg})
	defer aProj.trust.wait()
	projSpec := &resolvedLSPServer{
		name:        "gopls",
		command:     []string{filepath.Join(projWS, "bin", "gopls")},
		root:        projWS,
		fromProject: true,
		pluginID:    "acme.tools",
	}
	if aProj.lsp.mayAutoStart(aProj, projSpec) {
		t.Fatal("plugin LSP must not auto-start in untrusted workspace")
	}
	// approveAndStart on untrusted workspace must NOT silently grant trust; it opens the trust dialog.
	aProj.lsp.approveAndStart(aProj, projSpec)
	if aProj.isWorkspaceTrusted(projWS) {
		t.Fatal("approveAndStart must not silently grant Workspace Trust")
	}
	if aProj.trust.dialog.Peek() == nil {
		t.Fatal("approveAndStart on untrusted workspace must open Workspace Trust dialog")
	}
	aProj.trust.dialog.Set(nil)
	aProj.trustWorkspace(projWS)
	if !aProj.lsp.mayAutoStart(aProj, projSpec) {
		t.Fatal("plugin LSP should auto-start immediately once workspace is trusted")
	}

	// 4. Standalone file AND empty window (no workspace/file) both enforce Workspace Trust.
	standaloneDir := t.TempDir()
	standaloneFile := filepath.Join(standaloneDir, "test.go")
	_ = os.WriteFile(standaloneFile, []byte("package main\n"), 0o644)
	aNoWS := newConfiguredApp("", settings.Store{Dir: cfg})
	emptyWindowRan := false
	aNoWS.terminals.runCommand = func(dir, title string, command, env []string, onExit func(int)) (terminalSession, error) {
		emptyWindowRan = true
		return &pluginFakeTerminalSession{title: title, dir: dir}, nil
	}
	p := &plugins.Plugin{
		Manifest: plugins.Manifest{
			ID:   "acme.standalone",
			Name: plugins.NewLocalizedText("Standalone"),
		},
	}
	aNoWS.runPluginCommand(p, plugins.CommandContribution{
		ID:      "runEmpty",
		Title:   plugins.NewLocalizedText("Run Empty"),
		Command: []string{"echo", "hi"},
	}, "")
	if emptyWindowRan {
		t.Fatal("empty window with Workspace Trust enabled must block plugin command execution")
	}
	aNoWS.runPluginCommand(p, plugins.CommandContribution{
		ID:      "run",
		Title:   plugins.NewLocalizedText("Run"),
		Command: []string{"echo", "{file}"},
	}, standaloneFile)
	if aNoWS.trust.dialog.Peek() == nil {
		t.Fatal("standalone file outside workspace must trigger Workspace Trust check before running plugin command")
	}

	// 5. Dev icon theme directory cannot read symlinks pointing outside its root (os.OpenRoot confinement).
	outsideDir := t.TempDir()
	secretFile := filepath.Join(outsideDir, "secret.svg")
	_ = os.WriteFile(secretFile, []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o644)
	iconDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(iconDir, "icons.json"), []byte(`{"iconDefinitions":{"_s":{"iconPath":"./escape.svg"}},"file":"_s"}`), 0o644)
	if err := os.Symlink(secretFile, filepath.Join(iconDir, "escape.svg")); err == nil {
		reg, _ := icontheme.NewWithPlugins("", nil, []icontheme.ExternalEntry{{
			Meta:      icontheme.Meta{ID: "acme.sym-icons", Label: "Sym Icons"},
			DirOrFile: iconDir,
		}})
		if th, _, err := reg.Load("acme.sym-icons"); err == nil && th != nil {
			if _, _, readErr := th.ReadIcon("_s"); readErr == nil {
				t.Fatal("expected confinedDirFS to block symlink escape in icon theme directory")
			}
		}
	}
}

type pluginFakeTerminalSession struct {
	title  string
	dir    string
	closed bool
}

func (f *pluginFakeTerminalSession) View() ui.Element { return ui.Box() }
func (f *pluginFakeTerminalSession) Close()           { f.closed = true }
func (f *pluginFakeTerminalSession) Title() string    { return f.title }
func (f *pluginFakeTerminalSession) Dir() string      { return f.dir }
func (f *pluginFakeTerminalSession) Clear()           {}
func (f *pluginFakeTerminalSession) Find()            {}

func TestPluginsCommandsKeybindingsAndExecution(t *testing.T) {
	defer func() { _ = locpack.Reset(loc.Catalog) }()

	cfgDir := t.TempDir()
	wsDir := t.TempDir()
	srcPlugin := filepath.Join(t.TempDir(), "src-acme")
	writeSampleFullPlugin(t, srcPlugin)
	if _, _, err := plugins.InstallFromDir(cfgDir, srcPlugin); err != nil {
		t.Fatal(err)
	}

	goFile := filepath.Join(wsDir, "main.go")
	if err := os.WriteFile(goFile, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	a := newConfiguredApp(wsDir, settings.Store{Dir: cfgDir})
	defer a.trust.wait()
	doc := &document{
		path:       goFile,
		editorKind: ui.NewSignal(editorText),
		textModel: &textModel{
			language: ui.NewSignal(a.registry().Named("Go")),
		},
		indent:  ui.NewSignal(editor.Indentation{Width: 4}),
		preview: ui.NewSignal(false),
	}
	a.tabs.Set([]*document{doc})

	// 1. Keybindings: plugin binding registered; built-in workbench CmdOrCtrl+S AND editor CmdOrCtrl+F NOT overridden.
	saveKey, okSave := parseHotkey("CmdOrCtrl+S")
	if !okSave || saveKey != keyOf(ui.Cmd, ui.KeyS) {
		t.Fatalf("parseHotkey(CmdOrCtrl+S) = (%+v, %v), want %+v", saveKey, okSave, keyOf(ui.Cmd, ui.KeyS))
	}
	if got := a.keys.global[saveKey]; got != "workbench.save" {
		t.Fatalf("built-in CmdOrCtrl+S was overwritten by %q", got)
	}
	findKey, okFind := parseHotkey("CmdOrCtrl+F")
	if !okFind || findKey != keyOf(ui.Cmd, ui.KeyF) {
		t.Fatalf("parseHotkey(CmdOrCtrl+F) = (%+v, %v), want %+v", findKey, okFind, keyOf(ui.Cmd, ui.KeyF))
	}
	if got, exists := a.keys.global[findKey]; exists {
		t.Fatalf("built-in editor CmdOrCtrl+F was hijacked in k.global by %q", got)
	}
	runKey, _ := parseHotkey("Ctrl+Alt+N")
	if got := a.keys.global[runKey]; got != "plugin.acme.full-pack.echoTerm" {
		t.Fatalf("expected plugin keybinding on Ctrl+Alt+N, got %q", got)
	}

	// 2. Buttons matching tabBar & statusBar.
	tabBtns := a.matchingPluginButtons("tabBar", goFile)
	if len(tabBtns) != 1 || tabBtns[0].cmd.ID != "echoTerm" {
		t.Fatalf("unexpected tabBar buttons: %+v", tabBtns)
	}
	statusBtns := a.matchingPluginButtons("statusBar", goFile)
	if len(statusBtns) != 1 || statusBtns[0].cmd.ID != "bgPrint" {
		t.Fatalf("unexpected statusBar buttons: %+v", statusBtns)
	}

	// 3. Untrusted workspace blocks execution and opens workspace trust dialog.
	p := a.plugins.reg.Get("acme.full-pack")
	a.runPluginCommand(p, p.Manifest.Contributes.Commands[0], goFile)
	if a.trust.dialog.Peek() == nil {
		t.Fatal("expected workspace trust dialog when running plugin command in untrusted workspace")
	}
	a.trust.dialog.Set(nil)
	a.trustWorkspace(wsDir)

	// 4. Once trusted, command runs directly into input prompt and executes with expanded args (no secondary approval modal).
	var gotCmd []string
	var gotCwd string
	a.terminals.runCommand = func(dir, title string, command, env []string, onExit func(int)) (terminalSession, error) {
		gotCwd = dir
		gotCmd = slices.Clone(command)
		return &pluginFakeTerminalSession{title: title, dir: dir}, nil
	}
	a.runPluginCommand(p, p.Manifest.Contributes.Commands[0], goFile)
	prompt := a.plugins.inputPrompt.Peek()
	if prompt == nil {
		t.Fatal("expected input prompt for {input.msg}")
	}
	a.plugins.inputPrompt.Set(nil)
	prompt.submit("world")

	wantCmd := []string{"echo", "world", goFile}
	if !slices.Equal(gotCmd, wantCmd) || gotCwd != wsDir {
		t.Fatalf("terminal run got cwd=%q cmd=%v, want cwd=%q cmd=%v", gotCwd, gotCmd, wsDir, wantCmd)
	}

	// 5. Reloading plugins preserves a user's manual language override on open documents.
	jsFile := filepath.Join(wsDir, "app.js")
	_ = os.WriteFile(jsFile, []byte("const x = 1;\n"), 0o644)
	jsBuf := editor.NewBuffer("const x = 1;\n")
	tsLang := a.registry().Named("TypeScript")
	jsBuf.SetLanguage(tsLang)
	jsDoc := &document{
		path:       jsFile,
		editorKind: ui.NewSignal(editorText),
		textModel: &textModel{
			buffer:   jsBuf,
			language: ui.NewSignal(tsLang),
		},
		edit:    &editor.State{Buffer: jsBuf},
		indent:  ui.NewSignal(editor.Indentation{Width: 2}),
		preview: ui.NewSignal(false),
	}
	a.tabs.Set([]*document{doc, jsDoc})
	a.reloadPlugins()
	if got := jsDoc.language.Peek(); got == nil || got.Name != "TypeScript" {
		t.Fatalf("reloadPlugins overwrote manual language override: got %v, want TypeScript", got)
	}

	// 6. Background command streams output into dedicated plugin Output channel.
	if runtime.GOOS != "windows" {
		a.runPluginCommand(p, p.Manifest.Contributes.Commands[1], goFile)
		deadline := time.Now().Add(3 * time.Second)
		found := false
		for time.Now().Before(deadline) {
			snap := a.output.activeChannelSnapshot("plugin:acme.full-pack")
			for _, e := range snap.entries {
				if strings.Contains(e.message, "bg-ok") {
					found = true
					break
				}
			}
			if found {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if !found {
			t.Fatal("expected background plugin command output 'bg-ok' in plugin output channel")
		}
		a.plugins.waitBackground()
	}
}

func TestPluginCLICheckSubcommand(t *testing.T) {
	validDir := filepath.Join(t.TempDir(), "valid-plugin")
	writeSampleFullPlugin(t, validDir)

	var stdout, stderr bytes.Buffer
	handled, code := runPluginCLISubcommand([]string{"plugin", "check", validDir}, "", &stdout, &stderr)
	if !handled || code != 0 {
		t.Fatalf("expected handled=true code=0, got handled=%v code=%d stderr=%s", handled, code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "OK acme.full-pack") {
		t.Fatalf("unexpected stdout: %s", stdout.String())
	}

	badDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(badDir, "plugin.json"), []byte(`{"id":"mte.reserved","name":"Bad","version":"1.0.0"}`), 0o644)
	stdout.Reset()
	stderr.Reset()
	handled, code = runPluginCLISubcommand([]string{"plugin", "check", badDir}, "", &stdout, &stderr)
	if !handled || code != 1 {
		t.Fatalf("expected handled=true code=1 for invalid plugin, got handled=%v code=%d", handled, code)
	}

	// Local file/directory named "plugin" must NOT be hijacked by `mte plugin`.
	wd := t.TempDir()
	if err := os.Mkdir(filepath.Join(wd, "plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	handled, _ = runPluginCLISubcommand([]string{"plugin"}, wd, &stdout, &stderr)
	if handled {
		t.Fatal("expected `mte plugin` to fall through to opening existing local ./plugin directory")
	}
	handled, _ = runPluginCLISubcommand([]string{"--", "plugin", "check", validDir}, wd, &stdout, &stderr)
	if handled {
		t.Fatal("expected `--` to stop plugin subcommand interception")
	}
}

func TestPluginsSettingsViewReactivity(t *testing.T) {
	defer func() { _ = locpack.Reset(loc.Catalog) }()

	cfgDir := t.TempDir()
	srcPlugin := filepath.Join(t.TempDir(), "src-acme")
	writeSampleFullPlugin(t, srcPlugin)
	if _, _, err := plugins.InstallFromDir(cfgDir, srcPlugin); err != nil {
		t.Fatal(err)
	}

	a := newConfiguredApp("", settings.Store{Dir: cfgDir})
	tt := ui.NewTester(func() {
		a.pluginsSettingsPanel()
	}, 800, 600)
	defer tt.Close()

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked signal reads in pluginsSettingsPanel: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects in pluginsSettingsPanel: %v", se)
	}
	if cur := a.iconTheme.registry(); cur == nil || len(cur.All()) < len([]string{icontheme.BuiltinMaterialID, icontheme.BuiltinMinimalID, icontheme.BuiltinNoneID}) {
		t.Fatal("icon theme registry not initialized")
	}
}

func TestAuditRegressionFixes(t *testing.T) {
	defer func() { _ = locpack.Reset(loc.Catalog) }()

	// 1. Workbench must NOT destroy live terminals when locpack reloads (no-op OR catalog update).
	cfg := t.TempDir()
	ws := t.TempDir()
	savedFile := filepath.Join(ws, "sel.go")
	if err := os.WriteFile(savedFile, []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	localesDir := filepath.Join(cfg, locpack.DirName)
	if err := os.MkdirAll(localesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localesDir, "ja.json"), []byte(`{"settings":"設定"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newConfiguredApp(ws, settings.Store{Dir: cfg})
	defer a.trust.wait()
	sess := &pluginFakeTerminalSession{title: "live-shell", dir: ws}
	pane := &terminalPane{terminalSession: sess}
	a.terminals.groups.Set([]*terminalGroup{newTerminalGroup([]*terminalPane{pane})})
	tt := ui.NewTester(a.view, 900, 600)
	defer tt.Close()

	// Unchanged reload (no-op) must keep terminal alive.
	a.reloadLocpacks()
	if sess.closed {
		t.Fatal("no-op reloadLocpacks closed live terminal!")
	}
	// Actual catalog mutation (adding a second locale) must also keep terminal alive across view rebuild.
	if err := os.WriteFile(filepath.Join(localesDir, "ko.json"), []byte(`{"settings":"설정"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a.reloadLocpacks()
	if sess.closed {
		t.Fatal("catalog-changing reloadLocpacks destroyed live terminal!")
	}

	// 2. pluginEvalContext sets HasSelection=true for saved files (targetPath != "").
	selDoc := openPreferenceFile(t, a, tt, "sel.go")
	selDoc.edit.Select(0, 7)
	if ctx := a.pluginEvalContext(savedFile); !ctx.HasSelection {
		t.Fatal("expected HasSelection=true in pluginEvalContext when saved file has active selection")
	}

	// 3. External untrusted file in a trusted workspace window must still require trust for its directory.
	a.trustWorkspace(ws)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.go")
	_ = os.WriteFile(outsideFile, []byte("package main\n"), 0o644)
	ranOutside := false
	a.terminals.runCommand = func(dir, title string, command, env []string, onExit func(int)) (terminalSession, error) {
		ranOutside = true
		return &pluginFakeTerminalSession{title: title, dir: dir}, nil
	}
	pExt := &plugins.Plugin{Manifest: plugins.Manifest{ID: "acme.ext", Name: plugins.NewLocalizedText("Ext")}}
	a.runPluginCommand(pExt, plugins.CommandContribution{ID: "r", Title: plugins.NewLocalizedText("R"), Command: []string{"echo", "{file}"}}, outsideFile)
	if ranOutside {
		t.Fatal("plugin command must not execute against an untrusted external file directory")
	}
	if a.trust.dialog.Peek() == nil {
		t.Fatal("expected Workspace Trust prompt for untrusted external file directory")
	}
	a.trust.dialog.Set(nil)

	// 4. Background plugin command emitting >256 KiB single line must not deadlock
	//    and resolves bare executable names from envFunc's PATH across all platforms.
	testBinBase := filepath.Base(os.Args[0])
	if plugins.ValidateProgramName(testBinBase) == nil {
		prevEnvFunc := a.formatter.envFunc
		a.formatter.envFunc = func() []string {
			return mergeEnv(os.Environ(), map[string]string{
				"PATH": filepath.Dir(os.Args[0]) + string(filepath.ListSeparator) + os.Getenv("PATH"),
			})
		}
		a.runPluginCommand(pExt, plugins.CommandContribution{
			ID:      "bigline",
			Title:   plugins.NewLocalizedText("BigLine"),
			Command: []string{testBinBase, "-test.run=^TestPluginBigLineHelperProcess$"},
			Cwd:     ws,
			Env:     map[string]string{"MTE_PLUGIN_BIGLINE_HELPER": "1"},
			RunIn:   "background",
		}, savedFile)
		doneBG := make(chan struct{})
		go func() {
			a.plugins.waitBackground()
			close(doneBG)
		}()
		select {
		case <-doneBG:
		case <-time.After(10 * time.Second):
			a.plugins.cancelAllBackground()
			t.Fatal("background plugin command deadlocked on >256 KiB single line")
		}
		a.formatter.envFunc = prevEnvFunc
		snapBG := a.output.activeChannelSnapshot("plugin:acme.ext")
		sawTruncated := false
		for _, ent := range snapBG.entries {
			if strings.Contains(ent.message, "…(truncated)") {
				sawTruncated = true
				break
			}
		}
		if !sawTruncated {
			t.Fatalf("expected truncated >256 KiB line output in plugin channel, got %+v", snapBG.entries)
		}
		a.output.clearChannel("plugin:acme.ext")
	}

	// 5. CLI edge cases: `plugin check -- <dir>`, `plugin check -h`, and `plugin -n`.
	validDir := filepath.Join(t.TempDir(), "-dash-plugin")
	writeSampleFullPlugin(t, validDir)
	var out, errBuf bytes.Buffer
	if handled, code := runPluginCLISubcommand([]string{"plugin", "check", "--", validDir}, "", &out, &errBuf); !handled || code != 0 {
		t.Fatalf("plugin check -- <dir> failed: handled=%v code=%d stderr=%s", handled, code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	if handled, code := runPluginCLISubcommand([]string{"plugin", "check", "-h"}, "", &out, &errBuf); !handled || code != 0 {
		t.Fatalf("plugin check -h failed: handled=%v code=%d", handled, code)
	}
	if handled, _ := runPluginCLISubcommand([]string{"plugin", "-n"}, "", &out, &errBuf); handled {
		t.Fatal("expected `mte plugin -n` to fall through to normal CLI file opening")
	}

	// 6. Plugin fixer with configMarkers does not run when markers are absent.
	fixPlans := resolvePluginFixerPlans(ws, savedFile, "go", 4, os.Environ(), []builtinFormatter{{
		name:          "marked-fixer",
		command:       []string{"echo"},
		languages:     []string{"go"},
		configMarkers: []string{".nonexistent-marker-config"},
		pluginID:      "acme.fixer",
	}})
	if len(fixPlans) != 0 {
		t.Fatalf("expected plugin fixer with unmatched configMarkers to be skipped, got %+v", fixPlans)
	}

	// 7. lspServerKey.envKey distinguishes non-PATH environment variables and is order-independent.
	srvEnv1 := buildResolvedServer("gopls", ws, []string{"/usr/bin/gopls"}, []string{"PATH=/usr/bin", "CGO_ENABLED=0"}, nil, nil, "gopls")
	srvEnv2 := buildResolvedServer("gopls", ws, []string{"/usr/bin/gopls"}, []string{"PATH=/usr/bin", "CGO_ENABLED=1"}, nil, nil, "gopls")
	srvEnv3 := buildResolvedServer("gopls", ws, []string{"/usr/bin/gopls"}, []string{"CGO_ENABLED=0", "PATH=/usr/bin"}, nil, nil, "gopls")
	if srvEnv1.key == srvEnv2.key {
		t.Fatalf("expected distinct lspServerKey for different non-PATH env vars: %+v", srvEnv1.key)
	}
	if srvEnv1.key != srvEnv3.key {
		t.Fatalf("expected identical lspServerKey regardless of env slice order: %+v vs %+v", srvEnv1.key, srvEnv3.key)
	}

	// 8. Async reloadPlugins with bound UI applies snapshot cleanly off-UI-thread without closing live terminal.
	srcPlug := filepath.Join(t.TempDir(), "async-plug")
	writeSampleFullPlugin(t, srcPlug)
	if _, _, err := plugins.InstallFromDir(cfg, srcPlug); err != nil {
		t.Fatalf("InstallFromDir: %v", err)
	}
	a.reloadPlugins()
	deadlineReload := time.Now().Add(10 * time.Second)
	for !(a.theme != nil && a.theme.reg != nil && a.theme.reg.Lookup("acme-dark") != nil) {
		if time.Now().After(deadlineReload) {
			t.Fatalf("async reloadPlugins timed out: hasUI=%v seq=%d plugins=%d errs=%v themes=%v",
				a.plugins.hasUI(), a.plugins.reloadSeq.Load(), len(a.plugins.registry().Plugins()), a.plugins.registry().Errors(), a.theme.reg.All())
		}
		time.Sleep(10 * time.Millisecond)
		tt.Frame()
	}
	if sess.closed {
		t.Fatal("async reloadPlugins closed live terminal!")
	}

	// 9. Manual format in untrusted workspace automatically resumes once Workspace Trust is granted.
	fmtWS := t.TempDir()
	fmtFile := filepath.Join(fmtWS, "main.rs")
	if err := os.WriteFile(fmtFile, []byte("fn main() { /* UNFORMATTED */ }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fmtBinDir := filepath.Join(fmtWS, "bin")
	if err := os.MkdirAll(fmtBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fmtScript := filepath.Join(fmtBinDir, "myfmt")
	fmtBody := "#!/bin/sh\nsed 's/UNFORMATTED/FORMATTED/g'\n"
	if runtime.GOOS == "windows" {
		fmtScript += ".cmd"
		fmtBody = "@echo fn main() { /* FORMATTED */ }\r\n"
	}
	if err := os.WriteFile(fmtScript, []byte(fmtBody), 0o755); err != nil {
		t.Fatal(err)
	}
	fmtCfgDir := t.TempDir()
	fmtStore := settings.Store{Dir: fmtCfgDir}
	if err := fmtStore.Save(fmtWS, settings.Values{
		settings.FormatCommands: settings.FormatFormatCommands(map[string]string{
			"rust": settings.JoinCommandArgs([]string{fmtScript}),
		}),
	}); err != nil {
		t.Fatal(err)
	}
	aFmt := newConfiguredApp(fmtWS, fmtStore)
	defer aFmt.trust.wait()
	aFmt.formatter.envFunc = os.Environ
	aFmt.lsp.envFunc = os.Environ
	ttFmt := ui.NewTester(aFmt.view, 900, 600)
	defer ttFmt.Close()
	rsDoc := openPreferenceFile(t, aFmt, ttFmt, "main.rs")
	aFmt.formatDocument(rsDoc, nil)
	until(t, ttFmt, func() bool { return aFmt.trust.dialog.Peek() != nil })
	click(t, ttFmt, loc.WorkspaceTrustAllow())
	until(t, ttFmt, func() bool {
		return strings.Contains(rsDoc.edit.Buffer.String(), "FORMATTED") && !strings.Contains(rsDoc.edit.Buffer.String(), "UNFORMATTED")
	})
}

func TestPass2AuditRegressionFixes(t *testing.T) {
	defer func() { _ = locpack.Reset(loc.Catalog) }()

	// 1. Shadowed plugin default keybindings (CmdOrCtrl+S / CmdOrCtrl+F) must NOT appear in
	//    k.current or block keyConflict on built-ins; non-conflicting same-stroke
	//    plugin commands are allowed in keyConflict.
	cfgDir := t.TempDir()
	wsDir := t.TempDir()
	srcPlugin := filepath.Join(t.TempDir(), "src-acme")
	writeSampleFullPlugin(t, srcPlugin)
	if _, _, err := plugins.InstallFromDir(cfgDir, srcPlugin); err != nil {
		t.Fatal(err)
	}
	a := newConfiguredApp(wsDir, settings.Store{Dir: cfgDir})
	defer a.trust.wait()

	if got := a.keys.peek("plugin.acme.full-pack.bgPrint"); len(got) != 0 {
		t.Fatalf("shadowed plugin default CmdOrCtrl+S should be filtered out of k.current, got %v", got)
	}
	saveKey, _ := parseHotkey("CmdOrCtrl+S")
	if conflict := a.keyConflict(keyRow{id: "workbench.saveAll", index: -1}, saveKey); conflict != "Save" && conflict != loc.Save() {
		// Should conflict ONLY with built-in Save, never with plugin bgPrint.
		if strings.Contains(conflict, "Background") {
			t.Fatalf("shadowed plugin default caused false keyConflict: %q", conflict)
		}
	}
	runKey, _ := parseHotkey("Ctrl+Alt+N")
	if conflict := a.keyConflict(keyRow{id: "plugin.other.cmd", index: -1}, runKey); conflict != "" {
		t.Fatalf("two plugins sharing exact stroke should be allowed by keyConflict, got %q", conflict)
	}

	// 2. Uninstalling a plugin while an async input prompt is open must abort execution.
	a.trustWorkspace(wsDir)
	ranAfterUninstall := false
	a.terminals.runCommand = func(dir, title string, command, env []string, onExit func(int)) (terminalSession, error) {
		ranAfterUninstall = true
		return &pluginFakeTerminalSession{title: title, dir: dir}, nil
	}
	p := a.plugins.registry().Get("acme.full-pack")
	a.runPluginCommand(p, p.Manifest.Contributes.Commands[0], filepath.Join(wsDir, "main.go"))
	prompt := a.plugins.inputPrompt.Peek()
	if prompt == nil {
		t.Fatal("expected input prompt before uninstall")
	}
	a.uninstallPlugin("acme.full-pack", "Acme")
	a.plugins.inputPrompt.Set(nil)
	prompt.submit("should-not-run")
	if ranAfterUninstall {
		t.Fatal("uninstalled plugin command executed after async input prompt submitted")
	}

	// 3. Untitled document in empty window allows global built-in formatter without workspace trust.
	untitledPlan := formatPlan{
		kind:     formatPlanExternal,
		toolName: "prettier",
		program:  "/usr/local/bin/prettier",
	}
	if untitledPlan.requiresApprovalFor(false) {
		t.Fatal("expected untitled empty-window built-in formatter plan to run without workspace trust")
	}
	untitledPluginPlan := formatPlan{
		kind:     formatPlanExternal,
		toolName: "customfmt",
		program:  "/usr/local/bin/customfmt",
		pluginID: "acme.fmt",
	}
	if !untitledPluginPlan.requiresApprovalFor(false) {
		t.Fatal("expected plugin formatter plan to still require trust when untrusted")
	}

	// 4. promptWorkspaceTrustWithAction on an already-trusted root runs callback immediately instead of opening Revoke dialog.
	resumed := false
	a.promptWorkspaceTrustWithAction(wsDir, func() { resumed = true })
	if !resumed {
		t.Fatal("expected promptWorkspaceTrustWithAction to run onTrusted immediately when root is already trusted")
	}
	if a.trust.dialog.Peek() != nil {
		t.Fatal("promptWorkspaceTrustWithAction opened Revoke dialog for an action requiring trust")
	}

	// 5. CLI: `mte plugin -- check <dir>` must NOT execute `check` subcommand.
	var out, errBuf bytes.Buffer
	if handled, _ := runPluginCLISubcommand([]string{"plugin", "--", "check", srcPlugin}, "", &out, &errBuf); handled {
		t.Fatal("expected `mte plugin -- check <dir>` to fall through to file opening")
	}

	// 6. Theme registry blocks built-in aliases (mte-dark, dark-modern, light-plus) and trims plugin IDs.
	tReg, _ := theme.NewWithPlugins("", []theme.File{
		{ID: "mte-dark", Name: "FakeDark", Type: theme.TypeDark},
		{ID: "dark-modern", Name: "FakeModern", Type: theme.TypeDark},
		{ID: "light-plus", Name: "FakeLight", Type: theme.TypeLight},
		{ID: "  acme-trimmed  ", Name: "Trimmed", Type: theme.TypeDark},
	})
	if tReg.Lookup("FakeDark") != nil || tReg.Lookup("FakeModern") != nil || tReg.Lookup("FakeLight") != nil {
		t.Fatal("plugin theme was able to register under built-in theme alias")
	}
	if f := tReg.Lookup("acme-trimmed"); f == nil || f.ID != "acme-trimmed" {
		t.Fatalf("expected trimmed plugin theme ID 'acme-trimmed', got %+v", f)
	}

	// 7. Window teardown runs cleanly even when session persistence is disabled and CatalogGeneration changed.
	closeCfg := t.TempDir()
	closeApp := newConfiguredApp("", settings.Store{Dir: closeCfg})
	defer closeApp.trust.wait()
	sess := &pluginFakeTerminalSession{title: "term-close", dir: ""}
	closeApp.terminals.groups.Set([]*terminalGroup{newTerminalGroup([]*terminalPane{{terminalSession: sess}})})
	ttClose := ui.NewTester(closeApp.view, 800, 600)
	// Bump CatalogGeneration before closing window.
	localesDir := filepath.Join(closeCfg, locpack.DirName)
	_ = os.MkdirAll(localesDir, 0o755)
	_ = os.WriteFile(filepath.Join(localesDir, "fr.json"), []byte(`{"settings":"Paramètres"}`), 0o644)
	closeApp.reloadLocpacks()
	if sess.closed {
		t.Fatal("reloadLocpacks closed terminal before window close")
	}
	closeApp.windowClosing.Store(true)
	ttClose.Close()
	if !sess.closed {
		t.Fatal("window close did not tear down live terminal after CatalogGeneration bump")
	}

	// 8. Concurrent a.registry() reads and a.reloadPlugins() are race-free.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 30; i++ {
			_ = a.registry().Named("Go")
			_ = a.iconLanguageID("main.go")
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			a.reloadPlugins()
		}
	}()
	wg.Wait()
}

func TestPluginBigLineHelperProcess(t *testing.T) {
	if os.Getenv("MTE_PLUGIN_BIGLINE_HELPER") != "1" {
		return
	}
	_, _ = os.Stdout.WriteString(strings.Repeat("A", 350000) + "\n")
	os.Exit(0)
}

func TestPluginCrossPlatformFixes(t *testing.T) {
	// 1. CmdOrCtrl / Mod map to platform primary modifier (ui.Cmd).
	if h, ok := parseHotkey("CmdOrCtrl+Shift+P"); !ok || h != keyOf(ui.Cmd|ui.Shift, ui.KeyP) {
		t.Fatalf("parseHotkey(CmdOrCtrl+Shift+P) = (%+v, %v), want %+v", h, ok, keyOf(ui.Cmd|ui.Shift, ui.KeyP))
	}
	if h, ok := parseHotkey("Mod+S"); !ok || h != keyOf(ui.Cmd, ui.KeyS) {
		t.Fatalf("parseHotkey(Mod+S) = (%+v, %v), want %+v", h, ok, keyOf(ui.Cmd, ui.KeyS))
	}

	// 2. resolveCommandProgram resolves bare names from env PATH and Windows SystemRoot powershell.exe.
	fakeSysRoot := t.TempDir()
	psDir := filepath.Join(fakeSysRoot, "System32", "WindowsPowerShell", "v1.0")
	if err := os.MkdirAll(psDir, 0o755); err != nil {
		t.Fatal(err)
	}
	psExe := filepath.Join(psDir, "powershell.exe")
	if err := os.WriteFile(psExe, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := resolveCommandProgram("powershell.exe", []string{"SystemRoot=" + fakeSysRoot}, "windows"); got != psExe {
		t.Fatalf("resolveCommandProgram(powershell.exe) = %q, want %q", got, psExe)
	}
	binDir := t.TempDir()
	toolName := "mte-custom-tool"
	toolFile := toolName
	if runtime.GOOS == "windows" {
		toolFile += ".cmd"
	}
	toolPath := filepath.Join(binDir, toolFile)
	if err := os.WriteFile(toolPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := resolveCommandProgram(toolName, []string{"PATH=" + binDir}, runtime.GOOS); got != toolPath {
		t.Fatalf("resolveCommandProgram(%q) = %q, want %q", toolName, got, toolPath)
	}

	// 3. Plugin formatter & LSP matching handles Windows .exe/.cmd extensions case-insensitively.
	winFmts := []builtinFormatter{{
		name:       "myfmt",
		command:    []string{"myfmt.exe", "--stdin"},
		languages:  []string{"acmelang"},
		localPaths: []string{"bin/myfmt"},
		pluginID:   "acme.win",
		pluginDir:  "/opt/win",
	}}
	if matched, ok := matchPluginFormatterProgram("MYFMT.CMD", "acmelang", winFmts); !ok || matched.pluginID != "acme.win" {
		t.Fatalf("matchPluginFormatterProgram failed for Windows extension/case: ok=%v matched=%+v", ok, matched)
	}
	if lp := localPathsForFormatterProgramWithPlugins("myfmt.exe", "acmelang", winFmts); !slices.Equal(lp, []string{"bin/myfmt"}) {
		t.Fatalf("localPathsForFormatterProgramWithPlugins = %v, want [bin/myfmt]", lp)
	}
	winLSPs := []builtinLSPServer{{
		name:      "my-lsp",
		command:   []string{"my-lsp.exe", "--stdio"},
		languages: []string{"acmelang"},
		pluginID:  "acme.win",
	}}
	if srv, ok := mergedServerNamed("my-lsp.cmd", winLSPs); !ok || srv.pluginID != "acme.win" {
		t.Fatalf("mergedServerNamed(my-lsp.cmd) failed: ok=%v srv=%+v", ok, srv)
	}
	if srv, ok := mergedServerNamed("GOPLS.EXE", nil); !ok || srv.name != "gopls" {
		t.Fatalf("mergedServerNamed(GOPLS.EXE) failed: ok=%v srv=%+v", ok, srv)
	}
}
