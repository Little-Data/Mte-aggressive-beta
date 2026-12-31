package app

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/gitview"
	"mte/internal/settings"
)

func TestTimelineExpandAndCompare(t *testing.T) {
	root, git := gitWorkspace(t)
	const name = "src/ui/forms/view.ts"
	write(t, root, name, "before\n")
	git("add", ".")
	git("commit", "-m", "add view")
	write(t, root, name, "after\n")
	write(t, root, "src/server/run.go", "package main\n")
	git("add", ".")
	git("commit", "-m", "update view")
	hash := git("rev-parse", "HEAD")
	write(t, root, name, "index\n")
	git("add", ".")
	write(t, root, name, "working\n")
	a, tt := sourceApp(t, root)
	click(t, tt, "工作区更改")
	until(t, tt, func() bool { return tt.HasExactText("update view") })
	click(t, tt, "update view")
	until(t, tt, func() bool { return tt.HasExactText("ui / forms") })
	if !tt.HasExactText("view.ts") || !tt.HasExactText("run.go") {
		t.Fatalf("missing children %q", tt.Texts())
	}
	click(t, tt, "ui / forms")
	if tt.HasExactText("view.ts") || !tt.HasExactText("run.go") {
		t.Fatal("collapsing a folder hid unrelated files")
	}
	click(t, tt, "ui / forms")
	click(t, tt, "view.ts")
	gitIdle(t, a, tt)
	d := a.current()
	if d == nil || d.commit == nil || d.commit.Hash != hash || d.change.Path != name ||
		d.diff.Old.String() != "before\n" || d.diff.New.String() != "after\n" {
		t.Fatalf("wrong comparison: %q", tt.Texts())
	}
	click(t, tt, "时间线")
	if tt.HasExactText("提交历史和分支图") {
		t.Fatal("timeline did not collapse")
	}
	click(t, tt, "时间线")
	until(t, tt, func() bool { return tt.HasExactText("view.ts") })
	if err := tt.RightClick("add view"); err != nil {
		t.Fatal(err)
	}
	chooseMenuItem(t, tt, "复制提交 ID")
	if got := tt.Clipboard(); got != git("rev-parse", "HEAD^") {
		t.Fatalf("wrong commit ID %q", got)
	}
	click(t, tt, "更多时间线操作")
	chooseMenuItem(t, tt, "折叠所有提交")
	if tt.HasExactText("view.ts") || tt.HasExactText("run.go") {
		t.Fatal("commit trees did not collapse")
	}
	if git("show", ":"+name) != "index" || git("status", "--porcelain") != "MM "+name {
		t.Fatal("viewing history modified the working tree")
	}
}

func TestTimelineMergeParents(t *testing.T) {
	root, git := gitWorkspace(t)
	git("switch", "-c", "topic")
	write(t, root, "other.txt", "feature")
	git("add", ".")
	git("commit", "-m", "feature change")
	second := git("rev-parse", "HEAD")
	git("switch", "main")
	write(t, root, "main.txt", "primary")
	git("add", ".")
	git("commit", "-m", "primary change")
	git("merge", "--no-ff", "topic", "-m", "merge topic")
	a, tt := sourceApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("merge topic") })
	click(t, tt, "merge topic")
	until(t, tt, func() bool { return tt.HasExactText("other.txt") })
	if tt.HasExactText("main.txt") {
		t.Fatal("unexpected file compared to first parent")
	}
	click(t, tt, "选择父提交")
	chooseMenuItem(t, tt, "父提交 2 · "+shortCommitHash(second))
	until(t, tt, func() bool { return tt.HasExactText("main.txt") })
	if tt.HasExactText("other.txt") {
		t.Fatal("first parent's files still visible")
	}
	click(t, tt, "main.txt")
	gitIdle(t, a, tt)
	if d := a.current(); d == nil || d.parent != second || d.diff.Old.Len() != 0 || d.diff.New.String() != "primary" {
		t.Fatalf("wrong merge comparison: %q", tt.Texts())
	}
}

func TestTimelineScopeAndRefresh(t *testing.T) {
	root, git := gitWorkspace(t)
	git("switch", "-c", "side")
	git("commit", "--allow-empty", "-m", "only on side")
	git("switch", "main")
	a, tt := sourceApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("only on side") })
	click(t, tt, "筛选分支")
	chooseMenuItem(t, tt, "当前分支")
	until(t, tt, func() bool { return tt.HasExactText("base") && !tt.HasExactText("only on side") })
	click(t, tt, "定位当前提交")
	tt.Key(0, ui.KeyEnter)
	until(t, tt, func() bool { return tt.HasExactText("readme.md") })
	git("commit", "--allow-empty", "-m", "new empty commit")
	click(t, tt, "刷新提交历史")
	until(t, tt, func() bool { return tt.HasExactText("new empty commit") && tt.HasExactText("readme.md") })
	click(t, tt, "new empty commit")
	until(t, tt, func() bool { return tt.HasExactText("此提交在工作区内没有文件更改") })
	if a.git.Peek().Branch != "main" || git("branch", "--show-current") != "main" {
		t.Fatal("filter changed the checked out branch")
	}
}

func TestTimelineKeysAndFolderCompaction(t *testing.T) {
	rev := &timelineRevision{commit: &gitview.Commit{Hash: "abc"}}
	nodes, dirs := commitTree(rev, []gitview.Change{{Path: "test.ts"}, {Path: "a/b/c/test.ts"}, {Path: "x/test.ts"}, {Path: "x/z/new"}})
	if len(dirs) != 3 || len(nodes) != 3 || nodes[0].label != "a / b / c" || nodes[0].change.Path != "a/b/c" ||
		nodes[1].label != "x" || nodes[2].label != "test.ts" || nodes[0].folders[0].key == nodes[1].folders[1].key {
		t.Fatalf("unexpected hierarchy: %v %v", dirs, nodes)
	}
}

func TestTimelineLoadMore(t *testing.T) {
	root, git := gitWorkspace(t)
	const extra = 20
	for i := 1; i < extra; i++ {
		git("commit", "--allow-empty", "-m", fmt.Sprintf("commit %d", i))
	}
	write(t, root, "next.txt", "new")
	git("add", ".")
	git("commit", "-m", "latest commit")
	a := newApp(root)
	g, err := gitview.Read(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	a.git.Set(&g)
	history := a.newTimeline()
	history.limit.Set(18)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(defaultPaletteFor(mygo.ThemeSystem).panelBG)).Children(func() {
			history.header()
			history.list()
		})
	}, 300, 177)
	defer tt.Close()
	until(t, tt, func() bool { return tt.HasExactText("latest commit") && history.hasMore() })
	if tt.HasExactText("加载更多提交…") {
		t.Fatal("manual load-more row should not be shown")
	}
	click(t, tt, "更多时间线操作")
	labels := openMenuLabels(tt)
	for _, label := range labels {
		if label == "加载更多提交" {
			t.Fatalf("manual load-more menu item should not be shown: %q", labels)
		}
	}
	closeOpenMenu(tt)
	click(t, tt, "latest commit")
	until(t, tt, func() bool { return tt.HasExactText("next.txt") })
	if len(history.rows.Peek()) != 18 {
		t.Fatalf("first page was not limited: got %d rows", len(history.rows.Peek()))
	}
	list := history.tree.Bounds()
	tt.MoveTo(list.Center())
	tt.Scroll(list.Center(), 0, 26)
	tt.Frame()
	if history.limit.Peek() != 18 {
		t.Fatalf("small scroll loaded more too early: limit=%d", history.limit.Peek())
	}
	tt.Scroll(list.Center(), 0, 220)
	until(t, tt, func() bool { return !history.hasMore() && len(history.rows.Peek()) == extra+1 })
	tt.Scroll(list.Center(), 0, 500)
	until(t, tt, func() bool { return tt.HasExactText("base") })
	if tt.HasExactText("加载更多提交…") {
		t.Fatal("manual load-more row appeared after auto-load")
	}
	tt.Scroll(list.Center(), 0, -1000)
	until(t, tt, func() bool { return tt.HasExactText("next.txt") })
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestTimelineScrollClipsRowsBelowHeader(t *testing.T) {
	a := newApp(t.TempDir())
	history := a.newTimeline()
	var commits []gitview.Commit
	for i := range 24 {
		commits = append(commits, gitview.Commit{
			Hash: fmt.Sprint(i), Parents: []string{fmt.Sprint(i + 1)},
			Subject: fmt.Sprintf("commit %d: a long subject across the toolbar", i),
		})
	}
	history.update(commits, buildGitGraph(commits), false)
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(defaultPaletteFor(mygo.ThemeSystem).panelBG)).Children(func() {
			history.header()
			history.list()
		})
	}, 380, 230)
	defer tt.Close()
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		list := history.tree.Bounds()
		tt.MoveTo(list.Center())
		before := tt.Image()
		top, _ := history.tree.Visible()
		tt.Scroll(list.Center(), 0, 46)
		if next, _ := history.tree.Visible(); next <= top {
			t.Fatalf("history did not scroll: %d -> %d", top, next)
		}
		after := tt.Image()
		end := int(list.Y) * before.Stride
		if end == 0 || !bytes.Equal(before.Pix[:end], after.Pix[:end]) {
			t.Fatalf("scroll painted a commit over the timeline toolbar (dark=%v)", dark)
		}
		click(t, tt, "筛选分支")
		if len(openMenuLabels(tt)) == 0 {
			t.Fatal("timeline rows intercepted the filter button")
		}
		closeOpenMenu(tt)
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestTimelineCommitHoverCard(t *testing.T) {
	root, git := gitWorkspace(t)
	git("remote", "add", "origin", "https://github.com/Open-Mte/Mte.git")
	write(t, root, "readme.md", "line1\nline2\nline3\n")
	git("add", ".")
	git("commit", "-m", "fix(explorer): 修复 treeOnly 刷新取消进行中忽略状态检查的竞态", "-m", "detailed commit body")
	hash := git("rev-parse", "HEAD")
	short := shortCommitHash(hash)

	a := newApp(root)
	g, err := gitview.Read(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	a.git.Set(&g)
	history := a.newTimeline()
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(defaultPaletteFor(mygo.ThemeSystem).panelBG)).Children(func() {
			history.header()
			history.list()
		})
	}, 520, 320)
	defer tt.Close()

	const subject = "fix(explorer): 修复 treeOnly 刷新取消进行中忽略状态检查的竞态"
	until(t, tt, func() bool { return tt.HasExactText(subject) })
	rowEl, ok := tt.Find(subject)
	if !ok {
		t.Fatal("commit row not found")
	}
	rowPos := rowEl.Center()

	tt.MoveTo(rowPos)
	tt.Advance(timelineHoverDelay + 50*time.Millisecond)

	// Card should show short hash, stats (insertions & deletions), commit body, and GitHub link.
	until(t, tt, func() bool {
		return tt.HasExactText(short) && tt.HasExactText("在 GitHub 上打开") && tt.HasExactText("detailed commit body")
	})
	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "已更改 1 个文件") || !strings.Contains(joined, "行插入(+)") || !strings.Contains(joined, "行删除(-)") {
		t.Fatalf("missing diff stats in hover card: %q", joined)
	}

	// Clicking the short-hash copy action writes the full SHA to clipboard.
	click(t, tt, short)
	if got := tt.Clipboard(); got != hash {
		t.Fatalf("copied hash = %q, want %q", got, hash)
	}

	// Clicking the commit row dismisses the hover card and expands the commit.
	tt.ClickAt(rowPos)
	tt.Advance(50 * time.Millisecond)
	if tt.HasExactText("在 GitHub 上打开") {
		t.Fatalf("hover card stayed open after clicking row: %q", tt.Texts())
	}
	until(t, tt, func() bool { return tt.HasExactText("readme.md") })

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestTimelineCommitHoverCardLocalAndSwitch(t *testing.T) {
	root, git := gitWorkspace(t)
	git("commit", "--allow-empty", "-m", "empty local commit")
	emptyHash := git("rev-parse", "HEAD")
	baseHash := git("rev-parse", "HEAD^")

	a := newApp(root)
	g, err := gitview.Read(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	a.git.Set(&g)
	history := a.newTimeline()
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(defaultPaletteFor(mygo.ThemeSystem).panelBG)).Children(func() {
			// Reserve space above the timeline (matching the Changes section) so
			// SideTop places commit hover cards above the hovered row.
			ui.Box().Style(s.Width(s.Fill), s.Height(150))
			history.header()
			history.list()
		})
	}, 480, 320)
	defer tt.Close()

	until(t, tt, func() bool { return tt.HasExactText("empty local commit") && tt.HasExactText("base") })
	emptyRow, ok := tt.Find("empty local commit")
	if !ok {
		t.Fatal("empty commit row not found")
	}
	baseRow, ok := tt.Find("base")
	if !ok {
		t.Fatal("base commit row not found")
	}

	// Hover empty commit without remote: shows short hash, no remote link, no diff-stats section.
	tt.MoveTo(emptyRow.Center())
	tt.Advance(timelineHoverDelay + 50*time.Millisecond)
	emptyShort := shortCommitHash(emptyHash)
	until(t, tt, func() bool { return tt.HasExactText(emptyShort) })
	joined := strings.Join(tt.Texts(), "\n")
	if strings.Contains(joined, "在 GitHub 上打开") || strings.Contains(joined, "已更改") {
		t.Fatalf("unexpected remote or stats on empty local commit: %q", joined)
	}

	// Moving to another commit opens the second card and closes the first.
	tt.MoveTo(baseRow.Center())
	tt.Advance(timelineHoverDelay + 50*time.Millisecond)
	baseShort := shortCommitHash(baseHash)
	until(t, tt, func() bool { return tt.HasExactText(baseShort) })
	if tt.HasExactText(emptyShort) {
		t.Fatalf("previous hover card remained open alongside new card: %q", tt.Texts())
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestChooseTimelineHoverPlacement(t *testing.T) {
	// Left primary sidebar with room on right -> opens to the right.
	if got := chooseTimelineHoverPlacement(dockSource, 1200, ui.Rect{X: 48, Y: 200, W: 280, H: 400}, 280, 320); got.Side != ui.SideRight {
		t.Fatalf("left sidebar side = %v, want SideRight", got.Side)
	}
	// Right secondary sidebar with room on left -> opens to the left.
	if got := chooseTimelineHoverPlacement(dockRight, 1200, ui.Rect{X: 880, Y: 40, W: 320, H: 600}, 280, 320); got.Side != ui.SideLeft {
		t.Fatalf("right sidebar side = %v, want SideLeft", got.Side)
	}
	// Bottom panel -> opens above.
	if got := chooseTimelineHoverPlacement(dockBottom, 1200, ui.Rect{X: 328, Y: 520, W: 872, H: 240}, 280, 320); got.Side != ui.SideTop {
		t.Fatalf("bottom panel side = %v, want SideTop", got.Side)
	}
	// Narrow full-width timeline with no horizontal room -> falls back to above.
	if got := chooseTimelineHoverPlacement(dockSource, 480, ui.Rect{X: 0, Y: 26, W: 480, H: 300}, 280, 320); got.Side != ui.SideTop {
		t.Fatalf("narrow timeline side = %v, want SideTop", got.Side)
	}
	// Left split in editor area with room on right -> opens to the right.
	if got := chooseTimelineHoverPlacement(dockEditor, 1200, ui.Rect{X: 328, Y: 40, W: 420, H: 600}, 280, 320); got.Side != ui.SideRight {
		t.Fatalf("left editor split side = %v, want SideRight", got.Side)
	}
	// Full-width editor tab -> opens above.
	if got := chooseTimelineHoverPlacement(dockEditor, 1200, ui.Rect{X: 328, Y: 40, W: 872, H: 600}, 280, 320); got.Side != ui.SideTop {
		t.Fatalf("full editor side = %v, want SideTop", got.Side)
	}
}

func TestTimelineHoverCardOpensToSideInWorkbench(t *testing.T) {
	root, git := gitWorkspace(t)
	write(t, root, "file.txt", "hello\n")
	git("add", "file.txt")
	git("commit", "-m", "side-placed commit")
	hash := git("rev-parse", "HEAD")
	short := shortCommitHash(hash)

	a, tt := sourceApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("side-placed commit") })
	rowRect, ok := tt.Find("side-placed commit")
	if !ok {
		t.Fatal("commit row not found")
	}

	// Default left primary sidebar -> card should appear to the RIGHT of the commit row.
	tt.MoveTo(rowRect.Center())
	tt.Advance(timelineHoverDelay + 50*time.Millisecond)
	until(t, tt, func() bool { return tt.HasExactText(short) })
	cardRect, ok := tt.Find(short)
	if !ok {
		t.Fatal("short hash not found in hover card")
	}
	if cardRect.X <= rowRect.X+rowRect.W {
		t.Fatalf("expected left-sidebar hover card to open to the right of row: row=%v card=%v", rowRect, cardRect)
	}

	// Move timeline to right secondary sidebar -> card should appear to the LEFT of the commit row.
	tt.MoveTo(ui.Point{X: 1, Y: 1})
	tt.Advance(timelineHoverCloseDelay + 50*time.Millisecond)
	a.moveViewToDock(viewGitTimeline, dockRight, 0)
	tt.Frame()
	until(t, tt, func() bool { return tt.HasExactText("side-placed commit") })
	rightRow, ok := tt.Find("side-placed commit")
	if !ok {
		t.Fatal("commit row not found in right sidebar")
	}
	tt.MoveTo(rightRow.Center())
	tt.Advance(timelineHoverDelay + 50*time.Millisecond)
	until(t, tt, func() bool { return tt.HasExactText(short) })
	leftCard, ok := tt.Find(short)
	if !ok {
		t.Fatal("short hash not found in right-sidebar hover card")
	}
	if leftCard.X+leftCard.W >= rightRow.X {
		t.Fatalf("expected right-sidebar hover card to open to the left of row: row=%v card=%v", rightRow, leftCard)
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestTimelineHoverCardSeamlessSwitchAndPrefetch(t *testing.T) {
	root, git := gitWorkspace(t)
	git("remote", "add", "origin", "https://github.com/Open-Mte/Mte.git")
	write(t, root, "a.txt", "alpha\n")
	git("add", "a.txt")
	git("commit", "-m", "commit alpha")
	alphaHash := git("rev-parse", "HEAD")
	alphaShort := shortCommitHash(alphaHash)

	write(t, root, "b.txt", "beta1\nbeta2\n")
	git("add", "b.txt")
	git("commit", "-m", "commit beta")
	betaHash := git("rev-parse", "HEAD")
	betaShort := shortCommitHash(betaHash)

	_, tt := sourceApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("commit alpha") && tt.HasExactText("commit beta") })
	betaRow, ok := tt.Find("commit beta")
	if !ok {
		t.Fatal("commit beta not found")
	}
	alphaRow, ok := tt.Find("commit alpha")
	if !ok {
		t.Fatal("commit alpha not found")
	}

	// Hovering commit beta starts prefetch immediately; once opened, card should
	// have both diff stats and GitHub link ready without blank-gap flicker.
	tt.MoveTo(betaRow.Center())
	tt.Advance(timelineHoverDelay + 20*time.Millisecond)
	until(t, tt, func() bool {
		return tt.HasExactText(betaShort) && tt.HasExactText("在 GitHub 上打开") && strings.Contains(strings.Join(tt.Texts(), "\n"), "已更改 1 个文件")
	})

	// Moving to adjacent commit alpha must keep a card continuously visible at
	// every step (no blank close-then-reopen flicker) and switch smoothly to alpha.
	tt.MoveTo(alphaRow.Center())
	for _, step := range []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond, 40 * time.Millisecond} {
		tt.Advance(step)
		if !tt.HasExactText(betaShort) && !tt.HasExactText(alphaShort) {
			t.Fatalf("hover card blinked off between adjacent commit rows: %q", tt.Texts())
		}
	}
	until(t, tt, func() bool { return tt.HasExactText(alphaShort) && !tt.HasExactText(betaShort) })

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestTimelineBottomPanelFollowsPointerX(t *testing.T) {
	root, git := gitWorkspace(t)
	write(t, root, "a.txt", "alpha\n")
	git("add", "a.txt")
	git("commit", "-m", "bottom panel commit")
	hash := git("rev-parse", "HEAD")
	short := shortCommitHash(hash)

	a, tt := sourceApp(t, root)
	// Keep bottom panel below timelineSplitMinWidth (560 < 600) so it stays in
	// single-column mode where wide rows use pointer-following SideTop hover cards.
	tt.Resize(860, 680)
	a.moveViewToDock(viewGitTimeline, dockBottom, 0)
	tt.Frame()
	until(t, tt, func() bool { return tt.HasExactText("bottom panel commit") })
	rowRect, ok := tt.Find("bottom panel commit")
	if !ok {
		t.Fatal("commit row not found in bottom panel")
	}

	// Hover near the right half of the wide bottom-panel row.
	rightX := rowRect.X + 420
	tt.MoveTo(ui.Point{X: rightX, Y: rowRect.Y + rowRect.H/2})
	tt.Advance(timelineHoverDelay + 50*time.Millisecond)
	until(t, tt, func() bool { return tt.HasExactText(short) })
	cardRight, ok := tt.Find(short)
	if !ok {
		t.Fatal("card not found when hovering right half")
	}

	// Move pointer far to the left on the same row; card should re-anchor leftward.
	leftX := rowRect.X + 80
	tt.MoveTo(ui.Point{X: leftX, Y: rowRect.Y + rowRect.H/2})
	tt.Advance(timelineHoverFollowDelay + 50*time.Millisecond)
	tt.Frame()
	cardLeft, ok := tt.Find(short)
	if !ok {
		t.Fatal("card not found after moving pointer leftward")
	}
	if cardRight.X <= cardLeft.X+80 {
		t.Fatalf("expected bottom-panel card to follow pointer X: leftCard=%v rightCard=%v", cardLeft, cardRight)
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestTimelineEditorSplitLayout(t *testing.T) {
	root, git := gitWorkspace(t)
	git("remote", "add", "origin", "https://github.com/Open-Mte/Mte.git")
	write(t, root, "src/a.go", "package a\n")
	git("add", ".")
	git("commit", "-m", "commit alpha", "-m", "alpha detailed body")
	alphaHash := git("rev-parse", "HEAD")
	alphaShort := shortCommitHash(alphaHash)

	write(t, root, "src/ui/b.go", "package ui\n")
	write(t, root, "docs/c.md", "# docs\n")
	git("add", ".")
	git("commit", "-m", "commit beta", "-m", "beta detailed body")
	betaHash := git("rev-parse", "HEAD")
	betaShort := shortCommitHash(betaHash)

	a, tt := sourceApp(t, root)
	a.moveViewToEditor(viewGitTimeline, nil, dropCenter, -1)
	tt.Frame()

	// Left pane shows commits; right pane auto-displays the top commit's info (top) and files (bottom).
	until(t, tt, func() bool {
		return tt.HasExactText("commit beta") &&
			tt.HasExactText("beta detailed body") &&
			tt.HasExactText(betaShort) &&
			tt.HasExactText("在 GitHub 上打开") &&
			tt.HasExactText("b.go") &&
			tt.HasExactText("c.md")
	})

	graphBounds := a.dock.gitTimeline.tree.Bounds()
	betaBodyRect, ok := tt.Find("beta detailed body")
	if !ok {
		t.Fatal("missing commit body in right detail pane")
	}
	bFileRect, ok := tt.Find("b.go")
	if !ok {
		t.Fatal("missing changed file in right detail pane")
	}
	if betaBodyRect.X < graphBounds.X+graphBounds.W {
		t.Fatalf("expected commit info to the right of graph: graph=%v info=%v", graphBounds, betaBodyRect)
	}
	if bFileRect.X < graphBounds.X+graphBounds.W {
		t.Fatalf("expected changed files to the right of graph: graph=%v file=%v", graphBounds, bFileRect)
	}
	if bFileRect.Y <= betaBodyRect.Y+betaBodyRect.H {
		t.Fatalf("expected changed files below commit info: info=%v file=%v", betaBodyRect, bFileRect)
	}

	// Clicking short hash in detail pane copies the full commit SHA.
	click(t, tt, betaShort)
	if got := tt.Clipboard(); got != betaHash {
		t.Fatalf("copied hash = %q, want %q", got, betaHash)
	}

	// Selecting another commit on the left switches the right detail pane without inline expansion.
	click(t, tt, "commit alpha")
	until(t, tt, func() bool {
		return tt.HasExactText("alpha detailed body") &&
			tt.HasExactText(alphaShort) &&
			tt.HasExactText("a.go") &&
			!tt.HasExactText("b.go")
	})
	aFileRect, ok := tt.Find("a.go")
	if !ok || aFileRect.X < graphBounds.X+graphBounds.W {
		t.Fatalf("expected a.go in right detail pane, not inline in graph: graph=%v file=%v", graphBounds, aFileRect)
	}

	// Clicking a file in the bottom-right tree opens its commit diff in the editor.
	click(t, tt, "a.go")
	gitIdle(t, a, tt)
	d := a.current()
	if d == nil || d.commit == nil || d.commit.Hash != alphaHash || d.change.Path != "src/a.go" || d.diff.New.String() != "package a\n" {
		t.Fatalf("unexpected diff opened from detail file tree: %+v", d)
	}
}

func TestTimelineWideWidthSwitchesToSplitAndBack(t *testing.T) {
	root, git := gitWorkspace(t)
	write(t, root, "pkg/item.go", "package pkg\n")
	git("add", ".")
	git("commit", "-m", "wide toggle commit", "-m", "wide toggle body")

	a := newApp(root)
	g, err := gitview.Read(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	a.git.Set(&g)
	history := a.newTimeline()
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(defaultPaletteFor(mygo.ThemeSystem).panelBG)).Children(func() {
			history.header()
			history.list()
		})
	}, 460, 420)
	defer tt.Close()

	// Narrow width (< 600): single-column mode without detail pane.
	until(t, tt, func() bool { return tt.HasExactText("wide toggle commit") })
	if tt.HasExactText("wide toggle body") || tt.HasExactText("item.go") {
		t.Fatalf("detail pane should not show in narrow mode: %q", tt.Texts())
	}

	// Widening (>= 600) switches to left-right split layout automatically.
	tt.Resize(760, 420)
	tt.Frame()
	until(t, tt, func() bool { return tt.HasExactText("wide toggle body") && tt.HasExactText("item.go") })
	graphBounds := history.tree.Bounds()
	fileRect, ok := tt.Find("item.go")
	if !ok || fileRect.X < graphBounds.X+graphBounds.W {
		t.Fatalf("expected file tree on right when widened: graph=%v file=%v", graphBounds, fileRect)
	}

	// Narrowing back collapses the right detail pane cleanly.
	tt.Resize(460, 420)
	tt.Frame()
	if tt.HasExactText("wide toggle body") {
		t.Fatalf("detail pane should hide after narrowing: %q", tt.Texts())
	}
	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestTimelineSplitMergeParents(t *testing.T) {
	root, git := gitWorkspace(t)
	git("switch", "-c", "topic")
	write(t, root, "other.txt", "feature")
	git("add", ".")
	git("commit", "-m", "feature change")
	second := git("rev-parse", "HEAD")
	git("switch", "main")
	write(t, root, "main.txt", "primary")
	git("add", ".")
	git("commit", "-m", "primary change")
	git("merge", "--no-ff", "topic", "-m", "merge topic")

	a, tt := sourceApp(t, root)
	a.moveViewToEditor(viewGitTimeline, nil, dropCenter, -1)
	tt.Frame()

	until(t, tt, func() bool { return tt.HasExactText("merge topic") && tt.HasExactText("other.txt") })
	if tt.HasExactText("main.txt") {
		t.Fatal("unexpected file compared to first parent")
	}

	// Switch merge parent using the detail pane's parent switcher.
	click(t, tt, "对比父提交 "+shortCommitHash(git("rev-parse", "HEAD^1")))
	chooseMenuItem(t, tt, "父提交 2 · "+shortCommitHash(second))
	until(t, tt, func() bool { return tt.HasExactText("main.txt") && !tt.HasExactText("other.txt") })
}

func TestTimelineRefBadgeScalesWithListWidth(t *testing.T) {
	root, git := gitWorkspace(t)
	const branch = "perf-editor-pane-long-branch"
	git("switch", "-c", branch)
	write(t, root, "x.go", "package x\n")
	git("add", ".")
	git("commit", "-m", "branch badge width check")
	git("switch", "main")

	a, tt := sourceApp(t, root)
	tt.Resize(1400, 720)
	until(t, tt, func() bool { return tt.HasExactText(branch) })
	narrowRef, ok := tt.Find(branch)
	if !ok {
		t.Fatalf("branch %q not found in narrow sidebar", branch)
	}

	// Moving to the wide editor area widens the list pane so the branch badge
	// expands well beyond the narrow sidebar cap (and past the old 110px limit).
	a.moveViewToEditor(viewGitTimeline, nil, dropCenter, -1)
	tt.Frame()
	until(t, tt, func() bool { return tt.HasExactText("branch badge width check") })
	graphBounds := a.dock.gitTimeline.tree.Bounds()
	wideRef, ok := tt.Find(branch)
	if !ok {
		t.Fatalf("branch %q not found in editor timeline", branch)
	}
	if wideRef.X < graphBounds.X || wideRef.X >= graphBounds.X+graphBounds.W {
		t.Fatalf("expected ref badge inside left graph pane: graph=%v ref=%v", graphBounds, wideRef)
	}
	if wideRef.W <= narrowRef.W+40 || wideRef.W <= 120 {
		t.Fatalf("expected ref badge to expand with timeline list width: narrow=%v wide=%v", narrowRef, wideRef)
	}
}

func TestGitTimelineHeightDefaultAndPersistence(t *testing.T) {
	root, _ := gitWorkspace(t)
	store := settings.Store{Dir: t.TempDir()}

	a := newConfiguredApp(root, store)
	a.panel.Set(source)
	tt := ui.NewTester(a.view, 1050, 1200)
	t.Cleanup(func() {
		tt.Close()
		if done := a.dock.savePending; done != nil {
			<-done
		}
		a.prefs.wait()
	})
	until(t, tt, func() bool { return a.git.Peek() != nil && tt.HasExactText("时间线") })

	// On a tall window, timeline defaults to a bounded height instead of consuming
	// almost the entire sidebar height.
	hdr, ok := tt.Find("时间线")
	if !ok {
		t.Fatal("timeline header not found")
	}
	if timelineH := 1200 - hdr.Y; timelineH > 400 {
		t.Fatalf("default timeline height too tall on 1200px window: got %.1f (header Y=%.1f)", timelineH, hdr.Y)
	}

	// Dragging the changes/timeline divider updates height, survives switching
	// sidebar views, and persists across restart.
	divider, ok := tt.Find("分隔条")
	if !ok {
		t.Fatal("changes/timeline divider not found")
	}
	before := a.dock.gitTimelineHeight.Peek()
	tt.Drag(divider.Center(), ui.Point{X: divider.Center().X, Y: divider.Center().Y - 80})
	after := a.dock.gitTimelineHeight.Peek()
	if after <= before+40 {
		t.Fatalf("dragging divider up did not increase timeline height: before=%.1f after=%.1f", before, after)
	}

	// Switch away to Explorer and back: height must be preserved.
	a.panel.Set(explorer)
	tt.Frame()
	a.panel.Set(source)
	tt.Frame()
	if got := a.dock.gitTimelineHeight.Peek(); got != after {
		t.Fatalf("timeline height reset after panel switch: got %.1f want %.1f", got, after)
	}

	// Debounced persistence writes the resized height to workbench_layout.json.
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if done := a.dock.savePending; done != nil {
		<-done
	}
	restarted := newConfiguredApp(root, store)
	if got := restarted.dock.gitTimelineHeight.Peek(); got != after {
		t.Fatalf("timeline height did not persist across restart: got %.1f want %.1f", got, after)
	}
}
