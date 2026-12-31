package app

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
)

func TestTitlebarMenuVisibilityByPlatform(t *testing.T) {
	t.Run("darwin", func(t *testing.T) {
		_, tt := testAppOnPlatform(t, t.TempDir(), "darwin", 1180, 760)
		tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78, Bottom: 30})
		if _, ok := tt.AccessByRole(ui.RoleImage, "MTE(pre beta)"); ok {
			t.Fatal("macOS titlebar should not show the top-left app icon")
		}
		if _, ok := tt.AccessByRole(ui.RoleMenuBar, loc.MenuBar()); ok {
			t.Fatal("macOS titlebar should not show the in-window menu bar")
		}
	})

	for _, goos := range []string{"windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			_, tt := testAppOnPlatform(t, t.TempDir(), goos, 1180, 760)
			tt.SetTitleBar(ui.TitleBar{Height: 38, Right: 138, Bottom: 38})

			if _, ok := tt.AccessByRole(ui.RoleImage, "MTE(pre beta)"); !ok {
				t.Fatalf("%s titlebar missing top-left app icon", goos)
			}
			iconRect, ok := tt.Find("MTE(pre beta)")
			if !ok || iconRect.Y < 0 || iconRect.Y+iconRect.H > 38 || iconRect.X >= 40 {
				t.Fatalf("%s app icon not in top-left titlebar: %v", goos, iconRect)
			}
			if _, ok := tt.AccessByRole(ui.RoleMenuBar, loc.MenuBar()); !ok {
				t.Fatalf("%s titlebar missing menu bar", goos)
			}

			expected := []string{
				loc.File() + "(F)",
				loc.CmdEdit() + "(E)",
				loc.CmdSelection() + "(S)",
				loc.View() + "(V)",
				loc.CmdGo() + "(G)",
				loc.Terminal() + "(T)",
			}
			prevRight := iconRect.X + iconRect.W
			for _, label := range expected {
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("%s titlebar missing %q menu", goos, label)
				}
				if r.Y < 0 || r.Y+r.H > 38 {
					t.Fatalf("%s menu %q outside titlebar: %v", goos, label, r)
				}
				if r.X < prevRight-1 {
					t.Fatalf("%s menu %q (%v) overlaps previous item ending at %.1f", goos, label, r, prevRight)
				}
				prevRight = r.X + r.W
			}
			if _, ok := tt.Find(loc.MoreMenus()); ok {
				t.Fatalf("%s wide titlebar should not show overflow menu button", goos)
			}
		})
	}
}

func TestTitlebarMenuDisplayLabel(t *testing.T) {
	if got := (titleMenuEntry{label: "File", mnemonic: 'F'}).displayLabel(); got != "File" {
		t.Fatalf("English menu label should omit mnemonic suffix: got %q", got)
	}
	if got := (titleMenuEntry{label: "文件", mnemonic: 'F'}).displayLabel(); got != "文件(F)" {
		t.Fatalf("Chinese menu label should include mnemonic suffix: got %q", got)
	}
}

func TestTitlebarMenuActionsMnemonicsAndHoverSwitch(t *testing.T) {
	root := t.TempDir()
	write(t, root, "main.go", "package main\n")

	a := newApp(root)
	a.goos = "windows"
	quitCalled := false
	a.manager = &windowManager{
		goos:        "windows",
		history:     a.history,
		quitApp:     func() { quitCalled = true },
		updateTitle: func(*app, string) {},
		setWinMenu:  func(*app, *mygo.Menu) {},
		setWinTheme: func(*app, mygo.ThemeSource) {},
		runOnWindow: func(_ *app, fn func()) { fn() },
	}
	tt := ui.NewTester(a.view, 1180, 760)
	t.Cleanup(func() {
		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("untracked reads: %v", u)
		}
		if u := tt.StaticEffects(); len(u) > 0 {
			t.Errorf("static effects: %v", u)
		}
		tt.Close()
	})
	tt.SetTitleBar(ui.TitleBar{Height: 38, Right: 138, Bottom: 38})
	until(t, tt, func() bool { return tt.HasText("main.go") })

	// Alt+F opens File menu with Preferences submenu, Recent submenu, New, Save, Auto Save, Exit.
	tt.Key(ui.Alt, ui.KeyF)
	for _, want := range []string{loc.NewUntitled(), loc.OpenRecent(), loc.AutoSave(), loc.CmdPreferences(), loc.Exit()} {
		if !tt.HasExactText(want) {
			t.Fatalf("File menu missing %q: %q", want, tt.Texts())
		}
	}
	click(t, tt, loc.NewUntitled())
	if a.current() == nil || !a.current().isUntitled() {
		t.Fatal("File > New Text File did not open an untitled document")
	}

	// Type in editor, use Selection > Select All, then Edit > Undo.
	tt.Type("hello")
	if a.current().edit.Buffer.String() != "hello" {
		t.Fatalf("unexpected buffer content: %q", a.current().edit.Buffer.String())
	}
	click(t, tt, loc.CmdSelection()+"(S)")
	if !tt.HasExactText(loc.CmdSelectAll()) || !tt.HasExactText(loc.CmdExpandSelection()) {
		t.Fatalf("Selection menu missing expected items: %q", tt.Texts())
	}
	click(t, tt, loc.CmdSelectAll())
	sel := a.current().edit.Selection()
	if sel.Start() != 0 || sel.End() != len("hello") {
		t.Fatalf("Selection > Select All did not select full buffer: %+v", sel)
	}

	undoStep := a.current().edit.Buffer.UndoName()
	wantUndo := loc.CmdUndo()
	if undoStep != "" {
		wantUndo = loc.CmdUndoNamed(undoStep)
	}
	click(t, tt, loc.CmdEdit()+"(E)")
	if !tt.HasExactText(wantUndo) || !tt.HasExactText(loc.FindInFiles()) {
		t.Fatalf("Edit menu missing expected items (%q): %q", wantUndo, tt.Texts())
	}
	click(t, tt, wantUndo)
	if a.current().edit.Buffer.String() != "" {
		t.Fatalf("Edit > Undo did not undo edit, got %q", a.current().edit.Buffer.String())
	}

	// Open File menu, hover over View to switch menus, then toggle sidebar.
	click(t, tt, loc.File()+"(F)")
	if !tt.HasExactText(loc.NewUntitled()) {
		t.Fatal("File menu did not open")
	}
	if err := tt.Hover(loc.View() + "(V)"); err != nil {
		t.Fatalf("hover View menu: %v", err)
	}
	if !tt.HasExactText(loc.ToggleSidebar()) {
		t.Fatalf("hovering View while File was open did not switch menus: %q", tt.Texts())
	}
	if a.hidden.Peek() {
		t.Fatal("expected sidebar visible initially")
	}
	click(t, tt, loc.ToggleSidebar())
	if !a.hidden.Peek() {
		t.Fatal("View > Toggle Sidebar did not hide sidebar")
	}

	// File > Exit should invoke quitApp.
	click(t, tt, loc.File()+"(F)")
	click(t, tt, loc.Exit())
	if !quitCalled {
		t.Fatal("File > Exit did not call quit")
	}
}

func TestTitlebarMenuOverflowOnNarrowWindow(t *testing.T) {
	_, tt := testAppOnPlatform(t, t.TempDir(), "windows", 740, 430)
	tt.SetTitleBar(ui.TitleBar{Height: 38, Right: 138, Bottom: 38})

	moreRect, ok := tt.Find(loc.MoreMenus())
	if !ok {
		t.Fatal("expected overflow menu button on narrow 740px Windows window")
	}
	searchRect, ok := tt.Find(loc.QuickOpen())
	if !ok {
		t.Fatal("missing quick open button")
	}
	backRect, ok := tt.Find(loc.GoBack())
	if !ok {
		t.Fatal("missing back navigation button")
	}
	fwdRect, ok := tt.Find(loc.GoForward())
	if !ok {
		t.Fatal("missing forward navigation button")
	}
	if moreRect.X+moreRect.W > backRect.X {
		t.Fatalf("overflow menu (%v) overlaps back button (%v)", moreRect, backRect)
	}
	if fwdRect.X+fwdRect.W > searchRect.X {
		t.Fatalf("forward button (%v) overlaps search button (%v)", fwdRect, searchRect)
	}
	if searchRect.X+searchRect.W > 740-138 {
		t.Fatalf("search button (%v) overlaps right window controls", searchRect)
	}
	if _, ok := tt.Find(loc.Terminal() + "(T)"); ok {
		t.Fatal("Terminal menu should have overflowed on narrow window")
	}

	click(t, tt, loc.MoreMenus())
	if !tt.HasExactText(loc.CmdGo()+"(G)") || !tt.HasExactText(loc.Terminal()+"(T)") {
		t.Fatalf("overflow menu missing collapsed menus: %q", tt.Texts())
	}
}

func TestTitlebarSmallWindowCollapsesMenusAndLayoutControls(t *testing.T) {
	allMenus := []string{
		loc.File() + "(F)",
		loc.CmdEdit() + "(E)",
		loc.CmdSelection() + "(S)",
		loc.View() + "(V)",
		loc.CmdGo() + "(G)",
		loc.Terminal() + "(T)",
	}
	allLayout := []string{
		loc.ToggleSidebar(),
		loc.ToggleTerminal(),
		loc.ToggleSecondarySidebar(),
	}

	t.Run("windows staged collapse down to MinWidth 740", func(t *testing.T) {
		a, tt := testAppOnPlatform(t, t.TempDir(), "windows", 960, 500)
		tt.SetTitleBar(ui.TitleBar{Height: 38, Right: 138, Bottom: 38})

		// Medium width (960px): overflows trailing menu into "⋯", layout toggles stay expanded.
		if _, ok := tt.Find(loc.File() + "(F)"); !ok {
			t.Fatal("medium Windows titlebar should keep leading menus inline")
		}
		if _, ok := tt.Find(loc.MoreMenus()); !ok {
			t.Fatal("medium Windows titlebar should show overflow button")
		}
		if _, ok := tt.Find(loc.LayoutControls()); ok {
			t.Fatal("medium Windows titlebar should not collapse layout controls yet")
		}
		for _, label := range allLayout {
			if _, ok := tt.Find(label); !ok {
				t.Fatalf("medium Windows titlebar missing layout button %q", label)
			}
		}

		// Compact width (900px): VS Code mode collapses all menus into "≡", layout toggles stay expanded.
		tt.Resize(900, 500)
		tt.Frame()
		for _, label := range allMenus {
			if _, ok := tt.Find(label); ok {
				t.Fatalf("compact 900px Windows titlebar should collapse %q into hamburger menu", label)
			}
		}
		if _, ok := tt.Find(loc.MoreMenus()); !ok {
			t.Fatal("compact 900px Windows titlebar missing hamburger menu button")
		}
		if _, ok := tt.Find(loc.LayoutControls()); ok {
			t.Fatal("compact 900px Windows titlebar should keep layout toggles expanded")
		}

		// Small width (MinWidth 740px): both menus ("≡") and layout toggles collapse cleanly.
		tt.Resize(740, 430)
		tt.Frame()
		for _, label := range allMenus {
			if _, ok := tt.Find(label); ok {
				t.Fatalf("740px Windows titlebar should collapse %q into menu button", label)
			}
		}
		moreRect, ok := tt.Find(loc.MoreMenus())
		if !ok {
			t.Fatal("missing collapsed hamburger menu button at 740px")
		}
		for _, label := range allLayout {
			if _, ok := tt.Find(label); ok {
				t.Fatalf("740px Windows titlebar should collapse layout button %q", label)
			}
		}
		layoutRect, ok := tt.Find(loc.LayoutControls())
		if !ok {
			t.Fatal("missing collapsed layout controls button at 740px")
		}
		searchRect, ok := tt.Find(loc.QuickOpen())
		if !ok {
			t.Fatal("missing quick open button at 740px")
		}
		if moreRect.X+moreRect.W > searchRect.X {
			t.Fatalf("menu button (%v) overlaps search pill (%v)", moreRect, searchRect)
		}
		if searchRect.X+searchRect.W > layoutRect.X {
			t.Fatalf("search pill (%v) overlaps layout controls (%v)", searchRect, layoutRect)
		}
		if layoutRect.X+layoutRect.W > 740-138 {
			t.Fatalf("layout controls (%v) overlap window controls", layoutRect)
		}

		// Clicking the collapsed hamburger menu exposes all top-level menus.
		click(t, tt, loc.MoreMenus())
		for _, want := range allMenus {
			if !tt.HasExactText(want) {
				t.Fatalf("collapsed menu missing %q: %q", want, tt.Texts())
			}
		}
		tt.Key(0, ui.KeyEscape)

		// Clicking the collapsed layout controls button toggles panels from its menu.
		click(t, tt, loc.LayoutControls())
		for _, want := range append(append([]string(nil), allLayout...), loc.ResetViewLocations()) {
			if !tt.HasExactText(want) {
				t.Fatalf("layout controls popover missing %q: %q", want, tt.Texts())
			}
		}
		if a.hidden.Peek() {
			t.Fatal("expected sidebar initially visible")
		}
		click(t, tt, loc.ToggleSidebar())
		if !a.hidden.Peek() {
			t.Fatal("layout controls menu did not toggle sidebar")
		}

		// Resizing back to wide restores all inline menus and expanded layout toggles.
		tt.Resize(1180, 760)
		tt.Frame()
		for _, label := range allMenus {
			if _, ok := tt.Find(label); !ok {
				t.Fatalf("wide Windows titlebar did not restore %q", label)
			}
		}
		for _, label := range allLayout {
			if _, ok := tt.Find(label); !ok {
				t.Fatalf("wide Windows titlebar did not restore %q", label)
			}
		}
		if _, ok := tt.Find(loc.LayoutControls()); ok {
			t.Fatal("wide Windows titlebar should hide collapsed layout controls button")
		}
	})

	t.Run("darwin collapses layout controls at MinWidth 740", func(t *testing.T) {
		a, tt := testAppOnPlatform(t, t.TempDir(), "darwin", 1050, 680)
		tt.SetTitleBar(ui.TitleBar{Height: 38, Left: 78, Bottom: 30})

		for _, label := range allLayout {
			if _, ok := tt.Find(label); !ok {
				t.Fatalf("1050px macOS titlebar missing layout button %q", label)
			}
		}
		if _, ok := tt.Find(loc.LayoutControls()); ok {
			t.Fatal("1050px macOS titlebar should not collapse layout controls")
		}

		tt.Resize(740, 430)
		tt.Frame()
		for _, label := range allLayout {
			if _, ok := tt.Find(label); ok {
				t.Fatalf("740px macOS titlebar should collapse layout button %q", label)
			}
		}
		layoutRect, ok := tt.Find(loc.LayoutControls())
		if !ok {
			t.Fatal("missing collapsed layout controls button on 740px macOS window")
		}
		searchRect, ok := tt.Find(loc.QuickOpen())
		if !ok {
			t.Fatal("missing quick open button")
		}
		if searchRect.X+searchRect.W > layoutRect.X {
			t.Fatalf("search pill (%v) overlaps layout controls (%v)", searchRect, layoutRect)
		}
		if layoutRect.W <= 0 || layoutRect.H <= 0 || layoutRect.X+layoutRect.W > 740 {
			t.Fatalf("layout controls out of bounds at 740px: layout=%v search=%v", layoutRect, searchRect)
		}
		click(t, tt, loc.LayoutControls())
		click(t, tt, loc.ToggleSecondarySidebar())
		if !a.dock.rightVisible.Peek() {
			t.Fatal("layout controls menu did not toggle secondary sidebar")
		}

		// Resizing back restores the three direct layout toggles.
		tt.Resize(1050, 680)
		tt.Frame()
		for _, label := range allLayout {
			if _, ok := tt.Find(label); !ok {
				t.Fatalf("wide macOS titlebar did not restore %q", label)
			}
		}
		if _, ok := tt.Find(loc.LayoutControls()); ok {
			t.Fatal("wide macOS titlebar should hide collapsed layout controls button")
		}
	})
}
