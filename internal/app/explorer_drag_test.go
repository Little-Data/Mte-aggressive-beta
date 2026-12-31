package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
	"mte/internal/workspace"
)

func TestCanDropExplorerEntries(t *testing.T) {
	root := "/repo"
	fileA := workspace.Entry{Path: "a.txt"}
	fileSubB := workspace.Entry{Path: filepath.Join("sub", "b.txt")}
	dirSub := workspace.Entry{Path: "sub", Dir: true}

	if got := explorerDropTargetDir(fileSubB); got != "sub" {
		t.Fatalf("explorerDropTargetDir(sub/b.txt) = %q, want sub", got)
	}
	if got := explorerDropTargetDir(fileA); got != "" {
		t.Fatalf("explorerDropTargetDir(a.txt) = %q, want root", got)
	}
	if got := explorerDropTargetDir(dirSub); got != "sub" {
		t.Fatalf("explorerDropTargetDir(sub/) = %q, want sub", got)
	}

	// Moving a root file into a folder is allowed; moving to root is refused unless copying.
	if !canDropExplorerEntries(root, explorerFileDrag{root: root, entries: []workspace.Entry{fileA}}, "sub", false) {
		t.Fatal("expected moving root file to sub/ to be allowed")
	}
	if canDropExplorerEntries(root, explorerFileDrag{root: root, entries: []workspace.Entry{fileA}}, "", false) {
		t.Fatal("expected moving root file to root to be refused")
	}
	if !canDropExplorerEntries(root, explorerFileDrag{root: root, entries: []workspace.Entry{fileA}}, "", true) {
		t.Fatal("expected copying root file to root to be allowed")
	}

	// Moving or copying a folder into itself or a descendant must always be refused.
	for _, target := range []string{"sub", filepath.Join("sub", "nested")} {
		for _, copying := range []bool{false, true} {
			if canDropExplorerEntries(root, explorerFileDrag{root: root, entries: []workspace.Entry{dirSub}}, target, copying) {
				t.Fatalf("expected dropping sub/ into %q (copy=%v) to be refused", target, copying)
			}
		}
	}

	// Mixed selection with at least one item outside targetDir is allowed for move.
	if !canDropExplorerEntries(root, explorerFileDrag{root: root, entries: []workspace.Entry{fileA, fileSubB}}, "", false) {
		t.Fatal("expected mixed selection move to root to be allowed")
	}
}

func TestExplorerDragMoveAndCopyFilesAndFolders(t *testing.T) {
	root := t.TempDir()
	write(t, root, "note.txt", "original")
	write(t, root, "alpha.txt", "a")
	write(t, root, "beta.txt", "b")
	write(t, root, filepath.Join("docs", "keep.md"), "# Keep\n")
	write(t, root, filepath.Join("pkg", "lib.go"), "package pkg\n")

	a, tt := testApp(t, root)
	until(t, tt, func() bool {
		return tt.HasExactText("note.txt") && tt.HasExactText("docs") && tt.HasExactText("pkg")
	})

	rowCenter := func(name string) ui.Point {
		t.Helper()
		item, ok := tt.AccessByRole(ui.RoleTreeItem, name)
		if !ok {
			t.Fatalf("missing tree item %q", name)
		}
		return item.Bounds.Center()
	}

	// Open note.txt and make an unsaved edit so we verify drag-move relocates
	// the open document without losing unsaved changes.
	click(t, tt, "note.txt")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "note.txt" })
	d := a.current()
	d.preview.Set(false)
	d.edit.Insert("edited ")
	tt.Frame()

	// 1. Drag note.txt onto docs folder -> moves to docs/note.txt and relocates open tab.
	tt.Drag(rowCenter("note.txt"), rowCenter("docs"))
	until(t, tt, func() bool {
		_, errNew := os.Stat(filepath.Join(root, "docs", "note.txt"))
		_, errOld := os.Stat(filepath.Join(root, "note.txt"))
		return errNew == nil && os.IsNotExist(errOld) && !a.files.busy
	})
	if a.current() == nil || a.current().path != filepath.Join(root, "docs", "note.txt") {
		t.Fatalf("expected open tab relocated to docs/note.txt, got %+v", a.current())
	}
	if got := a.current().buffer.String(); got != "edited original" {
		t.Fatalf("unsaved edit lost after Explorer drag-move: %q", got)
	}

	// 2. Drag docs/note.txt onto the workspace root header -> moves back to root note.txt.
	until(t, tt, func() bool {
		item, ok := tt.AccessByRole(ui.RoleTreeItem, "note.txt")
		return ok && item.Level == 2
	})
	rootBtn, ok := tt.AccessByRole(ui.RoleButton, loc.FilesWorkspaceFolder())
	if !ok {
		t.Fatal("missing workspace root header button")
	}
	tt.Drag(rowCenter("note.txt"), rootBtn.Bounds.Center())
	until(t, tt, func() bool {
		_, errNew := os.Stat(filepath.Join(root, "note.txt"))
		_, errOld := os.Stat(filepath.Join(root, "docs", "note.txt"))
		return errNew == nil && os.IsNotExist(errOld) && !a.files.busy
	})
	if a.current() == nil || a.current().path != filepath.Join(root, "note.txt") {
		t.Fatalf("expected open tab relocated back to root note.txt, got %+v", a.current())
	}

	// Wait until the tree reflects note.txt back at root level before next drags.
	until(t, tt, func() bool {
		item, ok := tt.AccessByRole(ui.RoleTreeItem, "note.txt")
		return ok && item.Level == 1
	})

	// 3. Drag folder pkg onto folder docs -> moves pkg/ into docs/pkg/.
	tt.Drag(rowCenter("pkg"), rowCenter("docs"))
	until(t, tt, func() bool {
		_, errNew := os.Stat(filepath.Join(root, "docs", "pkg", "lib.go"))
		_, errOld := os.Stat(filepath.Join(root, "pkg"))
		return errNew == nil && os.IsNotExist(errOld) && !a.files.busy
	})

	// 4. Drag folder docs onto its own child docs/pkg -> refused, docs stays intact.
	until(t, tt, func() bool {
		item, ok := tt.AccessByRole(ui.RoleTreeItem, "pkg")
		return ok && item.Level == 2
	})
	tt.Drag(rowCenter("docs"), rowCenter("pkg"))
	tt.Frame()
	if _, err := os.Stat(filepath.Join(root, "docs", "pkg", "lib.go")); err != nil {
		t.Fatalf("dropping folder into its own child should be a no-op: %v", err)
	}

	// 5. Option (macOS) / Ctrl (other OS) + drag note.txt onto docs -> copies instead of moving.
	copyMod := ui.Ctrl
	if runtime.GOOS == "darwin" {
		copyMod = ui.Alt
	}
	from := rowCenter("note.txt")
	to := rowCenter("docs")
	tt.Press(from, 0)
	tt.MoveTo(ui.Point{X: from.X, Y: from.Y + 10})
	tt.HoldModifiers(copyMod)
	tt.MoveTo(to)
	tt.Release(to)
	tt.HoldModifiers(0)
	tt.Frame()
	until(t, tt, func() bool {
		_, errCopy := os.Stat(filepath.Join(root, "docs", "note.txt"))
		if errCopy != nil || a.files.busy {
			return false
		}
		item, ok := tt.AccessByRole(ui.RoleTreeItem, "note.txt")
		return ok && item.Level == 2
	})
	if _, err := os.Stat(filepath.Join(root, "note.txt")); err != nil {
		t.Fatalf("original note.txt should remain after copy-drag: %v", err)
	}

	// 6. Multi-select alpha.txt and beta.txt and drag onto docs/keep.md (file inside docs) ->
	// moves both into docs/.
	until(t, tt, func() bool {
		_, okA := tt.AccessByRole(ui.RoleTreeItem, "alpha.txt")
		_, okB := tt.AccessByRole(ui.RoleTreeItem, "beta.txt")
		_, okKeep := tt.AccessByRole(ui.RoleTreeItem, "keep.md")
		return okA && okB && okKeep
	})
	ptA := rowCenter("alpha.txt")
	tt.Press(ptA, 0)
	tt.Release(ptA)
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "alpha.txt" })
	tt.Frame()
	ptB := rowCenter("beta.txt")
	tt.HoldModifiers(ui.Cmd)
	tt.Press(ptB, ui.Cmd)
	tt.Release(ptB)
	tt.HoldModifiers(0)
	tt.Frame()

	tt.Drag(rowCenter("alpha.txt"), rowCenter("keep.md"))
	until(t, tt, func() bool {
		_, errA := os.Stat(filepath.Join(root, "docs", "alpha.txt"))
		_, errB := os.Stat(filepath.Join(root, "docs", "beta.txt"))
		_, oldA := os.Stat(filepath.Join(root, "alpha.txt"))
		_, oldB := os.Stat(filepath.Join(root, "beta.txt"))
		return errA == nil && errB == nil && os.IsNotExist(oldA) && os.IsNotExist(oldB) && !a.files.busy
	})
}
