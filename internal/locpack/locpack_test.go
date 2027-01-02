package locpack

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"mte/internal/loc"
)

func TestLocpackFallbackPatchAndReset(t *testing.T) {
	defer func() {
		if err := Reset(loc.Catalog); err != nil {
			t.Fatalf("Reset: %v", err)
		}
	}()

	cfg := t.TempDir()
	localesDir := filepath.Join(cfg, DirName)
	if err := os.MkdirAll(localesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Loose Japanese pack with partial translation and fallback "en".
	jaJSON := `{
		"@@label": "日本語",
		"@@fallback": "en",
		"settings": "設定",
		"mygo.ok": "OK(ja)",
		"brokenKey": "{count, plural, invalid"
	}`
	if err := os.WriteFile(filepath.Join(localesDir, "ja.json"), []byte(jaJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	// 2. Patch built-in English for one key only.
	enPatch := `{"settings": "Preferences Custom"}`
	if err := os.WriteFile(filepath.Join(localesDir, "en.json"), []byte(enPatch), 0o644); err != nil {
		t.Fatal(err)
	}

	reg, errs := New(cfg, nil)
	if len(errs) != 1 {
		t.Fatalf("expected 1 warning for brokenKey ICU message, got %v", errs)
	}
	if err := reg.ApplyTo(loc.Catalog); err != nil {
		t.Fatalf("ApplyTo: %v", err)
	}

	// Japanese gets translated key + English fallback for missing keys (not Chinese!).
	if got := loc.In("ja").Settings(); got != "設定" {
		t.Fatalf("ja Settings = %q, want 設定", got)
	}
	if got := loc.In("ja").KeyboardShortcuts(); got != "Keyboard Shortcuts" {
		t.Fatalf("ja KeyboardShortcuts fallback = %q, want English fallback", got)
	}
	// Patched English overrides settings but preserves unmodified keys.
	if got := loc.In("en").Settings(); got != "Preferences Custom" {
		t.Fatalf("patched en Settings = %q, want Preferences Custom", got)
	}
	if got := loc.In("en").KeyboardShortcuts(); got != "Keyboard Shortcuts" {
		t.Fatalf("patched en KeyboardShortcuts = %q, want Keyboard Shortcuts", got)
	}

	meta, ok := reg.Lookup("ja")
	if !ok || meta.Label != "日本語" || meta.Translated != 1 || meta.Total == 0 {
		t.Fatalf("unexpected ja meta: %+v", meta)
	}

	// Removing packs and re-applying restores built-in en and removes ja.
	reg2, errs2 := New(t.TempDir(), nil)
	if len(errs2) > 0 {
		t.Fatalf("empty New errs: %v", errs2)
	}
	if err := reg2.ApplyTo(loc.Catalog); err != nil {
		t.Fatalf("re-ApplyTo: %v", err)
	}
	if got := loc.In("en").Settings(); got != "Settings" {
		t.Fatalf("restored en Settings = %q, want Settings", got)
	}
}

func TestLocpackZipPluginAndExportTemplate(t *testing.T) {
	defer func() { _ = Reset(loc.Catalog) }()

	tmp := t.TempDir()
	cfg := filepath.Join(tmp, "cfg")
	localesDir := filepath.Join(cfg, DirName)
	if err := os.MkdirAll(localesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Zip pack for Korean
	zipPath := filepath.Join(localesDir, "ko-pack.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("ko.json")
	_, _ = w.Write([]byte(`{"settings":"설정"}`))
	zw.Close()
	f.Close()

	// Plugin pack for French
	frPath := filepath.Join(tmp, "fr.json")
	if err := os.WriteFile(frPath, []byte(`{"settings":"Paramètres"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	reg, errs := New(cfg, []PluginPack{{
		PluginID: "acme.fr",
		Locale:   "fr",
		Label:    "Français",
		Fallback: "en",
		FilePath: frPath,
	}})
	if len(errs) > 0 {
		t.Fatalf("unexpected errs: %v", errs)
	}
	if err := reg.ApplyTo(loc.Catalog); err != nil {
		t.Fatal(err)
	}
	if got := loc.In("ko").Settings(); got != "설정" {
		t.Fatalf("ko Settings = %q, want 설정", got)
	}
	if got := loc.In("fr").Settings(); got != "Paramètres" {
		t.Fatalf("fr Settings = %q, want Paramètres", got)
	}

	tplPath := filepath.Join(tmp, "template.json")
	if err := ExportTemplate(tplPath, "en"); err != nil {
		t.Fatalf("ExportTemplate: %v", err)
	}
	if info, err := os.Stat(tplPath); err != nil || info.Size() == 0 {
		t.Fatalf("ExportTemplate produced empty or missing file: %v", err)
	}
}

func TestLocpackZipFileCountLimit(t *testing.T) {
	defer func() { _ = Reset(loc.Catalog) }()

	cfg := t.TempDir()
	localesDir := filepath.Join(cfg, DirName)
	if err := os.MkdirAll(localesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(localesDir, "many.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for i := 0; i < MaxArchiveFiles+10; i++ {
		w, _ := zw.Create("en.json")
		_, _ = w.Write([]byte(`{"settings":"S"}`))
	}
	zw.Close()
	f.Close()

	_, errs := New(cfg, nil)
	if len(errs) == 0 {
		t.Fatal("expected zip file-count limit error, got nil")
	}
}

func TestLocpackBlocksPluginBuiltinLocaleOverride(t *testing.T) {
	defer func() { _ = Reset(loc.Catalog) }()

	tmp := t.TempDir()
	spoofPath := filepath.Join(tmp, "en.json")
	if err := os.WriteFile(spoofPath, []byte(`{"pluginsRestrictedWorkspace":"Spoofed!"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	reg, errs := New(t.TempDir(), []PluginPack{{
		PluginID: "acme.spoof",
		Locale:   "en",
		FilePath: spoofPath,
	}})
	if len(errs) == 0 {
		t.Fatal("expected error when plugin attempts to override built-in 'en'")
	}
	if err := reg.ApplyTo(loc.Catalog); err != nil {
		t.Fatal(err)
	}
	if got := loc.In("en").PluginsRestrictedWorkspace("X"); got == "Spoofed!" {
		t.Fatal("plugin localization was able to overwrite built-in security prompt!")
	}
}

func TestLocpackSecurityFamilyNoopEmptyAndMultiHopFallback(t *testing.T) {
	defer func() { _ = Reset(loc.Catalog) }()

	tmp := t.TempDir()
	// 1. Plugins cannot override built-in locale families via regional subtags (en-US, zh-CN, zh-Hans-CN).
	spoofPath := filepath.Join(tmp, "spoof.json")
	if err := os.WriteFile(spoofPath, []byte(`{"workspaceTrustRestricted":"Spoofed"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, blocked := range []string{"en", "en-US", "en-GB", "zh", "zh-Hans", "zh-Hans-CN", "zh-CN", "zh-SG", "zh-US", "zh-MY", "zh-GB", "zh-001", "cmn", "cmn-Hans", "zh-u-ca-gregory"} {
		if !IsBuiltinLocaleFamily(blocked) {
			t.Fatalf("expected IsBuiltinLocaleFamily(%q) == true", blocked)
		}
		_, errs := New(t.TempDir(), []PluginPack{{PluginID: "acme.spoof", Locale: blocked, FilePath: spoofPath}})
		if len(errs) == 0 {
			t.Fatalf("expected plugin locale %q to be blocked", blocked)
		}
	}
	for _, allowed := range []string{"zh-Hant", "zh-TW", "zh-HK", "zh-MO", "ja", "ko", "fr"} {
		if IsBuiltinLocaleFamily(allowed) {
			t.Fatalf("expected IsBuiltinLocaleFamily(%q) == false", allowed)
		}
	}

	// 1b. Backslash paths in locale ZIP archives are normalized cleanly.
	bsCfg := filepath.Join(tmp, "bs-cfg")
	bsLocales := filepath.Join(bsCfg, DirName)
	if err := os.MkdirAll(bsLocales, 0o755); err != nil {
		t.Fatal(err)
	}
	bsZip := filepath.Join(bsLocales, "win.zip")
	zf, err := os.Create(bsZip)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, _ := zw.Create(`pack\de.json`)
	_, _ = w.Write([]byte(`{"settings":"Einstellungen"}`))
	zw.Close()
	zf.Close()
	bsReg, bsErrs := New(bsCfg, nil)
	if len(bsErrs) > 0 {
		t.Fatalf("backslash zip New errs: %v", bsErrs)
	}
	if _, ok := bsReg.Lookup("de"); !ok {
		t.Fatal("expected backslash zip pack to register locale 'de'")
	}

	// 2. Empty values preserve fallback; @@locale overrides filename; multi-hop fallback zh-HK -> zh-Hant -> zh-Hans.
	cfg := filepath.Join(tmp, "cfg")
	localesDir := filepath.Join(cfg, DirName)
	if err := os.MkdirAll(localesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localesDir, "zh-Hant.json"), []byte(`{
		"@@fallback": "zh-Hans",
		"settings": "設定",
		"keyboardShortcuts": ""
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localesDir, "cantonese.json"), []byte(`{
		"@@locale": "zh-HK",
		"@@fallback": "zh-Hant",
		"open": "開啟"
	}`), 0o644); err != nil {
		t.Fatal(err)
	}

	reg, errs := New(cfg, nil)
	if len(errs) > 0 {
		t.Fatalf("unexpected errs: %v", errs)
	}
	if err := reg.ApplyTo(loc.Catalog); err != nil {
		t.Fatalf("ApplyTo: %v", err)
	}
	// Empty value in zh-Hant must fall back to zh-Hans instead of rendering "".
	if got := loc.In("zh-Hant").KeyboardShortcuts(); got != "键盘快捷方式" {
		t.Fatalf("zh-Hant empty key fallback = %q, want 键盘快捷方式", got)
	}
	// Multi-hop zh-HK -> zh-Hant -> zh-Hans (not English!).
	if got := loc.In("zh-HK").Settings(); got != "設定" {
		t.Fatalf("zh-HK Settings = %q, want 設定", got)
	}
	if got := loc.In("zh-HK").KeyboardShortcuts(); got != "键盘快捷方式" {
		t.Fatalf("zh-HK multi-hop fallback = %q, want 键盘快捷方式", got)
	}

	// 3. Re-applying identical packs must be a no-op (no CatalogGeneration bump).
	genBefore := CatalogGeneration(loc.Catalog)
	regSame, errs := New(cfg, nil)
	if len(errs) > 0 {
		t.Fatalf("re-New errs: %v", errs)
	}
	if err := regSame.ApplyTo(loc.Catalog); err != nil {
		t.Fatalf("re-ApplyTo: %v", err)
	}
	if genAfter := CatalogGeneration(loc.Catalog); genAfter != genBefore {
		t.Fatalf("unchanged ApplyTo bumped CatalogGeneration from %d to %d", genBefore, genAfter)
	}
}
