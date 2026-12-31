package app

import (
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
	"mte/internal/settings"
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

func TestMainWindowAlwaysOnTopInViewMenu(t *testing.T) {
	a := newApp(t.TempDir())
	a.goos = "windows"
	var recorded []bool
	a.manager = &windowManager{
		goos:              "windows",
		history:           a.history,
		updateTitle:       func(*app, string) {},
		setWinMenu:        func(*app, *mygo.Menu) {},
		setWinTheme:       func(*app, mygo.ThemeSource) {},
		setWinAlwaysOnTop: func(_ *app, on bool) { recorded = append(recorded, on) },
		runOnWindow:       func(_ *app, fn func()) { fn() },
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

	click(t, tt, loc.View()+"(V)")
	if !tt.HasExactText(loc.ToggleAlwaysOnTop()) {
		t.Fatalf("View menu missing %q: %q", loc.ToggleAlwaysOnTop(), tt.Texts())
	}
	click(t, tt, loc.ToggleAlwaysOnTop())
	if !a.alwaysOnTop.Peek() || len(recorded) != 1 || !recorded[0] {
		t.Fatalf("enabling always-on-top failed: state=%v recorded=%v", a.alwaysOnTop.Peek(), recorded)
	}

	// Desktop menu reflects checked state too.
	findAlwaysOnTop := func(goos string) (found, checked bool) {
		for _, top := range a.menu(goos).Items() {
			if top.Label == loc.View() {
				for _, it := range top.Submenu {
					if it.Label == loc.ToggleAlwaysOnTop() {
						return true, it.Checked
					}
				}
			}
		}
		return false, false
	}
	if found, checked := findAlwaysOnTop("darwin"); !found || !checked {
		t.Fatalf("desktop View menu always-on-top = (found=%v, checked=%v), want (true, true)", found, checked)
	}

	click(t, tt, loc.View()+"(V)")
	click(t, tt, loc.ToggleAlwaysOnTop())
	if a.alwaysOnTop.Peek() || len(recorded) != 2 || recorded[1] {
		t.Fatalf("disabling always-on-top failed: state=%v recorded=%v", a.alwaysOnTop.Peek(), recorded)
	}
	if found, checked := findAlwaysOnTop("darwin"); !found || checked {
		t.Fatalf("desktop View menu always-on-top after toggle = (found=%v, checked=%v), want (true, false)", found, checked)
	}
}

func menuItemLabelOffset(t *testing.T, tt *ui.Tester, itemLabel string) float32 {
	t.Helper()
	var item ui.AccessInfo
	foundItem := false
	for _, info := range tt.AccessAll() {
		if info.Name == itemLabel && (info.Role == ui.RoleMenuItem || info.Role == ui.RoleMenuItemCheckBox || info.Role == ui.RoleMenuItemRadio) {
			item = info
			foundItem = true
			break
		}
	}
	if !foundItem {
		t.Fatalf("menu item %q not found in accessibility tree", itemLabel)
	}
	img := tt.Image()
	b := item.Bounds
	x0 := int(math.Round(float64(b.X)))
	y0 := int(math.Round(float64(b.Y)))
	x1 := int(math.Round(float64(b.X + b.W)))
	y1 := int(math.Round(float64(b.Y + b.H)))
	bg := img.RGBAAt(x0+2, y0+2)
	diff := func(a, c uint8) int {
		if a > c {
			return int(a - c)
		}
		return int(c - a)
	}
	for x := x0 + 2; x < x1-2; x++ {
		for y := y0 + 3; y < y1-3; y++ {
			px := img.RGBAAt(x, y)
			if diff(px.R, bg.R)+diff(px.G, bg.G)+diff(px.B, bg.B) > 24 {
				return float32(x - x0)
			}
		}
	}
	t.Fatalf("no rendered label pixels found in menu item %q bounds %+v", itemLabel, b)
	return 0
}

func TestTitlebarMenusUniformLeftIndentation(t *testing.T) {
	_, tt := testAppOnPlatform(t, t.TempDir(), "windows", 1180, 760)
	tt.SetTitleBar(ui.TitleBar{Height: 38, Right: 138, Bottom: 38})

	cases := []struct {
		menu string
		item string
	}{
		{loc.File() + "(F)", loc.NewUntitled()},
		{loc.CmdEdit() + "(E)", loc.FindInFiles()},
		{loc.CmdSelection() + "(S)", loc.CmdSelectAll()},
		{loc.View() + "(V)", loc.ToggleSidebar()},
		{loc.CmdGo() + "(G)", loc.QuickFiles()},
		{loc.Terminal() + "(T)", loc.NewTerminal()},
	}

	var baseline float32
	for i, tc := range cases {
		click(t, tt, tc.menu)
		offset := menuItemLabelOffset(t, tt, tc.item)
		if math.Abs(float64(offset-popupMenuAlignedPadLeft)) > 2 {
			t.Fatalf("menu %q item %q rendered label offset = %.1f, want ~%.1f", tc.menu, tc.item, offset, float32(popupMenuAlignedPadLeft))
		}
		if i == 0 {
			baseline = offset
		} else if math.Abs(float64(offset-baseline)) > 2 {
			t.Fatalf("menu %q item %q rendered label offset = %.1f differs from %q baseline %.1f", tc.menu, tc.item, offset, cases[0].menu, baseline)
		}
		tt.Key(0, ui.KeyEscape)
	}
}

func TestTitlebarRecentSubmenuStaysWithinWindowBounds(t *testing.T) {
	root := t.TempDir()
	deepDir := filepath.Join(root, "workspace-project-alpha", "packages", "desktop-editor-shell", "src", "components", "navigation", "very-long-nested-folder-name")
	longFile := filepath.Join(deepDir, "extremely_long_recent_document_filename_for_submenu_clipping_regression_test.txt")
	write(t, root, strings.TrimPrefix(longFile, root+string(filepath.Separator)), "hello recent\n")

	for _, locale := range []string{"zh-Hans", "en"} {
		t.Run(locale, func(t *testing.T) {
			for _, tc := range []struct {
				name      string
				w, h      float32
				collapsed bool
			}{
				{name: "wide-1180", w: 1180, h: 760, collapsed: false},
				{name: "medium-960", w: 960, h: 500, collapsed: false},
				{name: "compact-800", w: 800, h: 500, collapsed: true},
				{name: "min-740", w: 740, h: 430, collapsed: true},
				{name: "narrow-600", w: 600, h: 430, collapsed: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					a, tt := testAppOnPlatform(t, root, "windows", tc.w, tc.h)
					tt.SetLocale(locale)
					tt.SetTitleBar(ui.TitleBar{Height: 38, Right: 138, Bottom: 38})
					a.history.recent.Set([]settings.RecentPath{
						{Path: longFile},
						{Path: filepath.Join(deepDir, "second_long_recent_workspace_directory"), Dir: true},
					})
					tt.Frame()

					fileMenuLabel := (titleMenuEntry{label: loc.File(), mnemonic: 'F'}).displayLabel()
					if tc.collapsed {
						click(t, tt, loc.MoreMenus())
						if err := tt.Hover(fileMenuLabel); err != nil {
							t.Fatalf("hover %q in collapsed menu: %v", fileMenuLabel, err)
						}
					} else {
						click(t, tt, fileMenuLabel)
					}
					if err := tt.Hover(loc.OpenRecent()); err != nil {
						t.Fatalf("hover %q: %v", loc.OpenRecent(), err)
					}

					menuInfo, ok := tt.AccessByRole(ui.RoleMenu, loc.OpenRecent())
					if !ok {
						t.Fatalf("Open Recent submenu did not open: %q", tt.Texts())
					}
					panel := menuInfo.UnclippedBounds
					if panel.X < submenuLayerMargin-0.5 || panel.X+panel.W > tc.w-submenuLayerMargin+0.5 {
						t.Fatalf("Open Recent submenu overflows window %.0f: panel=%+v", tc.w, panel)
					}

					clearItem, ok := tt.AccessByRole(ui.RoleMenuItem, loc.ClearHistory())
					if !ok {
						t.Fatalf("Clear History item missing in Open Recent submenu: %q", tt.Texts())
					}
					if clearItem.UnclippedBounds.X < 0 || clearItem.UnclippedBounds.X+clearItem.UnclippedBounds.W > tc.w {
						t.Fatalf("Clear History item clipped outside window %.0f: %+v", tc.w, clearItem.UnclippedBounds)
					}

					var recentItem ui.AccessInfo
					foundRecent := false
					for _, info := range tt.AccessAll() {
						if info.Role == ui.RoleMenuItem && info.ParentID == menuInfo.ID && strings.Contains(info.Name, filepath.Base(longFile)) {
							recentItem = info
							foundRecent = true
							break
						}
					}
					if !foundRecent {
						t.Fatalf("recent file item not found in Open Recent submenu")
					}
					if recentItem.UnclippedBounds.X < 0 || recentItem.UnclippedBounds.X+recentItem.UnclippedBounds.W > tc.w {
						t.Fatalf("recent item clipped outside window %.0f: %+v", tc.w, recentItem.UnclippedBounds)
					}
					if !strings.Contains(recentItem.Description, longFile) {
						t.Fatalf("recent item tooltip/description %q missing full path %q", recentItem.Description, longFile)
					}
					if tc.name == "min-740" && locale == "zh-Hans" {
						tt.ClickAt(ui.Point{
							X: recentItem.Bounds.X + min(recentItem.Bounds.W/2, 40),
							Y: recentItem.Bounds.Y + recentItem.Bounds.H/2,
						})
						until(t, tt, func() bool {
							return a.current() != nil && a.current().path == longFile
						})
					}
				})
			}
		})
	}
}

func TestSideAnchoredSubmenuClampedWithinWindow(t *testing.T) {
	longItem := "extremely_long_unbroken_submenu_entry_that_exceeds_both_left_and_right_available_window_space_for_clamping_test"
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.PaddingLeft(220)).Children(func() {
			ui.ButtonBase().Label("Trigger").PopoverMenuButton(func(m *ui.Menu) {
				m.Submenu("More", func(sub *ui.Menu) {
					sub.Item(longItem)
				})
			}).Children(func() {
				ui.Text("Trigger")
			})
		})
	}, 480, 320)
	t.Cleanup(tt.Close)

	click(t, tt, "Trigger")
	if err := tt.Hover("More"); err != nil {
		t.Fatalf("hover submenu trigger: %v", err)
	}
	sub, ok := tt.AccessByRole(ui.RoleMenu, "More")
	if !ok {
		t.Fatalf("submenu did not open: %q", tt.Texts())
	}
	b := sub.UnclippedBounds
	if b.X < submenuLayerMargin-0.5 || b.X+b.W > 480-submenuLayerMargin+0.5 {
		t.Fatalf("side-anchored submenu overflows 480px window: %+v", b)
	}
}
