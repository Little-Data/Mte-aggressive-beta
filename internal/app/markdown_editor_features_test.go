package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestMarkdownLinkAtParsing(t *testing.T) {
	src := strings.Join([]string{
		`普通文本与 English words 都不应触发链接`,
		`![alt text](925370-20250113105240994-1526114762.png)`,
		`查看 [指南](docs/guide.md#L12) 和 [![logo](img/logo.png)](https://example.com/home)`,
		`![pic](<assets/my photo (1).png> "title")`,
		`[ref]: ./notes.md`,
		`自动链接 <https://example.com/a> 与裸链接 https://en.wikipedia.org/wiki/Foo_(bar).`,
		"行内代码 `![alt](fake.png)` 与 `https://ignored.example.com` 不应触发",
	}, "\n")
	buf := editor.NewBuffer(src)
	snap := buf.Snapshot()

	mustMatch := func(needle, wantDest string) {
		t.Helper()
		idx := strings.Index(src, needle)
		if idx < 0 {
			t.Fatalf("missing test substring %q", needle)
		}
		for _, off := range []int{idx, idx + len(needle)/2, idx + len(needle) - 1} {
			s, e, dest, ok := markdownLinkAt(snap, off)
			if !ok || dest != wantDest || src[s:e] != wantDest {
				t.Fatalf("markdownLinkAt(%q @ %d) = (%d,%d,%q,%v), want dest %q", needle, off, s, e, dest, ok, wantDest)
			}
		}
	}
	mustNotMatch := func(needle string) {
		t.Helper()
		idx := strings.Index(src, needle)
		if idx < 0 {
			t.Fatalf("missing test substring %q", needle)
		}
		if s, e, dest, ok := markdownLinkAt(snap, idx+len(needle)/2); ok {
			t.Fatalf("expected no link at %q, got (%d,%d,%q)", needle, s, e, dest)
		}
	}

	mustMatch("925370-20250113105240994-1526114762.png", "925370-20250113105240994-1526114762.png")
	mustMatch("docs/guide.md#L12", "docs/guide.md#L12")
	mustMatch("img/logo.png", "img/logo.png")
	mustMatch("https://example.com/home", "https://example.com/home")
	mustMatch("assets/my photo (1).png", "assets/my photo (1).png")
	mustMatch("./notes.md", "./notes.md")
	mustMatch("https://example.com/a", "https://example.com/a")
	mustMatch("https://en.wikipedia.org/wiki/Foo_(bar)", "https://en.wikipedia.org/wiki/Foo_(bar)")

	mustNotMatch("普通文本")
	mustNotMatch("English")
	mustNotMatch("alt text")
	mustNotMatch("fake.png")
	mustNotMatch("ignored.example.com")
}

func writeTestPNG(t *testing.T, path string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 20, G: 180, B: 90, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMarkdownEditorLinkClickOnlyOnRealLinks(t *testing.T) {
	root := t.TempDir()
	writeTestPNG(t, filepath.Join(root, "pic.png"))
	write(t, root, "other.md", "# Other\n")
	mdText := strings.Join([]string{
		"Plain word here",
		"![alt text](pic.png)",
		"[Go to other](other.md)",
		"[Jump](#target-heading)",
		"",
		"## Target Heading",
		"done",
	}, "\n")
	write(t, root, "index.md", mdText)

	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("index.md") })
	click(t, tt, "index.md")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "index.md" })
	d := a.current()
	d.preview.Set(false)
	tt.Frame()

	pointFor := func(needle string) ui.Point {
		t.Helper()
		off := strings.Index(d.buffer.String(), needle)
		if off < 0 {
			t.Fatalf("missing %q in buffer", needle)
		}
		r, ok := d.edit.Rect(off + len(needle)/2)
		if !ok {
			t.Fatalf("missing rect for %q", needle)
		}
		box := a.activeEditor().Bounds()
		return ui.Point{X: box.X + r.X + 2, Y: box.Y + r.Y + r.H/2}
	}
	clickOffsetWithMod := func(needle string) {
		t.Helper()
		pt := pointFor(needle)
		tt.HoldModifiers(ui.Cmd)
		tt.MoveTo(pt)
		tt.Press(pt, ui.Cmd)
		tt.Release(pt)
		tt.HoldModifiers(0)
		tt.Frame()
	}

	// Holding Cmd/Ctrl over plain prose must NOT show a pointer link cursor,
	// while holding Cmd/Ctrl over pic.png MUST show CursorPointer.
	tt.HoldModifiers(ui.Cmd)
	tt.MoveTo(pointFor("Plain"))
	if got := tt.Cursor(); got == s.CursorPointer {
		t.Fatalf("expected non-link cursor on plain Markdown word, got %v", got)
	}
	tt.MoveTo(pointFor("pic.png"))
	if got := tt.Cursor(); got != s.CursorPointer {
		t.Fatalf("expected pointer link cursor on pic.png link, got %v", got)
	}
	tt.HoldModifiers(0)

	// Cmd/Ctrl+click on plain prose must NOT trigger Go To Definition or quick open.
	clickOffsetWithMod("Plain")
	if a.quick.open.Peek() {
		t.Fatal("Cmd/Ctrl+click on plain Markdown word should not open symbol picker")
	}
	if a.current().title() != "index.md" {
		t.Fatalf("unexpected active tab after clicking plain text: %q", a.current().title())
	}

	// Cmd/Ctrl+click on #target-heading jumps to the matching heading line.
	clickOffsetWithMod("#target-heading")
	if got := d.edit.CursorPos().Line; got != 5 {
		t.Fatalf("anchor jump moved cursor to line %d, want 5", got)
	}

	// Cmd/Ctrl+click on pic.png opens the image preview tab.
	clickOffsetWithMod("pic.png")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "pic.png" })

	// Switch back to index.md and Cmd/Ctrl+click on other.md.
	click(t, tt, "index.md")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "index.md" })
	clickOffsetWithMod("other.md")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "other.md" })
}

func TestPrepareDroppedMarkdownFiles(t *testing.T) {
	root := t.TempDir()
	docDir := filepath.Join(root, "docs")
	if err := os.MkdirAll(docDir, 0o755); err != nil {
		t.Fatal(err)
	}
	extDir := t.TempDir()

	extImg := filepath.Join(extDir, "demo.gif")
	if err := os.WriteFile(extImg, []byte("GIF89a"), 0o644); err != nil {
		t.Fatal(err)
	}
	extDoc := filepath.Join(extDir, "spec.pdf")
	if err := os.WriteFile(extDoc, []byte("%PDF"), 0o644); err != nil {
		t.Fatal(err)
	}
	localImg := filepath.Join(docDir, "assets", "my photo (1).png")
	writeTestPNG(t, localImg)
	workspaceImg := filepath.Join(root, "website", "assets", "screenshots", "mte-en.png")
	writeTestPNG(t, workspaceImg)
	workspaceJSON := filepath.Join(root, "website", "assets", "benchmarks.json")
	if err := os.WriteFile(workspaceJSON, []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Workspace files in sibling folders use relative ../ paths without copying.
	wsSnippets, wsCopied, err := prepareDroppedMarkdownFiles(root, docDir, []string{workspaceImg, workspaceJSON})
	if err != nil {
		t.Fatal(err)
	}
	if wsCopied {
		t.Fatal("expected workspace files not to be copied")
	}
	wantWS := []string{
		"![alt text](../website/assets/screenshots/mte-en.png)",
		"[benchmarks.json](../website/assets/benchmarks.json)",
	}
	if strings.Join(wsSnippets, "\n") != strings.Join(wantWS, "\n") {
		t.Fatalf("workspace snippets = %v, want %v", wsSnippets, wantWS)
	}
	if _, err := os.Stat(filepath.Join(docDir, "mte-en.png")); !os.IsNotExist(err) {
		t.Fatalf("expected no copy in docDir for workspace image, stat err = %v", err)
	}

	// Untitled Markdown uses workspace-relative path for workspace files without copying.
	untitledSnippets, untitledCopied, err := prepareDroppedMarkdownFiles(root, "", []string{workspaceImg})
	if err != nil || untitledCopied {
		t.Fatalf("untitled drop failed: copied=%v err=%v", untitledCopied, err)
	}
	if len(untitledSnippets) != 1 || untitledSnippets[0] != "![alt text](website/assets/screenshots/mte-en.png)" {
		t.Fatalf("untitled snippets = %v", untitledSnippets)
	}

	// External files are copied into docDir while in-dir files stay relative.
	snippets, copied, err := prepareDroppedMarkdownFiles(root, docDir, []string{extImg, localImg, extDoc})
	if err != nil {
		t.Fatal(err)
	}
	if !copied {
		t.Fatal("expected external files to be copied")
	}
	want := []string{
		"![alt text](demo.gif)",
		"![alt text](<assets/my photo (1).png>)",
		"[spec.pdf](spec.pdf)",
	}
	if strings.Join(snippets, "\n") != strings.Join(want, "\n") {
		t.Fatalf("snippets = %v, want %v", snippets, want)
	}
	if _, err := os.Stat(filepath.Join(docDir, "demo.gif")); err != nil {
		t.Fatalf("demo.gif was not copied to docDir: %v", err)
	}

	// Second drop of the same external filename allocates a unique suffix without overwriting.
	snippets2, copied2, err := prepareDroppedMarkdownFiles(root, docDir, []string{extImg})
	if err != nil || !copied2 {
		t.Fatalf("second copy failed: copied=%v err=%v", copied2, err)
	}
	if len(snippets2) != 1 || snippets2[0] != "![alt text](demo-1.gif)" {
		t.Fatalf("collision snippets = %v, want [![alt text](demo-1.gif)]", snippets2)
	}
	if _, err := os.Stat(filepath.Join(docDir, "demo-1.gif")); err != nil {
		t.Fatalf("demo-1.gif not created: %v", err)
	}
}

func TestExplorerDragInsertIntoMarkdownAndOpen(t *testing.T) {
	root := t.TempDir()
	writeTestPNG(t, filepath.Join(root, "website", "assets", "screenshots", "mte-en.png"))
	write(t, root, filepath.Join("website", "assets", "benchmarks.json"), `{"ok":true}`)
	write(t, root, "README.md", "# Title\n\nBody\n")
	write(t, root, filepath.Join("docs", "guide.md"), "# Guide\n\nEnd\n")

	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("README.md") })
	click(t, tt, "README.md")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "README.md" })
	readme := a.current()
	readme.preview.Set(false)
	tt.Frame()

	// Expand website -> assets -> screenshots so files are visible in the Explorer tree.
	for _, folder := range []string{"website", "assets", "screenshots"} {
		until(t, tt, func() bool { return tt.HasExactText(folder) })
		click(t, tt, folder)
		tt.Frame()
	}
	until(t, tt, func() bool { return tt.HasExactText("mte-en.png") && tt.HasExactText("benchmarks.json") })

	editorLinePoint := func(d *document, line int) ui.Point {
		t.Helper()
		off := d.buffer.Offset(editor.Pos{Line: line})
		r, ok := d.edit.Rect(off)
		if !ok {
			t.Fatalf("missing rect for line %d", line)
		}
		box := a.activeEditor().Bounds()
		return ui.Point{X: box.X + r.X + 4, Y: box.Y + r.Y + r.H/2}
	}

	treeRowCenter := func(name string) ui.Point {
		t.Helper()
		item, ok := tt.AccessByRole(ui.RoleTreeItem, name)
		if !ok {
			t.Fatalf("missing tree item %q", name)
		}
		return item.Bounds.Center()
	}

	dragWithShift := func(from, to ui.Point) {
		tt.Press(from, 0)
		tt.MoveTo(ui.Point{X: from.X + 12, Y: from.Y})
		tt.HoldModifiers(ui.Shift)
		tt.MoveTo(to)
		tt.Release(to)
		tt.HoldModifiers(0)
		tt.Frame()
	}

	// 1. Shift+drag mte-en.png from Explorer into line 1 of README.md inserts
	// a relative Markdown image link without copying the file.
	dragWithShift(treeRowCenter("mte-en.png"), editorLinePoint(readme, 1))
	until(t, tt, func() bool {
		return strings.Contains(readme.buffer.String(), "![alt text](website/assets/screenshots/mte-en.png)")
	})
	if a.current() != readme {
		t.Fatalf("expected README.md to remain active after Shift+drop, got %q", a.current().title())
	}
	if _, err := os.Stat(filepath.Join(root, "mte-en.png")); !os.IsNotExist(err) {
		t.Fatalf("workspace image should not be duplicated at root, stat err = %v", err)
	}
	readme.edit.Run(editor.Undo)
	tt.Frame()
	if got := readme.buffer.String(); got != "# Title\n\nBody\n" {
		t.Fatalf("undo after Explorer Shift+drop left %q", got)
	}

	// 2. Multi-select mte-en.png + benchmarks.json and Shift+drag into docs/guide.md
	// inserts both relative ../ links without copying.
	until(t, tt, func() bool { return tt.HasExactText("docs") })
	click(t, tt, "docs")
	until(t, tt, func() bool { return tt.HasExactText("guide.md") })
	click(t, tt, "guide.md")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "guide.md" })
	guide := a.current()
	guide.preview.Set(false)
	tt.Frame()

	// Select mte-en.png, Cmd+click benchmarks.json to multi-select both without opening them.
	ptImg := treeRowCenter("mte-en.png")
	ptJSON := treeRowCenter("benchmarks.json")
	tt.HoldModifiers(ui.Cmd)
	tt.Press(ptImg, ui.Cmd)
	tt.Release(ptImg)
	tt.Press(ptJSON, ui.Cmd)
	tt.Release(ptJSON)
	tt.HoldModifiers(0)
	tt.Frame()
	if a.current() != guide {
		t.Fatalf("expected guide.md to remain active during Cmd multi-select, got %q", a.current().title())
	}

	dragWithShift(ptImg, editorLinePoint(guide, 1))
	wantMulti := "![alt text](../website/assets/screenshots/mte-en.png)\n[benchmarks.json](../website/assets/benchmarks.json)"
	until(t, tt, func() bool {
		return strings.Contains(guide.buffer.String(), wantMulti)
	})
	if _, err := os.Stat(filepath.Join(root, "docs", "mte-en.png")); !os.IsNotExist(err) {
		t.Fatalf("workspace image should not be copied into docs/, stat err = %v", err)
	}

	// 3. Dragging benchmarks.json WITHOUT Shift opens it in the editor.
	tt.Drag(treeRowCenter("benchmarks.json"), a.activeEditor().Bounds().Center())
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "benchmarks.json" })
}

func TestMarkdownInsertDroppedFilesUndoable(t *testing.T) {
	root := t.TempDir()
	extDir := t.TempDir()
	extPNG := filepath.Join(extDir, "shot.png")
	writeTestPNG(t, extPNG)
	write(t, root, "post.md", "# Title\n\nBody\n")

	a := newApp(root)
	var ctx *ui.Context
	tt := ui.NewTester(func() {
		ctx = ui.Current()
		a.view()
	}, 1050, 680)
	t.Cleanup(func() { tt.Close() })

	until(t, tt, func() bool { return tt.HasExactText("post.md") })
	click(t, tt, "post.md")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "post.md" })
	d := a.current()
	tt.Frame()

	// Insert at the blank line (line 1, offset 8).
	insertAt := d.buffer.Offset(editor.Pos{Line: 1})
	ctx.Post(func() {
		a.insertDroppedMarkdownFiles(d, []string{extPNG}, insertAt, true)
	})
	until(t, tt, func() bool { return strings.Contains(d.buffer.String(), "![alt text](shot.png)") })

	if got := d.buffer.String(); got != "# Title\n![alt text](shot.png)\nBody\n" {
		t.Fatalf("unexpected buffer after drop insert: %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "shot.png")); err != nil {
		t.Fatalf("dropped image was not copied beside post.md: %v", err)
	}

	// Insertion must be cleanly undoable with a single Undo.
	d.edit.Run(editor.Undo)
	tt.Frame()
	if got := d.buffer.String(); got != "# Title\n\nBody\n" {
		t.Fatalf("undo after drop insert left %q", got)
	}
}

func TestMarkdownFileDropLiveCaretAndEmptyLineOffset(t *testing.T) {
	root := t.TempDir()
	writeTestPNG(t, filepath.Join(root, "pic.png"))
	write(t, root, "note.md", "# Title\n\n### Short\n\nTail\n")

	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("note.md") && tt.HasExactText("pic.png") })
	click(t, tt, "note.md")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "note.md" })
	d := a.current()
	d.preview.Set(false)
	// Place the normal text cursor on line 0 so dropping on line 3 proves
	// insertion uses the live drop target rather than the old caret.
	d.edit.Select(0, 0)
	tt.Frame()

	edEl := a.activeEditor()
	edBox := edEl.Bounds()
	lineStart := func(line int) int { return d.buffer.Offset(editor.Pos{Line: line}) }
	lineEnd := func(line int) int { return d.buffer.Snapshot().LineEnd(line) }
	lineY := func(line int) float32 {
		r, ok := d.edit.Rect(lineStart(line))
		if !ok {
			t.Fatalf("missing rect for line %d", line)
		}
		return edBox.Y + r.Y + r.H/2
	}

	// 1. Empty line (line 3) with pointer far to the right resolves to line 3 start.
	// Right of the short of the minimap inset and scroll bar, in the text.
	emptyPt := ui.Point{X: edBox.X + edBox.W - 150, Y: lineY(3)}
	if off, ok := editorDropOffsetAt(d.edit, edEl, emptyPt); !ok || off != lineStart(3) {
		t.Fatalf("editorDropOffsetAt(empty line right) = (%d,%v), want (%d,true)", off, ok, lineStart(3))
	}

	// 2. Blank space to the right of a short line (line 2 "### Short") resolves to line 2 end.
	shortRightPt := ui.Point{X: edBox.X + edBox.W - 150, Y: lineY(2)}
	if off, ok := editorDropOffsetAt(d.edit, edEl, shortRightPt); !ok || off != lineEnd(2) {
		t.Fatalf("editorDropOffsetAt(short line right) = (%d,%v), want (%d,true)", off, ok, lineEnd(2))
	}

	// 3. Left gutter on line 2 resolves to line 2 start.
	gutterPt := ui.Point{X: edBox.X + 8, Y: lineY(2)}
	if off, ok := editorDropOffsetAt(d.edit, edEl, gutterPt); !ok || off != lineStart(2) {
		t.Fatalf("editorDropOffsetAt(gutter) = (%d,%v), want (%d,true)", off, ok, lineStart(2))
	}

	// 4. Live Shift+drag over empty line 3 renders the blue drop caret (not
	// clobbered by link underline DrawOver) and drops at line 3 rather than line 0.
	item, ok := tt.AccessByRole(ui.RoleTreeItem, "pic.png")
	if !ok {
		t.Fatal("missing pic.png tree item")
	}
	from := item.Bounds.Center()
	beforeDrag := tt.Image()
	line3Rect, ok := d.edit.Rect(lineStart(3))
	if !ok {
		t.Fatal("missing rect for line 3")
	}
	cx := int(edBox.X + line3Rect.X)
	cy := int(edBox.Y + line3Rect.Y + line3Rect.H/2)
	bgBefore := beforeDrag.RGBAAt(cx, cy)

	tt.Press(from, 0)
	tt.MoveTo(ui.Point{X: from.X + 12, Y: from.Y})
	tt.HoldModifiers(ui.Shift)
	tt.MoveTo(emptyPt)
	tt.Frame()

	duringDrag := tt.Image()
	if got := duringDrag.RGBAAt(cx, cy); got == bgBefore {
		t.Fatalf("expected live drop caret painted at (%d,%d) during Shift+drag over empty line, pixel stayed %v", cx, cy, got)
	}

	tt.Release(emptyPt)
	tt.HoldModifiers(0)
	tt.Frame()

	want := "# Title\n\n### Short\n![alt text](pic.png)\nTail\n"
	until(t, tt, func() bool { return d.buffer.String() == want })
}

func TestMarkdownEditorBacktickFenceAutoPair(t *testing.T) {
	runCase := func(t *testing.T, initText string, steps func(tt *ui.Tester)) string {
		t.Helper()
		caret := strings.IndexByte(initText, '|')
		if caret < 0 {
			t.Fatalf("missing caret marker '|' in %q", initText)
		}
		raw := initText[:caret] + initText[caret+1:]
		root := t.TempDir()
		write(t, root, "note.md", raw)

		a, tt := testApp(t, root)
		until(t, tt, func() bool { return tt.HasExactText("note.md") })
		click(t, tt, "note.md")
		until(t, tt, func() bool { return a.current() != nil && a.current().title() == "note.md" })
		d := a.current()
		d.preview.Set(false)
		tt.Frame()

		if lang := d.language.Peek(); lang == nil || lang.Name != "Markdown" {
			t.Fatalf("expected Markdown language for note.md, got %v", lang)
		}
		a.activeEditor().Focus()
		d.edit.SetSelections(editor.Selection{Anchor: caret, Head: caret})
		tt.Frame()

		steps(tt)
		tt.Frame()

		got := d.buffer.String()
		pos := d.edit.Cursor()
		return got[:pos] + "|" + got[pos:]
	}

	typeStr := func(tt *ui.Tester, text string) {
		for _, r := range text {
			tt.Type(string(r))
		}
	}

	t.Run("inline code pairs and steps over normally", func(t *testing.T) {
		got := runCase(t, "Hello |", func(tt *ui.Tester) {
			typeStr(tt, "`code`")
		})
		if got != "Hello `code`|" {
			t.Fatalf("got %q, want %q", got, "Hello `code`|")
		}
	})

	t.Run("triple backtick at line start opens complete fenced block", func(t *testing.T) {
		got := runCase(t, "|", func(tt *ui.Tester) {
			typeStr(tt, "```")
		})
		if got != "```|\n```" {
			t.Fatalf("got %q, want %q", got, "```|\n```")
		}
	})

	t.Run("triple backtick then language and enter places caret inside fence", func(t *testing.T) {
		got := runCase(t, "|", func(tt *ui.Tester) {
			typeStr(tt, "```go")
			tt.Key(0, ui.KeyEnter)
		})
		if got != "```go\n|\n```" {
			t.Fatalf("got %q, want %q", got, "```go\n|\n```")
		}
	})

	t.Run("closing an unclosed fence does not append extra backtick or fence", func(t *testing.T) {
		got := runCase(t, "```go\nfmt.Println(1)\n|", func(tt *ui.Tester) {
			typeStr(tt, "```")
		})
		want := "```go\nfmt.Println(1)\n```|"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("opening a new fence after a closed fence still auto-pairs", func(t *testing.T) {
		got := runCase(t, "```go\nfmt.Println(1)\n```\n\n|", func(tt *ui.Tester) {
			typeStr(tt, "```")
		})
		want := "```go\nfmt.Println(1)\n```\n\n```|\n```"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("indented and blockquote fences preserve prefix", func(t *testing.T) {
		gotIndent := runCase(t, "  |", func(tt *ui.Tester) {
			typeStr(tt, "```")
		})
		if gotIndent != "  ```|\n  ```" {
			t.Fatalf("indented got %q, want %q", gotIndent, "  ```|\n  ```")
		}
		gotQuote := runCase(t, "> |", func(tt *ui.Tester) {
			typeStr(tt, "```go")
			tt.Key(0, ui.KeyEnter)
		})
		if gotQuote != "> ```go\n> |\n> ```" {
			t.Fatalf("blockquote got %q, want %q", gotQuote, "> ```go\n> |\n> ```")
		}
	})

	t.Run("fourth backtick extends paired fence and backspace undoes paired fence", func(t *testing.T) {
		gotFour := runCase(t, "|", func(tt *ui.Tester) {
			typeStr(tt, "````")
		})
		if gotFour != "````|\n````" {
			t.Fatalf("four backticks got %q, want %q", gotFour, "````|\n````")
		}
		gotBack := runCase(t, "|", func(tt *ui.Tester) {
			typeStr(tt, "```")
			tt.Key(0, ui.KeyBackspace)
		})
		if gotBack != "``|" {
			t.Fatalf("backspace got %q, want %q", gotBack, "``|")
		}
	})

	t.Run("mid-line triple backticks do not append extra backtick", func(t *testing.T) {
		got := runCase(t, "Use |", func(tt *ui.Tester) {
			typeStr(tt, "```")
		})
		if got != "Use ```|" {
			t.Fatalf("got %q, want %q", got, "Use ```|")
		}
	})
}
