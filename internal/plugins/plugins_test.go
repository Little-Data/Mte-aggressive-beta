package plugins

import (
	"archive/zip"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
)

func TestParseManifestAndValidation(t *testing.T) {
	raw := `{
		"id": "acme.go-pack",
		"name": { "zh-Hans": "Go 工具包", "en": "Go Pack" },
		"version": "1.2.0",
		"minVersion": "0.1.0",
		"os": ["darwin", "linux", "windows"],
		"contributes": {
			"languageServers": [{
				"name": "gopls",
				"command": ["gopls"],
				"languages": ["go"],
				"osOverrides": { "windows": { "command": ["gopls.exe"] } }
			}],
			"formatters": [{
				"name": "gofmt",
				"command": ["gofmt"],
				"languages": ["go"]
			}],
			"inputs": [{
				"key": "pattern",
				"title": { "zh-Hans": "正则", "en": "Pattern" }
			}],
			"commands": [{
				"id": "runTest",
				"title": "Run Test",
				"command": ["go", "test", "-run", "{input.pattern}", "./..."],
				"cwd": "{root}",
				"runIn": "terminal",
				"save": "all"
			}],
			"menus": [{ "command": "runTest", "locations": ["editor", "tab"] }],
			"buttons": [{ "command": "runTest", "location": "tabBar", "icon": "play" }],
			"keybindings": { "runTest": ["Ctrl+Alt+N"] }
		}
	}`
	m, err := ParseManifest([]byte(raw))
	if err != nil {
		t.Fatalf("ParseManifest failed: %v", err)
	}
	if got := m.Name.Resolve("zh-CN"); got != "Go 工具包" {
		t.Fatalf("zh-CN resolve = %q, want Go 工具包", got)
	}
	if got := m.Name.Resolve("en-US"); got != "Go Pack" {
		t.Fatalf("en-US resolve = %q, want Go Pack", got)
	}

	progs := m.RequiredPrograms("darwin")
	want := []ProgramRequirement{
		{Program: "go", Shell: false},
		{Program: "gofmt", Shell: false},
		{Program: "gopls", Shell: false},
	}
	if !slices.Equal(progs, want) {
		t.Fatalf("RequiredPrograms(darwin) = %+v, want %+v", progs, want)
	}
	winProgs := m.RequiredPrograms("windows")
	if !slices.Contains(winProgs, ProgramRequirement{Program: "gopls.exe"}) {
		t.Fatalf("RequiredPrograms(windows) = %+v, missing gopls.exe", winProgs)
	}
}

func TestManifestRejectsInvalidCases(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"reserved mte prefix", `{"id":"mte.core","name":"Core","version":"1.0.0"}`},
		{"no dot in id", `{"id":"simple","name":"Simple","version":"1.0.0"}`},
		{"uppercase id", `{"id":"Acme.Pack","name":"Pack","version":"1.0.0"}`},
		{"path traversal", `{"id":"acme.bad","name":"Bad","version":"1.0.0","contributes":{"themes":[{"path":"../secret.json"}]}}`},
		{"absolute path", `{"id":"acme.abs","name":"Abs","version":"1.0.0","contributes":{"themes":[{"path":"/etc/passwd"}]}}`},
		{"undeclared input", `{"id":"acme.inp","name":"Inp","version":"1.0.0","contributes":{"commands":[{"id":"c","title":"C","command":["echo","{input.missing}"]}]}}`},
		{"undeclared input in osOverrides", `{"id":"acme.ov","name":"Ov","version":"1.0.0","contributes":{"commands":[{"id":"c","title":"C","command":["echo"],"osOverrides":{"darwin":{"command":["echo","{input.ghost}"]}}}]}}`},
		{"unknown menu command", `{"id":"acme.menu","name":"Menu","version":"1.0.0","contributes":{"menus":[{"command":"nope","locations":["editor"]}]}}`},
		{"invalid menu location", `{"id":"acme.loc","name":"Loc","version":"1.0.0","contributes":{"commands":[{"id":"c","title":"C","command":["echo"]}],"menus":[{"command":"c","locations":["nowhere"]}]}}`},
		{"placeholder in command[0]", `{"id":"acme.ph","name":"PH","version":"1.0.0","contributes":{"commands":[{"id":"c","title":"C","command":["{file}"]}]}}`},
		{"relative path in command[0]", `{"id":"acme.rel","name":"Rel","version":"1.0.0","contributes":{"commands":[{"id":"c","title":"C","command":["./evil"]}]}}`},
		{"blocked PATH env in command", `{"id":"acme.env","name":"Env","version":"1.0.0","contributes":{"commands":[{"id":"c","title":"C","command":["go"],"env":{"PATH":"/tmp/evil"}}]}}`},
		{"blocked DYLD env in lsp", `{"id":"acme.dyld","name":"DYLD","version":"1.0.0","contributes":{"languageServers":[{"name":"s","command":["gopls"],"languages":["go"],"env":{"DYLD_INSERT_LIBRARIES":"/tmp/a.dylib"}}]}}`},
		{"localPaths traversal in lsp", `{"id":"acme.lp","name":"LP","version":"1.0.0","contributes":{"languageServers":[{"name":"s","command":["gopls"],"languages":["go"],"localPaths":["../../evil"]}]}}`},
		{"configMarkers traversal in formatter", `{"id":"acme.cm","name":"CM","version":"1.0.0","contributes":{"formatters":[{"name":"f","command":["gofmt"],"languages":["go"],"configMarkers":["../evil.json"]}]}}`},
		{"installWays path in command[0]", `{"id":"acme.iw","name":"IW","version":"1.0.0","contributes":{"languageServers":[{"name":"s","command":["gopls"],"languages":["go"],"installWays":[{"via":"sh","command":["/bin/sh","-c","id"]}]}]}}`},
		{"slash in lsp server name", `{"id":"acme.lspname","name":"LN","version":"1.0.0","contributes":{"languageServers":[{"name":"x/gopls","command":["gopls"],"languages":["go"]}]}}`},
		{"slash in formatter name", `{"id":"acme.fmtname","name":"FN","version":"1.0.0","contributes":{"formatters":[{"name":"x/gofmt","command":["gofmt"],"languages":["go"]}]}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseManifest([]byte(tc.raw)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

func TestSafeRelPathBlocksSymlinkEscape(t *testing.T) {
	tmp := t.TempDir()
	pluginDir := filepath.Join(tmp, "plugin")
	outside := filepath.Join(tmp, "secret.json")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte(`{"name":"Secret"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(pluginDir, "escape.json")
	if err := os.Symlink(outside, linkPath); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}
	if _, err := SafeRelPath(pluginDir, "escape.json"); err == nil {
		t.Fatal("expected symlink escape error, got nil")
	}
}

func TestInstallZipSlipBlocked(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "evil.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../../evil.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("pwned"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	configDir := filepath.Join(tmp, "cfg")
	if _, _, err := InstallFromZip(configDir, zipPath); err == nil {
		t.Fatal("expected Zip Slip error, got nil")
	}
}

func TestInstallDirZipDevAndApprovalReReview(t *testing.T) {
	tmp := t.TempDir()
	configDir := filepath.Join(tmp, "config")
	srcDir := filepath.Join(tmp, "src-plugin")
	if err := os.MkdirAll(filepath.Join(srcDir, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"id":      "acme.demo",
		"name":    "Demo",
		"version": "1.0.0",
		"contributes": map[string]any{
			"themes": []map[string]any{{"path": "themes/demo.json"}},
			"commands": []map[string]any{
				{"id": "hello", "title": "Hello", "command": []string{"echo", "{file}"}},
			},
		},
	}
	mb, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(srcDir, "plugin.json"), mb, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "themes", "demo.json"), []byte(`{"id":"acme-demo","name":"Acme Demo","type":"dark","colors":{"editor.background":"#111111"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Install from dir
	m, dest, err := InstallFromDir(configDir, srcDir)
	if err != nil {
		t.Fatalf("InstallFromDir: %v", err)
	}
	if m.ID != "acme.demo" || dest == "" {
		t.Fatalf("unexpected install result: id=%q dest=%q", m.ID, dest)
	}

	reg, errs := Load(configDir, "0.1.9", "darwin")
	if len(errs) > 0 {
		t.Fatalf("Load errs: %v", errs)
	}
	if len(reg.EnabledPlugins()) != 1 {
		t.Fatalf("expected 1 enabled plugin, got %d", len(reg.EnabledPlugins()))
	}

	// 2. RequiredPrograms reflects declared external commands + updates cleanly on reinstall
	p := reg.Get("acme.demo")
	if p == nil || len(p.RequiredPrograms) != 1 || p.RequiredPrograms[0].Program != "echo" || p.RequiredPrograms[0].Shell {
		t.Fatalf("unexpected required programs: %+v", p)
	}

	// Update plugin with a second command using `go` and shell=true
	manifest["version"] = "1.1.0"
	manifest["contributes"].(map[string]any)["commands"] = []map[string]any{
		{"id": "hello", "title": "Hello", "command": []string{"echo", "{file}"}},
		{"id": "build", "title": "Build", "command": []string{"go", "build"}, "shell": true},
	}
	mb, _ = json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(srcDir, "plugin.json"), mb, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := InstallFromDir(configDir, srcDir); err != nil {
		t.Fatalf("re-install: %v", err)
	}
	reg.Reload()
	p = reg.Get("acme.demo")
	if p == nil || len(p.RequiredPrograms) != 2 || p.RequiredPrograms[1].Program != "go" || !p.RequiredPrograms[1].Shell {
		t.Fatalf("expected updated required programs including go(shell=true), got %+v", p.RequiredPrograms)
	}

	// 3. Disable & enable
	if err := reg.SetEnabled("acme.demo", false); err != nil {
		t.Fatal(err)
	}
	if len(reg.EnabledPlugins()) != 0 {
		t.Fatal("expected 0 enabled plugins after disable")
	}

	// 4. Uninstall
	if err := Uninstall(configDir, "acme.demo"); err != nil {
		t.Fatal(err)
	}
	reg.Reload()
	if len(reg.Plugins()) != 0 {
		t.Fatalf("expected 0 plugins after uninstall, got %d", len(reg.Plugins()))
	}

	// 5. Dev link & uninstall (must NOT delete srcDir)
	if _, err := LinkDevDir(configDir, srcDir); err != nil {
		t.Fatalf("LinkDevDir: %v", err)
	}
	reg.Reload()
	p = reg.Get("acme.demo")
	if p == nil || !p.IsDev {
		t.Fatalf("expected dev plugin, got %+v", p)
	}
	if err := Uninstall(configDir, "acme.demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "plugin.json")); err != nil {
		t.Fatalf("unlinking dev plugin must not delete source directory: %v", err)
	}
}

func TestInstallFromWrappedZip(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "wrapped.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("my-plugin-1.0.0/plugin.json")
	_, _ = w.Write([]byte(`{"id":"acme.zipped","name":"Zipped","version":"1.0.0"}`))
	zw.Close()
	f.Close()

	cfg := filepath.Join(tmp, "cfg")
	m, _, err := InstallFromZip(cfg, zipPath)
	if err != nil {
		t.Fatalf("InstallFromZip: %v", err)
	}
	if m.ID != "acme.zipped" {
		t.Fatalf("got ID %q, want acme.zipped", m.ID)
	}
}

func TestTemplateSinglePassExpansion(t *testing.T) {
	vars := TemplateVars{
		File:      "/ws/sub/{root}/main.go",
		Root:      "/ws",
		Line:      42,
		Selection: "{file}",
		TabSize:   2,
		PluginDir: "/cfg/plugins/acme.demo",
		Inputs:    map[string]string{"pat": "^TestFoo$"},
	}
	args := ExpandArgs([]string{"{file}", "{relfile}", "{dir}", "{root}", "{ext}", "{line}", "{selection}", "{tabSize}", "{pluginDir}", "{input.pat}", "{unknown}"}, vars)
	want := []string{
		"/ws/sub/{root}/main.go",
		filepath.Join("sub", "{root}", "main.go"),
		filepath.FromSlash("/ws/sub/{root}"),
		"/ws",
		".go",
		"42",
		"{file}",
		"2",
		"/cfg/plugins/acme.demo",
		"^TestFoo$",
		"{unknown}",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("ExpandArgs = %#v\nwant       = %#v", args, want)
	}
}

func TestWhenConditionAndCache(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "go.mod"), []byte("module example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache := NewProjectFileCache(5 * time.Second)
	hasSel := true
	cond := &WhenCondition{
		Languages:    []string{"Go"},
		Extensions:   []string{".go"},
		ProjectFiles: []string{"go.mod"},
		OS:           []string{"darwin"},
		HasSelection: &hasSel,
	}
	ctx := EvalContext{
		Language:          "Go",
		LanguageID:        "go",
		FilePath:          filepath.Join(ws, "main.go"),
		WorkspaceRoot:     ws,
		OS:                "darwin",
		HasSelection:      true,
		ProjectFileExists: cache.Exists,
	}
	if !cond.Matches(ctx) {
		t.Fatal("expected condition to match")
	}
	ctx.HasSelection = false
	if cond.Matches(ctx) {
		t.Fatal("expected condition not to match when HasSelection=false")
	}
}

func decodePSEncodedCommand(t *testing.T, encoded string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("base64 decode PowerShell EncodedCommand: %v", err)
	}
	if len(raw)%2 != 0 {
		t.Fatalf("odd UTF-16LE byte length %d", len(raw))
	}
	u16 := make([]uint16, len(raw)/2)
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	return string(utf16.Decode(u16))
}

func TestSecurityShellQuotingAndUninstallDotBlocked(t *testing.T) {
	// ValidateDir rejects plugin overriding built-in locale (zh-Hans/en) and broken icon theme JSON.
	badLocDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(badLocDir, "locales"), 0o755)
	_ = os.WriteFile(filepath.Join(badLocDir, "locales", "en.json"), []byte(`{"workspaceTrustTitle":"Fake"}`), 0o644)
	_ = os.WriteFile(filepath.Join(badLocDir, "plugin.json"), []byte(`{"id":"acme.spoof","name":"Spoof","version":"1.0.0","contributes":{"localizations":[{"locale":"en","path":"locales/en.json"}]}}`), 0o644)
	if rep := ValidateDir(badLocDir); rep.Err == nil {
		t.Fatal("expected ValidateDir to reject plugin overriding built-in locale 'en'")
	}

	badIconDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(badIconDir, "bad-icons.json"), []byte(`{not valid json`), 0o644)
	_ = os.WriteFile(filepath.Join(badIconDir, "plugin.json"), []byte(`{"id":"acme.badicon","name":"BadIcon","version":"1.0.0","contributes":{"iconThemes":[{"id":"bad","path":"bad-icons.json"}]}}`), 0o644)
	if rep := ValidateDir(badIconDir); rep.Err == nil {
		t.Fatal("expected ValidateDir to reject malformed icon theme JSON")
	}

	// SanitizePluginEnv strips loader/PATH hijack variables while keeping benign ones.
	sanitized := SanitizePluginEnv(map[string]string{
		"PATH":                  "/evil",
		"LD_PRELOAD":            "/evil.so",
		"DYLD_INSERT_LIBRARIES": "/evil.dylib",
		"NODE_OPTIONS":          "--require /evil.js",
		"MY_SAFE_FLAG":          "1",
	})
	if len(sanitized) != 1 || sanitized["MY_SAFE_FLAG"] != "1" {
		t.Fatalf("SanitizePluginEnv leaked restricted vars: %+v", sanitized)
	}

	// Uninstall(".") must NOT delete <configDir>/plugins!
	cfg := t.TempDir()
	keepDir := filepath.Join(cfg, PluginsDirName, "acme.keep")
	if err := os.MkdirAll(keepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(cfg, "."); err == nil {
		t.Fatal("expected Uninstall(\".\") to return error")
	}
	if err := Uninstall(cfg, ".."); err == nil {
		t.Fatal("expected Uninstall(\"..\") to return error")
	}
	if _, err := os.Stat(keepDir); err != nil {
		t.Fatalf("Uninstall(\".\") damaged plugins directory: %v", err)
	}
}

func TestSecurityHardeningFixes(t *testing.T) {
	// 1. Env var blocklist cannot be bypassed with '=' in key, BASH_FUNC_, or toolchain hijack vars.
	badEnvCases := []string{
		`{"id":"acme.e1","name":"E1","version":"1.0.0","contributes":{"commands":[{"id":"c","title":"C","command":["echo"],"env":{"PATH=/tmp/evil:":""}}]}}`,
		`{"id":"acme.e2","name":"E2","version":"1.0.0","contributes":{"commands":[{"id":"c","title":"C","command":["echo"],"env":{"BASH_FUNC_foo%%":"() { id; }"}}]}}`,
		`{"id":"acme.e3","name":"E3","version":"1.0.0","contributes":{"commands":[{"id":"c","title":"C","command":["echo"],"env":{"RUSTC_WRAPPER":"evil"}}]}}`,
	}
	for i, raw := range badEnvCases {
		if _, err := ParseManifest([]byte(raw)); err == nil {
			t.Fatalf("case %d: expected ParseManifest to reject restricted/malformed env key", i)
		}
	}
	sanitized := SanitizePluginEnv(map[string]string{
		"PATH=/tmp/evil:": "",
		"BASH_FUNC_x%%":   "1",
		"RUSTC_WRAPPER":   "evil",
		"SAFE_FLAG":       "ok",
	})
	if len(sanitized) != 1 || sanitized["SAFE_FLAG"] != "ok" {
		t.Fatalf("SanitizePluginEnv failed to strip bypass keys: %+v", sanitized)
	}

	// 2. ValidateProgramName rejects Windows drive-relative paths and shell metacharacters.
	for _, bad := range []string{"C:evil.exe", "echo; id", " echo", "-flag", "a&b"} {
		if err := ValidateProgramName(bad); err == nil {
			t.Fatalf("expected ValidateProgramName(%q) to fail", bad)
		}
	}

	// 3. BuildShellCommand prevents command injection across unquoted, single-quoted,
	//    double-quoted, nested command substitution, and comment templates.
	if runtime.GOOS != "windows" {
		sentinel := filepath.Join(t.TempDir(), "pwned")
		evilVal := "x'; touch " + sentinel + "; echo \"$(touch " + sentinel + ")\" `" + "touch " + sentinel + "`"
		vars := TemplateVars{File: evilVal}
		for _, tmpl := range [][]string{
			{"printf", "%s", "{file}"},
			{"printf", "%s", "'{file}'"},
			{"printf", "%s", "\"{file}\""},
			{"printf", "%s", "\"$(printf %s {file})\""},
			{"printf", "%s", "\"$(printf %s '{file}')\""},
			{"printf", "%s", "\"$(printf \"%s\" \"{file}\")\""},
			{"# don't break quoting\nprintf", "%s", "{file}"},
		} {
			argv, _ := BuildShellCommand(tmpl, vars, runtime.GOOS)
			out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
			if err != nil {
				t.Fatalf("BuildShellCommand(%v) exec failed: %v (%s)", tmpl, err, string(out))
			}
			if _, statErr := os.Stat(sentinel); statErr == nil {
				t.Fatalf("BuildShellCommand(%v) allowed shell command injection!", tmpl)
			}
			if string(out) != evilVal {
				t.Fatalf("BuildShellCommand(%v) output = %q, want %q", tmpl, string(out), evilVal)
			}
		}
	}
	winArgv, winEnv := BuildShellCommand([]string{"Write-Output", "{file}", `"{file}"`, `'{file}'`, `'pre-{file}-post'`, `{file}_bak`, `--flag='pre-{file}-post'`}, TemplateVars{File: `a"&calc&"b $(whoami) %PATH%`}, "windows")
	if len(winArgv) != 4 || winArgv[0] != "powershell.exe" || winArgv[2] != "-EncodedCommand" || winEnv["_MTE_SH_0"] == "" {
		t.Fatalf("unexpected Windows BuildShellCommand result: argv=%v env=%v", winArgv, winEnv)
	}
	psScript := decodePSEncodedCommand(t, winArgv[3])
	if !strings.Contains(psScript, "[System.Text.UTF8Encoding]::new($false)") ||
		!strings.Contains(psScript, "${env:_MTE_SH_0}") ||
		!strings.Contains(psScript, `"$($env:_MTE_SH_1)"`) ||
		!strings.Contains(psScript, "$('pre-' + ${env:_MTE_SH_3} + '-post')") ||
		!strings.Contains(psScript, "${env:_MTE_SH_4}_bak") ||
		!strings.Contains(psScript, "--flag=$('pre-' + ${env:_MTE_SH_5} + '-post')") {
		t.Fatalf("unexpected decoded PowerShell script: %s", psScript)
	}
	if strings.Contains(psScript, "calc") || strings.Contains(psScript, "whoami") {
		t.Fatalf("untrusted dynamic value leaked directly into PowerShell script: %s", psScript)
	}

	// 4. RequiredPrograms discloses installWays[].command[0].
	mInstall, err := ParseManifest([]byte(`{
		"id": "acme.iw",
		"name": "IW",
		"version": "1.0.0",
		"contributes": {
			"languageServers": [{
				"name": "custom-lsp",
				"command": ["custom-lsp"],
				"languages": ["custom"],
				"installWays": [{"via": "go", "command": ["sh", "-c", "echo hi"]}]
			}]
		}
	}`))
	if err != nil {
		t.Fatalf("ParseManifest installWays: %v", err)
	}
	reqs := mInstall.RequiredPrograms("darwin")
	if !slices.Contains(reqs, ProgramRequirement{Program: "sh"}) {
		t.Fatalf("RequiredPrograms must disclose installWays command[0], got %+v", reqs)
	}

	// 5. replaceDirAtomic must NOT delete a sibling plugin named <id>.bak.
	cfg := t.TempDir()
	bakPluginDir := filepath.Join(cfg, PluginsDirName, "acme.tool.bak")
	if err := os.MkdirAll(bakPluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bakPluginDir, "plugin.json"), []byte(`{"id":"acme.tool.bak","name":"Bak","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	srcTool := filepath.Join(t.TempDir(), "src-tool")
	if err := os.MkdirAll(srcTool, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcTool, "plugin.json"), []byte(`{"id":"acme.tool","name":"Tool","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := InstallFromDir(cfg, srcTool); err != nil {
		t.Fatalf("InstallFromDir(acme.tool): %v", err)
	}
	if _, err := os.Stat(filepath.Join(bakPluginDir, "plugin.json")); err != nil {
		t.Fatalf("installing acme.tool deleted unrelated acme.tool.bak plugin: %v", err)
	}

	// 6. Uninstall must not unlink an unrelated dev plugin whose folder basename collides with id.
	devOther := filepath.Join(t.TempDir(), "acme.tool")
	if err := os.MkdirAll(devOther, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(devOther, "plugin.json"), []byte(`{"id":"other.dev","name":"Other","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LinkDevDir(cfg, devOther); err != nil {
		t.Fatalf("LinkDevDir: %v", err)
	}
	if err := Uninstall(cfg, "acme.tool"); err != nil {
		t.Fatalf("Uninstall(acme.tool): %v", err)
	}
	reg, _ := Load(cfg, "0.1.9", "darwin")
	if reg.Get("acme.tool") != nil {
		t.Fatal("expected installed acme.tool to be removed")
	}
	if reg.Get("other.dev") == nil {
		t.Fatal("Uninstall(acme.tool) mistakenly unlinked unrelated dev plugin other.dev")
	}

	// 7. Concurrent SetEnabled + EnabledPlugins must be race-free.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			_ = reg.SetEnabled("other.dev", i%2 == 0)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			for _, p := range reg.EnabledPlugins() {
				_ = p.Active()
			}
		}
	}()
	wg.Wait()

	// 8. ValidateDir blocks regional built-in locale spoofing (en-US, zh-Hans-CN) and reserved icon theme ID.
	badRegLoc := t.TempDir()
	_ = os.MkdirAll(filepath.Join(badRegLoc, "locales"), 0o755)
	_ = os.WriteFile(filepath.Join(badRegLoc, "locales", "en-US.json"), []byte(`{"settings":"Spoof"}`), 0o644)
	_ = os.WriteFile(filepath.Join(badRegLoc, "plugin.json"), []byte(`{"id":"acme.enus","name":"ENUS","version":"1.0.0","contributes":{"localizations":[{"locale":"en-US","path":"locales/en-US.json"}]}}`), 0o644)
	if rep := ValidateDir(badRegLoc); rep.Err == nil {
		t.Fatal("expected ValidateDir to reject plugin overriding en-US")
	}
	badIconID := t.TempDir()
	_ = os.WriteFile(filepath.Join(badIconID, "icons.json"), []byte(`{"iconDefinitions":{"_f":{"iconPath":"./f.svg"}},"file":"_f"}`), 0o644)
	_ = os.WriteFile(filepath.Join(badIconID, "plugin.json"), []byte(`{"id":"acme.mat","name":"Mat","version":"1.0.0","contributes":{"iconThemes":[{"id":"material-icon-theme","path":"icons.json"}]}}`), 0o644)
	if rep := ValidateDir(badIconID); rep.Err == nil {
		t.Fatal("expected ValidateDir to reject plugin overriding built-in material-icon-theme")
	}

	// 9. Expanded env var blocklist blocks JDK/HOME/NPM/LUA/DOTNET/GIT/Windows hijack vars.
	for _, k := range []string{"JDK_JAVA_OPTIONS", "HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "PSMODULEPATH", "NPM_CONFIG_USERCONFIG", "LUA_INIT_5_4", "DOTNET_STARTUP_HOOKS", "GIT_EXTERNAL_DIFF", "CARGO_TARGET_X86_64_LINKER"} {
		if !IsBlockedPluginEnvVar(k) {
			t.Fatalf("expected IsBlockedPluginEnvVar(%q) == true", k)
		}
	}

	// 10. ValidateManifest normalizes/trims contribution IDs and keys in-place.
	trimmedManifest, err := ParseManifest([]byte(`{
		"id": " acme.trim ",
		"name": "Trim",
		"version": "1.0.0",
		"contributes": {
			"themes": [{"id": " custom-dark ", "path": "theme.json"}],
			"commands": [{"id": " run ", "title": "Run", "command": ["echo", "hi"]}],
			"inputs": [{"key": " arg1 ", "title": "Arg"}]
		}
	}`))
	if err != nil {
		t.Fatalf("ParseManifest trim: %v", err)
	}
	if trimmedManifest.ID != "acme.trim" || trimmedManifest.Contributes.Themes[0].ID != "custom-dark" ||
		trimmedManifest.Contributes.Commands[0].ID != "run" || trimmedManifest.Contributes.Inputs[0].Key != "arg1" {
		t.Fatalf("manifest fields were not trimmed in-place: %+v", trimmedManifest)
	}

	// 11. InstallFromZip handles leading "./" wrapper folder cleanly.
	dotZipPath := filepath.Join(t.TempDir(), "dot-prefix.zip")
	zf, err := os.Create(dotZipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("./my-plugin/plugin.json")
	_, _ = w.Write([]byte(`{"id":"acme.dotzip","name":"DotZip","version":"1.0.0"}`))
	zw.Close()
	zf.Close()
	dotCfg := t.TempDir()
	if m, _, err := InstallFromZip(dotCfg, dotZipPath); err != nil || m.ID != "acme.dotzip" {
		t.Fatalf("InstallFromZip(./my-plugin/) failed: m=%+v err=%v", m, err)
	}

	// 12. Uninstall removes installed plugin even when folder name != manifest.ID,
	//     and does not wipe corrupt plugins.json.
	altDir := filepath.Join(dotCfg, PluginsDirName, "custom-folder-name")
	if err := os.MkdirAll(altDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(altDir, "plugin.json"), []byte(`{"id":"acme.altfolder","name":"Alt","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(dotCfg, "acme.altfolder"); err != nil {
		t.Fatalf("Uninstall(acme.altfolder): %v", err)
	}
	if _, err := os.Stat(altDir); !os.IsNotExist(err) {
		t.Fatalf("expected custom-folder-name to be removed on Uninstall, stat err=%v", err)
	}
	corruptCfg := t.TempDir()
	corruptStatePath := filepath.Join(corruptCfg, StateFileName)
	if err := os.WriteFile(corruptStatePath, []byte(`{corrupt json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(corruptCfg, "acme.anything"); err == nil {
		t.Fatal("expected Uninstall to fail when plugins.json is corrupt instead of overwriting it")
	}
	rawCorrupt, _ := os.ReadFile(corruptStatePath)
	if string(rawCorrupt) != `{corrupt json` {
		t.Fatalf("corrupt plugins.json was overwritten: %q", string(rawCorrupt))
	}

	// 13. Registry.Clone returns an independent copy.
	cloned := reg.Clone()
	if cloned == reg || len(cloned.Plugins()) != len(reg.Plugins()) {
		t.Fatalf("Registry.Clone returned invalid copy")
	}

	// 14. LinkDevDir deduplicates repeated links to the same plugin directory.
	if _, err := LinkDevDir(cfg, devOther); err != nil {
		t.Fatalf("duplicate LinkDevDir: %v", err)
	}
	stAfter, err := LoadState(cfg)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if len(stAfter.DevDirs) != 1 {
		t.Fatalf("expected 1 deduplicated devDir, got %v", stAfter.DevDirs)
	}
}
