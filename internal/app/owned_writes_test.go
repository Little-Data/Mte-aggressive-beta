package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"mte/internal/settings"
)

func requireNoOwnedWrites(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("%s writes signals while rendering: %v", label, w)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("%s has untracked signal reads: %v", label, u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("%s has static effects: %v", label, se)
	}
}

func TestWorkbenchComponentsHaveNoOwnedWrites(t *testing.T) {
	root := t.TempDir()
	write(t, root, "main.go", "package main\n\nfunc main() {}\n")
	write(t, root, "README.md", "# Title\n\nBody\n")
	a, tt, c := preferenceApp(t, root, settings.Store{Dir: t.TempDir()})
	tt.Resize(1400, 900)
	openPreferenceFile(t, a, tt, "main.go")
	tt.Frame()

	// Find bar.
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("main")
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// Command palette and quick open.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// Sidebar panels.
	for _, p := range []panel{search, source, explorer} {
		c.Post(func() { a.showPanel(p) })
		tt.Frame()
		tt.Frame()
	}

	// Keybindings editor.
	c.Post(a.openKeybindings)
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// Profiles picker.
	c.Post(a.openProfilePicker)
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// Notifications toast and center.
	c.Post(func() { a.notifyInfo("Test", "Message") })
	tt.Frame()
	c.Post(func() { a.notifications.openCenter(nil) })
	tt.Frame()
	tt.Frame()
	c.Post(func() { a.notifications.closeCenter() })
	tt.Frame()

	requireNoOwnedWrites(t, tt, "workbench")
}

func TestGitDiffComponentsHaveNoOwnedWrites(t *testing.T) {
	_, tt, _, _ := changedLinesApp(t)
	tt.Frame()
	requireNoOwnedWrites(t, tt, "working diff")

	_, tt2, _, _ := stagedReview(t)
	tt2.Frame()
	requireNoOwnedWrites(t, tt2, "staged diff")
}
