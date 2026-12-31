package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
)

func TestExplorerEmptyFolderHeader(t *testing.T) {
	a, tt := testApp(t, "")
	tt.Frame()

	wantTitle := strings.ToUpper(loc.FilesNoFolderOpened())
	if !tt.HasExactText(wantTitle) {
		t.Fatalf("missing empty explorer section title %q: %q", wantTitle, tt.Texts())
	}
	header, ok := tt.AccessByRole(ui.RoleButton, loc.FilesNoFolderOpened())
	if !ok {
		t.Fatalf("missing collapsible button %q", loc.FilesNoFolderOpened())
	}
	if !tt.HasExactText(loc.FilesNoFolderOpen()) {
		t.Fatalf("missing empty explorer prompt %q", loc.FilesNoFolderOpen())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, loc.OpenFolder()); !ok {
		t.Fatalf("missing %q button", loc.OpenFolder())
	}
	outlineExpanded, ok := tt.AccessByRole(ui.RoleButton, loc.FileOutline())
	if !ok {
		t.Fatalf("missing outline section header")
	}

	// Collapsing the empty explorer section hides the prompt and lets Outline move up.
	click(t, tt, loc.FilesNoFolderOpened())
	if tt.HasExactText(loc.FilesNoFolderOpen()) {
		t.Fatal("empty explorer prompt should hide when collapsed")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, loc.OpenFolder()); ok {
		t.Fatal("open folder button should hide when collapsed")
	}
	outlineCollapsed, ok := tt.AccessByRole(ui.RoleButton, loc.FileOutline())
	if !ok {
		t.Fatal("missing outline section header after collapsing explorer")
	}
	if outlineCollapsed.Bounds.Y >= outlineExpanded.Bounds.Y || outlineCollapsed.Bounds.Y < header.Bounds.Y+header.Bounds.H-1 {
		t.Fatalf("outline should move directly below collapsed header: header=%+v expanded=%+v collapsed=%+v", header.Bounds, outlineExpanded.Bounds, outlineCollapsed.Bounds)
	}

	// Clicking the header again expands the empty explorer prompt.
	click(t, tt, loc.FilesNoFolderOpened())
	if !tt.HasExactText(loc.FilesNoFolderOpen()) {
		t.Fatal("empty explorer prompt should reappear when expanded")
	}

	// Even when Explorer is the only view left in the zone, it still shows its collapsible header.
	a.moveViewToDock(viewOutline, dockRight, -1)
	a.moveViewToDock(viewFileTimeline, dockRight, -1)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, loc.FilesNoFolderOpened()); !ok {
		t.Fatal("missing empty explorer header when explorer is the sole view in dock")
	}
	if untracked := tt.Untracked(); len(untracked) > 0 {
		t.Fatalf("untracked signal reads: %v", untracked)
	}
	if static := tt.StaticEffects(); len(static) > 0 {
		t.Fatalf("static effects: %v", static)
	}
}

func TestExplorerRootHover(t *testing.T) {
	root := filepath.Join(t.TempDir(), "long-workspace-name-that-needs-to-shrink")
	write(t, root, "existing.txt", "keep")
	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("existing.txt") })
	labels := []string{loc.FilesNewFileMenu(), loc.FilesNewFolderMenu(), loc.Refresh(), loc.SearchCollapse()}
	for _, width := range []float32{190, 252, 520} {
		a.width.Set(width)
		tt.Frame()
		if err := tt.Hover(loc.FilesWorkspaceFolder()); err != nil {
			t.Fatal(err)
		}
		title, _ := tt.Find(loc.FilesWorkspaceFolder())
		right := title.X + title.W
		for _, label := range labels {
			if err := tt.Hover(label); err != nil {
				t.Fatal(err)
			}
			button, ok := tt.Find(label)
			if !ok || button.Center().Y != title.Center().Y || button.X < right || button.X+button.W > title.X+width {
				t.Fatalf("width %v: %q at %v does not fit beside %v", width, label, button, title)
			}
			right = button.X + button.W
		}
		if err := tt.Hover("existing.txt"); err != nil {
			t.Fatal(err)
		}
		for _, label := range labels {
			if tt.HasExactText(label) {
				t.Fatalf("button %q visible outside root row", label)
			}
		}
	}
}

func TestExplorerRootActions(t *testing.T) {
	root := t.TempDir()
	write(t, root, "src/lib/file.go", "package lib")
	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("src") })
	press := func(label string) {
		t.Helper()
		if err := tt.Hover(loc.FilesWorkspaceFolder()); err != nil {
			t.Fatal(err)
		}
		click(t, tt, label)
	}
	click(t, tt, "src")
	until(t, tt, func() bool { return tt.HasExactText("lib") })
	click(t, tt, "lib")
	until(t, tt, func() bool { return tt.HasExactText("file.go") })
	write(t, root, "src/lib/new.go", "package lib")
	press(loc.Refresh())
	until(t, tt, func() bool { return tt.HasExactText("new.go") })
	press(loc.SearchCollapse())
	if a.expanded.PeekLen() != 0 || !tt.HasExactText("src") || tt.HasExactText("lib") {
		t.Fatalf("expected only top-level entries: %q", tt.Texts())
	}

	click(t, tt, loc.FilesWorkspaceFolder())
	press(loc.FilesNewFolderMenu())
	tt.Type("docs")
	tt.Key(0, ui.KeyEnter)
	until(t, tt, func() bool { return !a.files.busy && tt.HasExactText("docs") })
	press(loc.FilesNewFileMenu())
	tt.Type("note.md")
	tt.Key(0, ui.KeyEnter)
	until(t, tt, func() bool { return a.current() != nil })
	if a.current().path != filepath.Join(root, "note.md") {
		t.Fatalf("created in wrong directory: %s", a.current().path)
	}
}
