package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
	"mte/internal/settings"
)

func TestProfileLifecycleLiveReloadAndManageBadge(t *testing.T) {
	store := settings.Store{Dir: t.TempDir()}
	if err := store.Save("", settings.Values{
		colorTheme: "dark",
		fontSize:   "14",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveKeybindings(settings.Keybindings{
		"workbench.save": {keyOf(ui.Cmd, ui.KeyF6).accelerator()},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveWorkbenchLayout(settings.WorkbenchLayout{
		Zones: map[string][]string{
			string(dockExplorer): {string(viewExplorer), string(viewOutline), string(viewFileTimeline)},
			string(dockSearch):   {string(viewSearch)},
			string(dockSource):   {string(viewGitRepos), string(viewGitChanges), string(viewGitTimeline)},
			string(dockBottom):   {string(viewProblems), string(viewOutput)},
			string(dockRight):    {string(viewTerminal)},
		},
		RightActive:  string(viewTerminal),
		RightVisible: true,
		RightWidth:   340,
	}); err != nil {
		t.Fatal(err)
	}

	a, tt, c := preferenceApp(t, "", store)

	// Default profile is active: no profile badge, Default settings/keys/layout loaded.
	if a.peekActiveProfileID() != settings.DefaultProfileID {
		t.Fatalf("expected Default profile initially, got %q", a.peekActiveProfileID())
	}
	if a.pref(colorTheme) != "dark" || a.pref(fontSize) != "14" {
		t.Fatalf("default prefs unexpected: theme=%q fontSize=%q", a.pref(colorTheme), a.pref(fontSize))
	}
	if !a.dock.rightVisible.Peek() {
		t.Fatal("expected right sidebar visible from Default layout")
	}
	if a.menuAccelerator("workbench.save", false) != "CmdOrCtrl+F6" {
		t.Fatalf("expected custom Default keybinding, got %q", a.menuAccelerator("workbench.save", false))
	}

	// Manage menu exposes Profiles submenu.
	click(t, tt, loc.Manage())
	if !tt.HasExactText(loc.Profiles()) {
		t.Fatalf("Manage menu missing %q: %v", loc.Profiles(), tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)

	// Open Create Profile dialog via Command Palette, uncheck Copy Current, create empty "Go" profile.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Type("profiles create")
	tt.Key(0, ui.KeyEnter)
	until(t, tt, func() bool { return tt.Focused(loc.ProfileCreateTitle()) })

	// Uncheck "Copy Current Profile" so Go starts empty.
	click(t, tt, loc.ProfileCreateCopy(loc.ProfileDefault()))
	tt.Type("Go")
	click(t, tt, loc.ProfileCreateButton())
	until(t, tt, func() bool { return a.peekActiveProfileID() != settings.DefaultProfileID && !a.profileDialogOpen() })

	goID := a.peekActiveProfileID()
	// Manage button shows "GO" badge and live hot-reload reset settings, keybindings, and layout!
	if !tt.HasExactText("GO") {
		t.Fatalf("expected GO profile badge on Manage icon, got texts=%v", tt.Texts())
	}
	if a.pref(colorTheme) != "system" {
		t.Fatalf("expected empty profile theme=system, got %q", a.pref(colorTheme))
	}
	if a.dock.rightVisible.Peek() {
		t.Fatal("expected empty profile layout rightVisible=false")
	}
	if a.menuAccelerator("workbench.save", false) == "CmdOrCtrl+F6" {
		t.Fatal("expected empty profile to reset custom Default keybinding")
	}

	// Customize Go profile settings and switch back to Default via Profile Picker.
	c.Post(func() {
		a.changePreference(userScope, fontSize, "18")
		a.changePreference(userScope, colorTheme, "light")
	})
	until(t, tt, func() bool { return a.pref(fontSize) == "18" && a.pref(colorTheme) == "light" })
	a.prefs.wait()

	// Switch back to Default.
	c.Post(a.openProfilePicker)
	until(t, tt, func() bool { return a.picker.Peek() != nil })
	click(t, tt, loc.ProfileDefault())
	until(t, tt, func() bool { return a.peekActiveProfileID() == settings.DefaultProfileID })

	if tt.HasExactText("GO") {
		t.Fatalf("expected GO badge gone on Default profile, texts=%v", tt.Texts())
	}
	if a.pref(colorTheme) != "dark" || a.pref(fontSize) != "14" || !a.dock.rightVisible.Peek() {
		t.Fatalf("switching back to Default did not restore state: theme=%q font=%q rightVisible=%v",
			a.pref(colorTheme), a.pref(fontSize), a.dock.rightVisible.Peek())
	}

	// Switch back to Go, verify Go's 18pt light theme restores live, then rename to "Backend".
	c.Post(func() { a.switchProfile(goID) })
	until(t, tt, func() bool { return a.peekActiveProfileID() == goID && a.pref(fontSize) == "18" })

	c.Post(a.openRenameProfileDialog)
	until(t, tt, func() bool { return tt.Focused(loc.ProfileRenameTitle()) })
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Backend")
	click(t, tt, loc.ProfileRenameButton())
	until(t, tt, func() bool { return a.peekActiveProfileName() == "Backend" && !a.profileDialogOpen() })
	if !tt.HasExactText("BA") {
		t.Fatalf("expected updated BA badge after rename, texts=%v", tt.Texts())
	}

	// Delete "Backend" via confirmation dialog -> reverts live to Default.
	c.Post(a.openDeleteProfileDialog)
	until(t, tt, func() bool { return a.profiles.delDialog.Peek() != nil })
	click(t, tt, loc.ProfileDeleteAction())
	until(t, tt, func() bool { return a.peekActiveProfileID() == settings.DefaultProfileID })
	if a.pref(colorTheme) != "dark" || a.pref(fontSize) != "14" {
		t.Fatalf("deleting active profile did not revert to Default settings: theme=%q font=%q",
			a.pref(colorTheme), a.pref(fontSize))
	}

	if issues := tt.Untracked(); len(issues) != 0 {
		t.Fatalf("untracked reactive reads: %v", issues)
	}
	if issues := tt.StaticEffects(); len(issues) != 0 {
		t.Fatalf("static effects: %v", issues)
	}
}

func TestProfilePerWorkspaceAssociationOnSwitch(t *testing.T) {
	store := settings.Store{Dir: t.TempDir()}
	wsA := t.TempDir()
	wsB := t.TempDir()

	if err := store.Save("", settings.Values{fontSize: "14"}); err != nil {
		t.Fatal(err)
	}
	goMeta, _, err := store.CreateProfile("Go", false, settings.DefaultProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ForProfile(goMeta.ID).Save("", settings.Values{fontSize: "20"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetActiveProfile(goMeta.ID, wsA); err != nil {
		t.Fatal(err)
	}

	// Opening wsA immediately starts with Go profile (fontSize=20).
	a, tt, c := preferenceApp(t, wsA, store)
	if a.peekActiveProfileID() != goMeta.ID || a.pref(fontSize) != "20" {
		t.Fatalf("wsA did not activate bound profile: id=%q fontSize=%q", a.peekActiveProfileID(), a.pref(fontSize))
	}

	// Switching workspace to unbound wsB activates Default profile (fontSize=14).
	c.Post(func() { a.switchWorkspace(wsB) })
	until(t, tt, func() bool { return a.peekActiveProfileID() == settings.DefaultProfileID && a.pref(fontSize) == "14" })

	// Switching back to wsA restores Go profile (fontSize=20).
	c.Post(func() { a.switchWorkspace(wsA) })
	until(t, tt, func() bool { return a.peekActiveProfileID() == goMeta.ID && a.pref(fontSize) == "20" })
}

func TestProfileExportAndImportFlows(t *testing.T) {
	store := settings.Store{Dir: t.TempDir()}
	exportDir := t.TempDir()
	exportPath := filepath.Join(exportDir, "exported.mte-profile.json")

	if err := store.Save("", settings.Values{
		colorTheme: "light",
		fontSize:   "18",
		wordWrap:   "true",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveKeybindings(settings.Keybindings{
		"workbench.save": {keyOf(ui.Cmd, ui.KeyF7).accelerator()},
	}); err != nil {
		t.Fatal(err)
	}
	// Trust policy must never leak into exported bundle.
	if err := store.SaveWorkspaceTrust(settings.WorkspaceTrustPolicy{
		Trusted: []string{"/sensitive/trusted/dir"},
	}); err != nil {
		t.Fatal(err)
	}

	a, tt, c := preferenceApp(t, "", store)
	var gotDefaultPath string
	a.pickProfileExportPath = func(def string) (string, error) {
		gotDefaultPath = def
		return exportPath, nil
	}

	// Export current Default profile.
	c.Post(a.exportProfileUI)
	until(t, tt, func() bool {
		_, err := os.Stat(exportPath)
		return err == nil
	})
	if want := defaultProfileExportPath(loc.ProfileDefault()); gotDefaultPath != want {
		t.Fatalf("export default path = %q, want %q", gotDefaultPath, want)
	}
	if home, err := os.UserHomeDir(); err == nil {
		if info, err := os.Stat(filepath.Join(home, "Desktop")); err == nil && info.IsDir() {
			if filepath.Dir(gotDefaultPath) != filepath.Join(home, "Desktop") {
				t.Fatalf("expected export default dir to be Desktop, got %q", gotDefaultPath)
			}
		}
	}
	rawExport, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawExport), "/sensitive/trusted/dir") {
		t.Fatal("exported profile leaked workspace trust data")
	}

	// Create a new profile "Target" with its own setting (lineNumbers=off) and keybinding.
	c.Post(func() {
		if err := a.createProfile("Target", false); err != nil {
			t.Errorf("createProfile: %v", err)
		}
	})
	until(t, tt, func() bool { return a.peekActiveProfileName() == "Target" })
	c.Post(func() { a.changePreference(userScope, lineNumbers, "off") })
	until(t, tt, func() bool { return a.pref(lineNumbers) == "off" })
	a.prefs.wait()

	// 1. Import with Merge mode -> keeps lineNumbers=off, adds fontSize=18, colorTheme=light, Cmd+F7.
	a.pickProfileImportPath = func() (string, error) { return exportPath, nil }
	c.Post(a.importProfileUI)
	until(t, tt, func() bool { return a.picker.Peek() != nil })
	click(t, tt, loc.ProfileImportMerge("Target"))
	until(t, tt, func() bool {
		return a.pref(fontSize) == "18" &&
			a.pref(colorTheme) == "light" &&
			a.pref(lineNumbers) == "off" &&
			a.menuAccelerator("workbench.save", false) == "CmdOrCtrl+F7"
	})

	// 2. Import with Overwrite mode -> drops lineNumbers=off (resets to default "on").
	c.Post(a.importProfileUI)
	until(t, tt, func() bool { return a.picker.Peek() != nil })
	click(t, tt, loc.ProfileImportOverwrite("Target"))
	until(t, tt, func() bool { return a.pref(lineNumbers) == "on" && a.pref(fontSize) == "18" })

	// 3. Import as New Profile -> creates "Cloned" and switches to it.
	c.Post(a.importProfileUI)
	until(t, tt, func() bool { return a.picker.Peek() != nil })
	click(t, tt, loc.ProfileImportAsNew())
	until(t, tt, func() bool { return tt.Focused(loc.ProfileCreateTitle()) })
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Cloned")
	click(t, tt, loc.ProfileCreateButton())
	until(t, tt, func() bool {
		return a.peekActiveProfileName() == "Cloned" &&
			a.pref(fontSize) == "18" &&
			a.pref(wordWrap) == "true"
	})

	if issues := tt.Untracked(); len(issues) != 0 {
		t.Fatalf("untracked reactive reads: %v", issues)
	}
	if issues := tt.StaticEffects(); len(issues) != 0 {
		t.Fatalf("static effects: %v", issues)
	}
}

func TestProfileMultiWindowIsolationAndSync(t *testing.T) {
	store := settings.Store{Dir: t.TempDir()}
	wsGo1 := t.TempDir()
	wsGo2 := t.TempDir()
	wsDef := t.TempDir()

	goMeta, _, err := store.CreateProfile("Go", false, settings.DefaultProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save("", settings.Values{fontSize: "14"}); err != nil {
		t.Fatal(err)
	}
	if err := store.ForProfile(goMeta.ID).Save("", settings.Values{fontSize: "16"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetActiveProfile(goMeta.ID, wsGo1); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetActiveProfile(goMeta.ID, wsGo2); err != nil {
		t.Fatal(err)
	}

	th := newTestWindowHarness(t, store, "darwin")
	wGo1 := th.mgr.open(wsGo1, nil, false)
	wGo2 := th.mgr.open(wsGo2, nil, false)
	wDef := th.mgr.open(wsDef, nil, false)

	if wGo1.pref(fontSize) != "16" || wGo2.pref(fontSize) != "16" || wDef.pref(fontSize) != "14" {
		t.Fatalf("initial multi-window profile fonts: go1=%q go2=%q def=%q",
			wGo1.pref(fontSize), wGo2.pref(fontSize), wDef.pref(fontSize))
	}

	// Changing user fontSize in wGo1 syncs to wGo2 (same profile) and NOT to wDef (Default profile)!
	th.mgr.runOnWindow(wGo1, func() {
		wGo1.changePreference(userScope, fontSize, "22")
	})
	until(t, th.testers[wGo2], func() bool { return wGo2.pref(fontSize) == "22" })
	if wDef.pref(fontSize) != "14" {
		t.Fatalf("Default window was polluted by Go profile edit: fontSize=%q", wDef.pref(fontSize))
	}

	// Deleting Go profile in wGo1 reverts BOTH wGo1 and wGo2 back to Default (fontSize=14).
	th.mgr.runOnWindow(wGo1, func() {
		wGo1.deleteProfile(goMeta.ID)
	})
	until(t, th.testers[wGo1], func() bool {
		return wGo1.peekActiveProfileID() == settings.DefaultProfileID && wGo1.pref(fontSize) == "14"
	})
	until(t, th.testers[wGo2], func() bool {
		return wGo2.peekActiveProfileID() == settings.DefaultProfileID && wGo2.pref(fontSize) == "14"
	})
}
