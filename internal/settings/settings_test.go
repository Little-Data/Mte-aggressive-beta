package settings

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"mte/internal/pathutil"
)

func TestPathsAndLazyCreation(t *testing.T) {
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Default()
	if err != nil || s.Path("") != filepath.Join(base, mygo.App.Name(), "settings.json") {
		t.Fatalf("default = %v, %v", s, err)
	}
	tmp := t.TempDir()
	t.Chdir(tmp)
	s = Store{Dir: filepath.Join(tmp, "MTE")}
	abs, err := filepath.Abs("project")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(pathutil.Spelling(abs), WorkspaceDirName, "settings.json")
	if s.Path("./project") != want || s.Path(abs) != want {
		t.Fatalf("unexpected workspace path: %s (want %s)", s.Path("./project"), want)
	}
	for _, root := range []string{"", abs} {
		got, err := s.Load(root)
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("missing = %#v, %v", got, err)
		}
		if err := s.Save(root, got); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(s.Dir); !os.IsNotExist(err) {
		t.Fatalf("unexpected settings directory, stat = %v", err)
	}
	if _, err := os.Stat(filepath.Join(abs, WorkspaceDirName)); !os.IsNotExist(err) {
		t.Fatalf("unexpected workspace .mte directory, stat = %v", err)
	}
}

func TestScopesAndReplacement(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "MTE")}
	a, b := t.TempDir(), t.TempDir()
	want := map[string]Values{
		"": {"font": "用户", "key": ""},
		a:  {"font": "workspace A"},
		b:  {"font": "workspace B"},
	}
	for root, values := range want {
		if err := s.Save(root, values); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Save(a, nil); err != nil {
		t.Fatal(err)
	}
	want[a] = Values{}
	for root, values := range want {
		got, err := s.Load(root)
		if err != nil || got == nil || !maps.Equal(got, values) {
			t.Fatalf("%q: got %#v, %v", root, got, err)
		}
		if runtime.GOOS != "windows" {
			path := s.Path(root)
			wantFile, wantDir := os.FileMode(0o600), os.FileMode(0o700)
			if root != "" {
				wantFile, wantDir = 0o644, 0o755
			}
			for name, mode := range map[string]os.FileMode{path: wantFile, filepath.Dir(path): wantDir} {
				info, err := os.Stat(name)
				if err != nil || info.Mode().Perm() != mode {
					t.Fatalf("expected %o for %s, got %v, %v", mode, name, info, err)
				}
			}
		}
		if root != "" {
			if _, err := os.Stat(filepath.Join(root, WorkspaceDirName, "settings.json")); err != nil {
				t.Fatalf("expected workspace settings under .mte/settings.json: %v", err)
			}
		}
	}
}

func TestWorkspaceSpellingAndLegacySettings(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	base := t.TempDir()
	root, alias := filepath.Join(base, "Project"), filepath.Join(base, "project")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	// Legacy workspace settings under <store.Dir>/workspaces/ still load as fallback.
	if err := writeJSON(store.legacyWorkspacePath(pathutil.Spelling(root)), Values{"tabSize": "8"}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Load(root); err != nil || got["tabSize"] != "8" {
		t.Fatalf("legacy fallback failed: %v, %v", got, err)
	}
	// Saving writes to <root>/.mte/settings.json and overrides legacy.
	if err := store.Save(root, Values{"tabSize": "4"}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Load(root); err != nil || got["tabSize"] != "4" {
		t.Fatalf("saved project settings: %v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, WorkspaceDirName, "settings.json")); err != nil {
		t.Fatalf("missing .mte/settings.json: %v", err)
	}
	// Resetting to empty removes legacy fallback when .mte/settings.json is absent.
	_ = os.Remove(store.Path(root))
	if err := store.Save(root, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := store.Load(root); err != nil || len(got) != 0 {
		t.Fatalf("reset resurrected legacy value: %v, %v", got, err)
	}

	// Case-insensitive filesystem alias resolves to the same .mte/settings.json.
	if _, err := os.Stat(alias); !os.IsNotExist(err) {
		if store.Path(alias) != store.Path(root) {
			t.Fatalf("workspace aliases split configuration: %s vs %s", store.Path(alias), store.Path(root))
		}
	}
}

func TestCorruptAndOversizedSettings(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, contents := range []string{"", "{", "null", "[]", "{\"k\":\"\xff\"}", strings.Repeat(" ", maxBytes) + "{}"} {
		if err := os.WriteFile(s.Path(""), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Load(""); err == nil {
			t.Fatalf("accepted invalid data of length %d", len(contents))
		}
	}
	if err := s.Save("", Values{"k": "saved"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Save("", Values{"k": strings.Repeat("x", maxBytes)}); err == nil {
		t.Fatal("oversized save succeeded")
	}
	if got, err := s.Load(""); err != nil || got["k"] != "saved" {
		t.Fatalf("failed save overwrote file: %v, %v", got, err)
	}
}

func TestInvalidSettingEntriesIgnoredAndOverwrittenOnSave(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	raw := `{
		"format": {"onSave": true},
		"k": null,
		"num": 123,
		"files.exclude": "not-an-object",
		"workbench.colorCustomizations": null,
		"lsp.servers": 42,
		"format.commands": [],
		"format.onSaveExclude": {},
		"workbench.editorAssociations": "bad",
		"editor.fontSize": "15"
	}`
	if err := os.WriteFile(s.Path(""), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("")
	if err != nil {
		t.Fatalf("Load failed on invalid per-key entries: %v", err)
	}
	want := Values{"editor.fontSize": "15"}
	if !maps.Equal(got, want) {
		t.Fatalf("Load = %#v, want %#v", got, want)
	}
	// Saving updated settings overwrites the file and drops the invalid entries.
	got["editor.wordWrap"] = "true"
	if err := s.Save("", got); err != nil {
		t.Fatal(err)
	}
	reloaded, err := s.Load("")
	if err != nil || !maps.Equal(reloaded, got) {
		t.Fatalf("reloaded = %#v, %v", reloaded, err)
	}
	savedRaw, err := os.ReadFile(s.Path(""))
	if err != nil || strings.Contains(string(savedRaw), `"format"`) {
		t.Fatalf("expected invalid key to be overwritten on save: %s (%v)", savedRaw, err)
	}
}

func TestExcludeObjectRoundTrip(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	data := []byte(`{"files.exclude":{"**/node_modules":false,"!generated/keep":true,"**/*.log":true},"editor.fontSize":"14"}`)
	if err := os.WriteFile(s.Path(""), data, 0600); err != nil {
		t.Fatal(err)
	}
	v, err := s.Load("")
	if err != nil || v["editor.fontSize"] != "14" {
		t.Fatal(v, err)
	}
	rules, err := ParseExclusions(v[FilesExclude])
	if err != nil || !maps.Equal(rules, map[string]bool{"**/node_modules": false, "!generated/keep": true, "**/*.log": true}) {
		t.Fatal(rules, err)
	}
	v["editor.fontSize"] = "15"
	if err := s.Save("", v); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.Path(""))
	if err != nil || !strings.Contains(string(raw), `"files.exclude": {`) || !strings.Contains(string(raw), `"**/node_modules": false`) {
		t.Fatal(string(raw), err)
	}
	reloaded, err := s.Load("")
	if err != nil || !maps.Equal(v, reloaded) {
		t.Fatal(reloaded, err)
	}
	for _, bad := range []string{`null`, `"string"`, `[]`, `{"**/build":null}`, `{"**/bin":"true"}`} {
		if err := s.Save("", Values{FilesExclude: bad}); err == nil {
			t.Errorf("saved invalid rules %s", bad)
		}
		if err := os.WriteFile(s.Path(""), []byte(`{"files.exclude":`+bad+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Load(""); err != nil || len(got) != 0 {
			t.Errorf("expected invalid rules %s to be ignored, got %#v, %v", bad, got, err)
		}
	}
}

func TestSearchSettingsRoundTrip(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	data := []byte(`{"search.exclude":{"**/dist/":false,"**/*.min.js":true},"search.useIgnoreFiles":false,"search.useGlobalIgnoreFiles":false,"search.smartCase":true,"search.collapseResults":"alwaysCollapse","search.maxResults":5000}`)
	if err := os.WriteFile(s.Path(""), data, 0600); err != nil {
		t.Fatal(err)
	}
	v, err := s.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if v[SearchUseIgnoreFiles] != "false" || v[SearchUseGlobalIgnoreFiles] != "false" || v[SearchSmartCase] != "true" || v[SearchCollapseResults] != "alwaysCollapse" || v[SearchMaxResults] != "5000" {
		t.Fatalf("unexpected search settings: %#v", v)
	}
	rules, err := ParseExclusions(v[SearchExclude])
	if err != nil || !maps.Equal(rules, map[string]bool{"**/dist/": false, "**/*.min.js": true}) {
		t.Fatalf("unexpected search.exclude: %#v %v", rules, err)
	}
	if err := s.Save("", v); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.Path(""))
	if err != nil || !strings.Contains(string(raw), `"search.exclude": {`) {
		t.Fatalf("expected structured search.exclude in saved JSON: %s (%v)", raw, err)
	}
	reloaded, err := s.Load("")
	if err != nil || !maps.Equal(v, reloaded) {
		t.Fatalf("round-trip mismatch: got %#v want %#v (%v)", reloaded, v, err)
	}

	// VS Code style null for search.maxResults maps to "0" (unlimited).
	if err := os.WriteFile(s.Path(""), []byte(`{"search.maxResults":null}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load(""); err != nil || got[SearchMaxResults] != "0" {
		t.Fatalf("expected null search.maxResults to load as \"0\", got %#v (%v)", got, err)
	}
}

func TestThemeCustomizationRoundTrip(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	data := []byte(`{
		"workbench.colorTheme": "dark",
		"workbench.colorCustomizations": {"statusBar.background": "#112233", "[MTE Dark]": {"editor.background": "#121212"}},
		"editor.tokenColorCustomizations": {"keyword": "#ff00ff", "comment": {"foreground": "#778899", "fontStyle": "italic"}}
	}`)
	if err := os.WriteFile(s.Path(""), data, 0600); err != nil {
		t.Fatal(err)
	}
	v, err := s.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if v[ColorCustomizations] == "" || v[TokenColorCustomizations] == "" {
		t.Fatalf("missing customizations: %#v", v)
	}
	if err := s.Save("", v); err != nil {
		t.Fatal(err)
	}
	reloaded, err := s.Load("")
	if err != nil || !maps.Equal(v, reloaded) {
		t.Fatalf("round-trip mismatch: %#v vs %#v (err=%v)", reloaded, v, err)
	}
	for _, bad := range []string{`null`, `"#fff"`, `[]`} {
		if err := os.WriteFile(s.Path(""), []byte(`{"workbench.colorCustomizations":`+bad+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Load(""); err != nil || len(got) != 0 {
			t.Errorf("expected invalid colorCustomizations %s to be ignored, got %#v, %v", bad, got, err)
		}
	}
}

func TestNativeJSONBoolAndIntLiterals(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	raw := `{
		"editor.fontSize": 18,
		"editor.tabSize": 4,
		"editor.wordWrap": true,
		"workbench.editor.enablePreview": false,
		"files.autoSaveDelay": 500,
		"git.autofetch": true,
		"unknownNum": 42,
		"unknownBool": true
	}`
	if err := os.WriteFile(s.Path(""), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("")
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	want := Values{
		"editor.fontSize":                "18",
		"editor.tabSize":                 "4",
		"editor.wordWrap":                "true",
		"workbench.editor.enablePreview": "false",
		"files.autoSaveDelay":            "500",
		"git.autofetch":                  "true",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("Load = %#v, want %#v", got, want)
	}
}
