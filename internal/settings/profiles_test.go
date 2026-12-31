package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileStoreIsolationAndWorkspaceSettings(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	base := Store{Dir: dir}

	// Default profile writes directly into base dir.
	if err := base.Save("", Values{"workbench.colorTheme": "dark", "editor.fontSize": "14"}); err != nil {
		t.Fatal(err)
	}
	if err := base.SaveKeybindings(Keybindings{"workbench.save": {"Ctrl+Alt+S"}}); err != nil {
		t.Fatal(err)
	}
	if err := base.SaveWorkbenchLayout(WorkbenchLayout{RightVisible: true, RightWidth: 360}); err != nil {
		t.Fatal(err)
	}

	// Security policies & history live in base dir regardless of active profile.
	if err := base.SaveWorkspaceTrust(WorkspaceTrustPolicy{Trusted: []string{ws}}); err != nil {
		t.Fatal(err)
	}
	if err := base.SaveLSPPolicy(LSPPolicy{}); err != nil {
		t.Fatal(err)
	}
	if err := base.SaveFormatPolicy(FormatPolicy{}); err != nil {
		t.Fatal(err)
	}
	if err := base.Save(ws, Values{"editor.tabSize": "2"}); err != nil {
		t.Fatal(err)
	}

	// Create an empty profile "Go".
	goMeta, cfg, err := base.CreateProfile("Go", false, DefaultProfileID)
	if err != nil {
		t.Fatalf("CreateProfile empty: %v", err)
	}
	if !IsValidProfileID(goMeta.ID) {
		t.Fatalf("invalid generated profile id: %q", goMeta.ID)
	}
	if len(cfg.Profiles) != 1 || cfg.Profiles[0].Name != "Go" {
		t.Fatalf("unexpected profiles: %+v", cfg.Profiles)
	}

	goStore := base.ForProfile(goMeta.ID)
	if got := goStore.Path(""); got != filepath.Join(dir, "profiles", goMeta.ID, "settings.json") {
		t.Fatalf("profile settings path = %q", got)
	}
	// Workspace settings ALWAYS target <ws>/.mte/settings.json even under a named profile.
	if got := goStore.Path(ws); got != base.Path(ws) {
		t.Fatalf("workspace settings path mismatch: got %q, want %q", got, base.Path(ws))
	}

	// Empty profile starts isolated from Default.
	vals, err := goStore.Load("")
	if err != nil || len(vals) != 0 {
		t.Fatalf("expected empty profile settings, got %v, err=%v", vals, err)
	}
	keys, err := goStore.LoadKeybindings()
	if err != nil || len(keys) != 0 {
		t.Fatalf("expected empty profile keybindings, got %v, err=%v", keys, err)
	}
	layout, err := goStore.LoadWorkbenchLayout()
	if err != nil || layout != nil {
		t.Fatalf("expected nil profile layout, got %+v, err=%v", layout, err)
	}

	// Security policy is still shared from base dir!
	trust, err := goStore.LoadWorkspaceTrust()
	if err != nil || len(trust.Trusted) != 1 {
		t.Fatalf("expected shared workspace trust, got %+v, err=%v", trust, err)
	}

	// Write Go-specific settings and verify Default is untouched.
	if err := goStore.Save("", Values{"workbench.colorTheme": "light", "editor.fontSize": "16"}); err != nil {
		t.Fatal(err)
	}
	defVals, err := base.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if defVals["workbench.colorTheme"] != "dark" || defVals["editor.fontSize"] != "14" {
		t.Fatalf("default profile mutated: %+v", defVals)
	}

	// Create a copied profile from Default.
	copyMeta, _, err := base.CreateProfile("Writing", true, DefaultProfileID)
	if err != nil {
		t.Fatalf("CreateProfile copy: %v", err)
	}
	copyStore := base.ForProfile(copyMeta.ID)
	copyVals, err := copyStore.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if copyVals["workbench.colorTheme"] != "dark" || copyVals["editor.fontSize"] != "14" {
		t.Fatalf("copied settings mismatch: %+v", copyVals)
	}
	copyKeys, err := copyStore.LoadKeybindings()
	if err != nil || len(copyKeys["workbench.save"]) != 1 {
		t.Fatalf("copied keybindings mismatch: %+v, err=%v", copyKeys, err)
	}
	copyLayout, err := copyStore.LoadWorkbenchLayout()
	if err != nil || copyLayout == nil || !copyLayout.RightVisible {
		t.Fatalf("copied layout mismatch: %+v, err=%v", copyLayout, err)
	}
}

func TestProfileCRUDAndWorkspaceAssociation(t *testing.T) {
	dir := t.TempDir()
	wsA := t.TempDir()
	wsB := t.TempDir()
	base := Store{Dir: dir}

	// Validation: empty & reserved Default name rejected.
	if _, _, err := base.CreateProfile("   ", false, DefaultProfileID); err == nil {
		t.Fatal("expected error for blank profile name")
	}
	if _, _, err := base.CreateProfile("Default", false, DefaultProfileID); err == nil {
		t.Fatal("expected error for reserved Default name")
	}

	meta, _, err := base.CreateProfile("Frontend", false, DefaultProfileID)
	if err != nil {
		t.Fatal(err)
	}
	// Duplicate name (case-insensitive) rejected.
	if _, _, err := base.CreateProfile("frontend", false, DefaultProfileID); err == nil {
		t.Fatal("expected error for duplicate profile name")
	}

	// Rename profile.
	if _, _, err := base.RenameProfile(DefaultProfileID, "Custom"); err == nil {
		t.Fatal("expected error renaming Default profile")
	}
	renamed, cfg, err := base.RenameProfile(meta.ID, "Web Dev")
	if err != nil {
		t.Fatalf("RenameProfile: %v", err)
	}
	if renamed.Name != "Web Dev" || cfg.DisplayName(meta.ID) != "Web Dev" {
		t.Fatalf("unexpected renamed profile: %+v", renamed)
	}

	// Associate wsA with meta.ID; wsB remains unbound (inherits Default).
	if _, err := base.SetActiveProfile(meta.ID, wsA); err != nil {
		t.Fatal(err)
	}
	if resolved, _, err := base.ResolveProfile(wsA); err != nil || resolved != meta.ID {
		t.Fatalf("ResolveProfile(wsA) = %q, err=%v; want %q", resolved, err, meta.ID)
	}
	if resolved, _, err := base.ResolveProfile(wsB); err != nil || resolved != DefaultProfileID {
		t.Fatalf("ResolveProfile(wsB) = %q, err=%v; want Default", resolved, err)
	}

	// Set global active (empty window) to meta.ID, and bind wsB explicitly to Default.
	if _, err := base.SetActiveProfile(meta.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := base.SetActiveProfile(DefaultProfileID, wsB); err != nil {
		t.Fatal(err)
	}
	if resolved, _, err := base.ResolveProfile(""); err != nil || resolved != meta.ID {
		t.Fatalf("ResolveProfile(empty) = %q, want %q", resolved, meta.ID)
	}
	if resolved, _, err := base.ResolveProfile(wsB); err != nil || resolved != DefaultProfileID {
		t.Fatalf("ResolveProfile(wsB explicit default) = %q, err=%v; want Default", resolved, err)
	}

	// Delete profile: cannot delete Default; deleting named profile cleans dir & bindings.
	if _, err := base.DeleteProfile(DefaultProfileID); err == nil {
		t.Fatal("expected error deleting Default profile")
	}
	profileDir := base.ForProfile(meta.ID).ProfileDir()
	cfg, err = base.DeleteProfile(meta.ID)
	if err != nil {
		t.Fatalf("DeleteProfile: %v", err)
	}
	if len(cfg.Profiles) != 0 || cfg.Active != DefaultProfileID {
		t.Fatalf("expected empty profiles and Default active after delete: %+v", cfg)
	}
	if _, err := os.Stat(profileDir); !os.IsNotExist(err) {
		t.Fatalf("expected profile dir removed, stat err=%v", err)
	}
	if resolved, _, err := base.ResolveProfile(wsA); err != nil || resolved != DefaultProfileID {
		t.Fatalf("expected wsA to revert to Default after delete, got %q, err=%v", resolved, err)
	}
}

func TestProfileExportAndImportMergeVsOverwrite(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	src := Store{Dir: srcDir}
	dst := Store{Dir: dstDir}

	// Populate source profile with settings, exclusions, keybindings, layout, AND security policies.
	if err := src.Save("", Values{
		"workbench.colorTheme": "light",
		"editor.fontSize":      "18",
		FilesExclude:           `{"dist":true,"tmp":true}`,
		Snippets:               `{"go":[{"prefix":"err","body":["if err != nil {}"]}]}`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := src.SaveKeybindings(Keybindings{
		"workbench.save": {"Ctrl+Alt+S"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := src.SaveWorkbenchLayout(WorkbenchLayout{
		RightVisible: true,
		RightWidth:   400,
	}); err != nil {
		t.Fatal(err)
	}
	// Security trust MUST NEVER be exported.
	if err := src.SaveWorkspaceTrust(WorkspaceTrustPolicy{
		Trusted: []string{"/secret/trusted/repo"},
	}); err != nil {
		t.Fatal(err)
	}

	exported, err := src.ExportProfile(DefaultProfileID, "Frontend")
	if err != nil {
		t.Fatalf("ExportProfile: %v", err)
	}
	if strings.Contains(string(exported), "/secret/trusted/repo") {
		t.Fatal("exported profile leaked workspace trust policy")
	}

	// Verify destination starts with its own settings & keybindings.
	if err := dst.Save("", Values{
		"workbench.colorTheme": "dark",
		"editor.wordWrap":      "true",
		FilesExclude:           `{"node_modules":true,"dist":false}`,
	}); err != nil {
		t.Fatal(err)
	}
	if err := dst.SaveKeybindings(Keybindings{
		"workbench.close": {"Ctrl+Q"},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Merge import: keeps non-conflicting dst settings/keys and merges exclusion maps.
	res, err := dst.ImportProfile(DefaultProfileID, exported, ProfileImportMerge)
	if err != nil {
		t.Fatalf("ImportProfile merge: %v", err)
	}
	if res.BundleName != "Frontend" || res.SettingsCount != 4 || res.KeybindingsCount != 1 || !res.LayoutImported {
		t.Fatalf("unexpected import result: %+v", res)
	}
	mergedVals, err := dst.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if mergedVals["workbench.colorTheme"] != "light" || mergedVals["editor.fontSize"] != "18" || mergedVals["editor.wordWrap"] != "true" {
		t.Fatalf("merge settings unexpected: %+v", mergedVals)
	}
	excl, err := ParseExclusions(mergedVals[FilesExclude])
	if err != nil {
		t.Fatal(err)
	}
	if !excl["node_modules"] || !excl["dist"] || !excl["tmp"] {
		t.Fatalf("merged exclusions unexpected: %+v", excl)
	}
	mergedKeys, err := dst.LoadKeybindings()
	if err != nil {
		t.Fatal(err)
	}
	if len(mergedKeys["workbench.close"]) != 1 || len(mergedKeys["workbench.save"]) != 1 {
		t.Fatalf("merged keybindings unexpected: %+v", mergedKeys)
	}

	// 2. Overwrite import: drops dst-only settings & keybindings, resets layout if absent in bundle.
	minimalBundle, _ := json.Marshal(ProfileBundle{
		Version:  ProfileBundleVersion,
		Name:     "Minimal",
		Settings: map[string]any{"editor.fontSize": 15},
	})
	if _, err := dst.ImportProfile(DefaultProfileID, minimalBundle, ProfileImportOverwrite); err != nil {
		t.Fatalf("ImportProfile overwrite: %v", err)
	}
	overVals, err := dst.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if len(overVals) != 1 || overVals["editor.fontSize"] != "15" {
		t.Fatalf("overwrite settings unexpected: %+v", overVals)
	}
	overKeys, err := dst.LoadKeybindings()
	if err != nil || len(overKeys) != 0 {
		t.Fatalf("overwrite keybindings should be empty, got %+v, err=%v", overKeys, err)
	}
	overLayout, err := dst.LoadWorkbenchLayout()
	if err != nil || overLayout != nil {
		t.Fatalf("overwrite layout should be cleared, got %+v, err=%v", overLayout, err)
	}

	// 3. Import raw settings.json (without bundle wrapper) as a new profile.
	rawSettings := []byte(`{"editor.fontSize": 17, "editor.wordWrap": true}`)
	newMeta, _, newRes, err := dst.ImportProfileAsNew("Imported Raw", rawSettings)
	if err != nil {
		t.Fatalf("ImportProfileAsNew raw: %v", err)
	}
	if newRes.SettingsCount != 2 {
		t.Fatalf("expected 2 imported settings, got %+v", newRes)
	}
	newVals, err := dst.ForProfile(newMeta.ID).Load("")
	if err != nil {
		t.Fatal(err)
	}
	if newVals["editor.fontSize"] != "17" || newVals["editor.wordWrap"] != "true" {
		t.Fatalf("raw imported profile values unexpected: %+v", newVals)
	}
}

func TestParseProfileBundleValidation(t *testing.T) {
	cases := []struct {
		name string
		data string
	}{
		{"invalid json", "{bad"},
		{"array", "[1,2,3]"},
		{"future version", `{"version": 99, "settings": {}}`},
		{"bad version", `{"version": "1"}`},
		{"bad settings type", `{"version": 1, "settings": "nope"}`},
		{"bad keybindings type", `{"version": 1, "keybindings": ["a"]}`},
		{"nil keybinding entry", `{"version": 1, "keybindings": {"workbench.save": null}}`},
		{"oversized", `{"version":1,"name":"` + strings.Repeat("a", maxProfileBundleBytes+1) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := ParseProfileBundle([]byte(tc.data)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
