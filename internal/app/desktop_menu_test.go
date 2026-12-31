package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
	"mte/internal/settings"
)

func TestDesktopMenus(t *testing.T) {
	a := newApp("")
	for _, tc := range []struct{ goos, reveal, trash string }{
		{"darwin", "在 Finder 中显示", "废纸篓"},
		{"windows", "在文件资源管理器中显示", "回收站"},
		{"linux", "在文件管理器中显示", "回收站"},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			if reveal, trash := fileManagerLabels(tc.goos); reveal != tc.reveal || trash != tc.trash {
				t.Fatalf("file manager labels: %q %q", reveal, trash)
			}
			menus := a.menu(tc.goos).Items()
			if tc.goos == "darwin" {
				if len(menus) != 7 || menus[0].Role != mygo.RoleAppMenu || menus[6].Role != mygo.RoleWindowMenu {
					t.Fatal("missing standard macOS menus")
				}
				menus = menus[1:6]
			}
			if len(menus) != 5 || menus[0].Label != "文件" || menus[1].Role != mygo.RoleEditMenu || menus[2].Label != "查看" || menus[3].Label != "转到" || menus[4].Label != "终端" {
				t.Fatal("expected File, Edit, View, Go and Terminal menus")
			}
			files := menus[0].Submenu
			if !slices.ContainsFunc(files, func(it *mygo.MenuItem) bool {
				return it.Label == "关闭标签页" && it.Accelerator == "CmdOrCtrl+W" && it.Click != nil
			}) {
				t.Fatal("missing tab close command")
			}
			quit := slices.ContainsFunc(files, func(it *mygo.MenuItem) bool { return it.Role == mygo.RoleQuit })
			if quit != (tc.goos != "darwin") {
				t.Fatal("Quit belongs in File only on Windows and Linux")
			}
			for _, action := range []struct {
				menu       *mygo.MenuItem
				label, acc string
			}{
				{menus[2], "终端", "Ctrl+`"},
				{menus[4], "新建终端", "Ctrl+Shift+`"},
			} {
				if !slices.ContainsFunc(action.menu.Submenu, func(it *mygo.MenuItem) bool {
					return it.Label == action.label && it.Accelerator == action.acc && it.Click != nil
				}) {
					t.Errorf("missing %s > %s (%s)", action.menu.Label, action.label, action.acc)
				}
			}
		})
	}
}

func TestQuickOpenShortcutHints(t *testing.T) {
	_, tt := testApp(t, t.TempDir())
	tt.Key(ui.Cmd, ui.KeyP)
	for _, hint := range []string{
		ui.ShortcutText(ui.Cmd, ui.KeyP),
		ui.ShortcutText(ui.Cmd|ui.Shift, ui.KeyP),
		ui.ShortcutText(ui.Ctrl, ui.KeyG),
	} {
		if !tt.HasExactText(hint) {
			t.Fatalf("missing %q in quick open: %q", hint, tt.Texts())
		}
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Type("reveal")
	if !tt.Focused("搜索命令") || !tt.HasExactText(revealLabel()) {
		t.Fatalf("missing file manager command in palette: %q", tt.Texts())
	}
}

func TestCloseFolderAndDisableStartupRestore(t *testing.T) {
	root := t.TempDir()
	write(t, root, "hello.txt", "hello")
	store := settings.Store{Dir: t.TempDir()}

	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("hello.txt") })
	click(t, tt, "hello.txt")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "hello.txt" })

	hasCloseFolder := func(menu *mygo.Menu) (found, disabled bool) {
		for _, top := range menu.Items() {
			if top.Label == loc.File() {
				for _, it := range top.Submenu {
					if it.Label == loc.CloseFolder() {
						return true, it.Disabled
					}
				}
			}
		}
		return false, false
	}

	if found, disabled := hasCloseFolder(a.menu("darwin")); !found || disabled {
		t.Fatalf("expected enabled Close Folder in File menu: found=%v disabled=%v", found, disabled)
	}

	a.runWorkbench("workbench.closeFolder")
	tt.Frame()
	if got := a.root.Peek(); got != "" {
		t.Fatalf("closeFolder left root = %q, want empty", got)
	}
	if len(a.tabs.Peek()) != 0 {
		t.Fatalf("closeFolder left %d open tabs", len(a.tabs.Peek()))
	}
	if found, disabled := hasCloseFolder(a.menu("darwin")); !found || !disabled {
		t.Fatalf("expected disabled Close Folder when no folder open: found=%v disabled=%v", found, disabled)
	}

	// Disabling restoreWindows starts an empty window when launched without args,
	// even if history recorded previous windows and lastDir.
	h := newHistory(store)
	h.remember(root, true)
	h.saveWindows([]string{root})
	h.wait()

	req, _ := parseCLIArgs(nil, "")
	restored := h.startWindowsFromRequestWithRestore(req, true)
	if len(restored) != 1 || restored[0].root == "" {
		t.Fatalf("expected restore=true to reopen last workspace, got %+v", restored)
	}
	empty := h.startWindowsFromRequestWithRestore(req, false)
	if len(empty) != 1 || empty[0].root != "" || empty[0].restoreSession {
		t.Fatalf("expected restore=false to open empty window, got %+v", empty)
	}

	// Explicit CLI arguments still open the requested folder even when restore=false.
	explicitReq, _ := parseCLIArgs([]string{root}, "")
	explicit := h.startWindowsFromRequestWithRestore(explicitReq, false)
	if len(explicit) != 1 || explicit[0].root == "" {
		t.Fatalf("expected explicit CLI folder to open with restore=false, got %+v", explicit)
	}
}
