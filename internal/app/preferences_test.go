package app

import (
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mte/internal/settings"
	"mte/internal/textfile"
)

func preferenceApp(t *testing.T, root string, store settings.Store) (*app, *ui.Tester, *ui.Context) {
	t.Helper()
	a := newConfiguredApp(root, store)
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		a.view()
	}, 1050, 680)
	t.Cleanup(func() {
		tt.Close()
		a.prefs.wait()
	})
	return a, tt, c
}

func openPreferenceFile(t *testing.T, a *app, tt *ui.Tester, name string) *document {
	t.Helper()
	until(t, tt, func() bool { return tt.HasExactText(name) })
	click(t, tt, name)
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == name })
	return a.current()
}

func TestPreferencesDocumentDefaults(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "note.txt", "")
	write(t, root, "sample.go", "\ufeffpackage demo\n")
	user := settings.Values{
		tabSize: "2", indentMode: "spaces", wordWrap: "true", fontSize: "16",
		defaultLanguage: "TypeScript", fileEOL: "CRLF", fileEncoding: "GBK", lineNumbers: "relative",
	}
	if err := store.Save("", user); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(root, settings.Values{tabSize: "3", previewMode: "false"}); err != nil {
		t.Fatal(err)
	}
	a, tt, _ := preferenceApp(t, root, store)
	d := openPreferenceFile(t, a, tt, "note.txt")
	st := d.edit
	if st.TabSize != 3 || st.Indent != editor.IndentSpaces || !st.SoftWrap || st.Font.Size != 16 ||
		st.LineNumbers != editor.LineNumbersRelative || st.Buffer.Language() != a.languageNamed("TypeScript") ||
		d.encoding.Peek() != textfile.GBK || d.preview.Peek() || d.modified() {
		t.Fatalf("startup preferences not applied: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyTab)
	if got := st.Buffer.String(); got != "   " {
		t.Fatalf("Tab inserted %q", got)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Type("中文\n")
	tt.Key(ui.Cmd, ui.KeyS)
	until(t, tt, func() bool { return !d.saving.Peek() && !d.modified() })
	checkBytes(t, d, "\xd6\xd0\xce\xc4\r\n")

	goFile := openPreferenceFile(t, a, tt, "sample.go")
	if len(a.tabs.Peek()) != 2 || goFile.preview.Peek() || goFile.modified() ||
		goFile.edit.Buffer.Language() != a.languageNamed("Go") || goFile.endingLabel() != "LF" ||
		goFile.encoding.Peek() != textfile.UTF8BOM {
		t.Fatalf("defaults overrode detected format or enabled preview: %q", tt.Texts())
	}
}

func TestPreferencesAutoSaveAndWorkspaceSwitch(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, first, "first.txt", "one")
	write(t, second, "second.txt", "two")
	a, tt, c := preferenceApp(t, first, store)
	d := openPreferenceFile(t, a, tt, "first.txt")
	c.Post(func() {
		a.changePreference(userScope, wordWrap, "true")
		a.changePreference(workspaceScope, tabSize, "4")
		a.changePreference(workspaceScope, tabSize, "6")
		a.changePreference(userScope, tabSize, "3")
		a.changePreference(workspaceScope, previewMode, "false")
	})
	tt.Frame()
	if d.edit.TabSize != 6 || !d.edit.SoftWrap || d.preview.Peek() || d.modified() {
		t.Fatalf("live update failed: %q", tt.Texts())
	}

	// Switch without waiting for saves. Each queued write belongs to the
	// workspace it originated in, even if another folder is already open.
	tt.DropFiles(ui.Point{X: 500, Y: 300}, second)
	d = openPreferenceFile(t, a, tt, "second.txt")
	if d.edit.TabSize != 3 || !d.edit.SoftWrap || !d.preview.Peek() {
		t.Fatalf("first workspace settings leaked into second: %q", tt.Texts())
	}
	c.Post(func() { a.changePreference(workspaceScope, wordWrap, "false") })
	tt.Frame()
	tt.DropFiles(ui.Point{X: 500, Y: 300}, first)
	d = openPreferenceFile(t, a, tt, "first.txt")
	if d.edit.TabSize != 6 || !d.edit.SoftWrap || d.preview.Peek() {
		t.Fatalf("workspace settings not restored: %q", tt.Texts())
	}
	c.Post(func() { a.changePreference(workspaceScope, tabSize, "") })
	tt.Frame()
	if d.edit.TabSize != 3 {
		t.Fatal("clearing the override did not restore the user setting")
	}
	a.prefs.wait()
	for root, want := range map[string]settings.Values{
		"":     {tabSize: "3", wordWrap: "true"},
		first:  {previewMode: "false"},
		second: {wordWrap: "false"},
	} {
		got, err := store.Load(root)
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("scope %q: got %v, %v, want %v", root, got, err, want)
		}
	}
	restarted := newConfiguredApp(second, store)
	if restarted.pref(tabSize) != "3" || restarted.pref(wordWrap) != "false" || restarted.pref(previewMode) != "true" {
		t.Fatal("restarted editor did not load the saved settings")
	}
}

func TestPreferenceRestoresDefaultClearsOverride(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	a, tt, c := preferenceApp(t, root, store)
	c.Post(func() {
		a.changePreference(userScope, fontSize, "18")
		a.changePreference(userScope, wordWrap, "true")
		a.changePreference(workspaceScope, confirmDelete, "false")
	})
	tt.Frame()
	if a.prefs.layers[userScope].Peek()[fontSize] != "18" ||
		a.prefs.layers[userScope].Peek()[wordWrap] != "true" ||
		a.prefs.layers[workspaceScope].Peek()[confirmDelete] != "false" {
		t.Fatal("changed settings were not recorded")
	}
	c.Post(func() {
		a.changePreference(userScope, fontSize, "14")
		a.changePreference(userScope, wordWrap, "false")
		a.changePreference(workspaceScope, confirmDelete, "true")
	})
	tt.Frame()
	if _, ok := a.prefs.layers[userScope].Peek()[fontSize]; ok {
		t.Fatal("restoring the default font size still marks the setting modified")
	}
	if _, ok := a.prefs.layers[userScope].Peek()[wordWrap]; ok {
		t.Fatal("restoring the default word wrap still marks the setting modified")
	}
	if _, ok := a.prefs.layers[workspaceScope].Peek()[confirmDelete]; ok {
		t.Fatal("restoring the inherited value still marks the workspace setting modified")
	}
	a.prefs.wait()
	got, err := store.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("default values were still written to user settings: %v", got)
	}
	// A workspace override to the default value still overrides a non-default
	// user setting.
	c.Post(func() {
		a.changePreference(userScope, wordWrap, "true")
		a.changePreference(workspaceScope, wordWrap, "false")
	})
	tt.Frame()
	if a.prefs.layers[workspaceScope].Peek()[wordWrap] != "false" || a.prefs.get(wordWrap, workspaceScope) != "false" {
		t.Fatal("workspace override to the default value was dropped over a non-default user setting")
	}
	a.prefs.wait()
	// Default values already saved on disk are no longer treated as overrides.
	store2 := settings.Store{Dir: t.TempDir()}
	if err := store2.Save("", settings.Values{fontSize: "14", wordWrap: "false"}); err != nil {
		t.Fatal(err)
	}
	reloaded := newConfiguredApp(root, store2)
	if len(reloaded.prefs.layers[userScope].Peek()) != 0 {
		t.Fatalf("saved default values still mark settings modified: %v", reloaded.prefs.layers[userScope].Peek())
	}
}

func TestLiquidGlassSettingAnyTheme(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	a, tt, c := preferenceApp(t, root, store)
	tt.Frame()
	if a.pref(liquidGlass) != "true" {
		t.Fatalf("liquidGlass default = %q, want true", a.pref(liquidGlass))
	}
	for _, themeID := range []string{"light", "dark", "system"} {
		c.Post(func() { a.changePreference(userScope, colorTheme, themeID) })
		tt.Frame()
		if a.pref(liquidGlass) != "true" {
			t.Fatalf("liquid glass turned off when switching to theme %q", themeID)
		}
	}
	c.Post(func() { a.changePreference(userScope, liquidGlass, "false") })
	tt.Frame()
	if a.pref(liquidGlass) != "false" {
		t.Fatal("liquid glass setting did not turn off")
	}
	a.prefs.wait()
	got, err := store.Load("")
	if err != nil || got[liquidGlass] != "false" {
		t.Fatalf("saved liquid glass setting = %v, %v", got, err)
	}
	c.Post(func() { a.changePreference(userScope, liquidGlass, "true") })
	tt.Frame()
	if a.pref(liquidGlass) != "true" {
		t.Fatal("liquid glass setting did not turn back on")
	}
	if _, ok := a.prefs.layers[userScope].Peek()[liquidGlass]; ok {
		t.Fatal("turning liquid glass back to its default should clear the override")
	}
	a.prefs.wait()
}

func TestLiquidGlassFineTuneSettings(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	a, tt, c := preferenceApp(t, root, store)
	tt.Frame()
	if a.pref(liquidGlassTint) != "58" || a.pref(liquidGlassRadius) != "12" ||
		a.pref(liquidGlassGap) != "4" || a.pref(liquidGlassOverlayClarity) != "15" {
		t.Fatalf("unexpected fine-tune defaults: tint=%q radius=%q gap=%q clarity=%q",
			a.pref(liquidGlassTint), a.pref(liquidGlassRadius), a.pref(liquidGlassGap), a.pref(liquidGlassOverlayClarity))
	}
	if a.glassTintPercent() != 58 || a.glassRadiusValue() != 12 ||
		a.glassGapValue() != 4 || a.glassOverlayClarity() != 0.15 {
		t.Fatalf("runtime glass values differ from defaults: tint=%v radius=%v gap=%v clarity=%v",
			a.glassTintPercent(), a.glassRadiusValue(), a.glassGapValue(), a.glassOverlayClarity())
	}
	// Fine-tune rows only show while Liquid Glass is on.
	visible := func(key string) bool {
		for _, def := range preferences {
			if def.key == key {
				return a.preferenceVisible(def)
			}
		}
		return false
	}
	if !visible(liquidGlassTint) || !visible(liquidGlassRadius) || !visible(liquidGlassGap) || !visible(liquidGlassOverlayClarity) {
		t.Fatal("fine-tune settings should show while liquid glass is on by default")
	}
	c.Post(func() { a.changePreference(userScope, liquidGlass, "false") })
	tt.Frame()
	if visible(liquidGlassTint) || visible(liquidGlassRadius) || visible(liquidGlassGap) || visible(liquidGlassOverlayClarity) {
		t.Fatal("fine-tune settings should hide while liquid glass is off")
	}
	c.Post(func() { a.changePreference(userScope, liquidGlass, "true") })
	tt.Frame()
	c.Post(func() {
		a.changePreference(userScope, liquidGlassTint, "70")
		a.changePreference(userScope, liquidGlassRadius, "16")
		a.changePreference(userScope, liquidGlassGap, "8")
		a.changePreference(userScope, liquidGlassOverlayClarity, "35")
	})
	tt.Frame()
	if a.glassTintPercent() != 70 || a.glassRadiusValue() != 16 ||
		a.glassGapValue() != 8 || a.glassOverlayClarity() != 0.35 {
		t.Fatalf("runtime glass values did not follow settings: tint=%v radius=%v gap=%v clarity=%v",
			a.glassTintPercent(), a.glassRadiusValue(), a.glassGapValue(), a.glassOverlayClarity())
	}
	a.prefs.wait()
	got, err := store.Load("")
	if err != nil || got[liquidGlassTint] != "70" || got[liquidGlassRadius] != "16" ||
		got[liquidGlassGap] != "8" || got[liquidGlassOverlayClarity] != "35" {
		t.Fatalf("saved fine-tune settings = %v, %v", got, err)
	}
}

func TestPreferencesInvalidValuesFallBack(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	if err := store.Save("", settings.Values{tabSize: "2", wordWrap: "true", defaultLanguage: "missing"}); err != nil {
		t.Fatal(err)
	}
	work := settings.Values{tabSize: "99", wordWrap: "sometimes", fileEOL: "unknown", fontSize: "16"}
	if err := store.Save(root, work); err != nil {
		t.Fatal(err)
	}
	a := newConfiguredApp(root, store)
	effective := settings.Values{tabSize: "2", wordWrap: "true", defaultLanguage: "plain", fileEOL: "auto", fontSize: "16"}
	for key, want := range effective {
		if got := a.pref(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if got, err := store.Load(root); err != nil || !maps.Equal(got, work) {
		t.Fatalf("startup rewrote invalid values: %v, %v", got, err)
	}
}

func TestPreferencesMalformedEntryIgnoredAndOverwritten(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	raw := `{"format": {"onSave": true}, "editor.fontSize": "16"}`
	if err := os.WriteFile(store.Path(""), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	a, tt, _ := preferenceApp(t, root, store)
	if a.prefs.loadErr[userScope] != nil {
		t.Fatalf("expected malformed entry to be ignored without loadErr, got %v", a.prefs.loadErr[userScope])
	}
	if got := a.pref(fontSize); got != "16" {
		t.Fatalf("valid sibling setting lost: fontSize = %q", got)
	}
	click(t, tt, "管理")
	click(t, tt, "设置")
	if tt.HasText("设置文件读取失败") {
		t.Fatalf("unexpected settings load error banner: %q", tt.Texts())
	}
	box, ok := tt.AccessByRole(ui.RoleCheckBox, "自动换行")
	if !ok {
		t.Fatalf("word wrap checkbox not found in settings UI: %q", tt.Texts())
	}
	tt.ClickAt(box.Bounds.Center())
	tt.Frame()
	a.prefs.wait()
	saved, err := os.ReadFile(store.Path(""))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), `"format"`) || !strings.Contains(string(saved), `"editor.wordWrap": "true"`) {
		t.Fatalf("expected save to overwrite invalid key and keep valid settings: %s", saved)
	}
}
