package languages

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func collectFolds(t *testing.T, filename, content string) map[int]int {
	t.Helper()
	lang := Default().For(filename)
	if lang == nil {
		t.Fatalf("no language resolved for %q", filename)
	}
	fn, ok := lang.Tokenizer.(editor.HighlighterFunc)
	if !ok {
		t.Fatalf("%q (%s) tokenizer is not HighlighterFunc", filename, lang.Name)
	}
	buf := editor.NewBuffer(content)
	snap := buf.Snapshot()
	hl := fn(snap, func() {})
	folder, ok := hl.(editor.Folder)
	if !ok {
		t.Fatalf("%q (%s) highlighter does not implement editor.Folder", filename, lang.Name)
	}
	got := make(map[int]int)
	for line := range snap.LineCount() {
		if end, ok := folder.FoldEnd(line); ok {
			got[line] = end
		}
	}
	return got
}

func assertFoldsEqual(t *testing.T, filename, content string, want map[int]int) {
	t.Helper()
	got := collectFolds(t, filename, content)
	if !maps.Equal(got, want) {
		t.Fatalf("%s folds = %v, want %v", filename, got, want)
	}
}

func TestMarkdownHierarchicalFolding(t *testing.T) {
	content := "" +
		"---\n" + // 0: frontmatter start
		"title: Demo\n" + // 1
		"---\n" + // 2: frontmatter end
		"\n" + // 3
		"# Title\n" + // 4: H1
		"\n" + // 5
		"## Section A\n" + // 6: H2
		"### Sub A1\n" + // 7: H3
		"\n" + // 8
		"```bash\n" + // 9: fenced code block
		"# not a heading\n" + // 10
		"echo hi\n" + // 11
		"```\n" + // 12: fence close
		"\n" + // 13
		"Inline ```code``` stays inline.\n" + // 14
		"\n" + // 15
		"### Sub A2\n" + // 16: H3
		"- item 1\n" + // 17: list parent
		"  - child 1\n" + // 18
		"  - child 2\n" + // 19
		"- item 2\n" + // 20
		"\n" + // 21
		"<!--\n" + // 22: html comment
		"# ignored comment heading\n" + // 23
		"-->\n" + // 24
		"\n" + // 25
		"## Section B\n" + // 26: H2 (empty heading before next H2)
		"\n" + // 27
		"## Section C\n" + // 28: H2
		"final line" // 29

	want := map[int]int{
		0:  2,  // frontmatter
		4:  29, // # Title
		6:  24, // ## Section A (stops before blank line 25 / ## Section B)
		7:  14, // ### Sub A1 (stops before blank line 15 / ### Sub A2)
		9:  12, // ```bash ... ```
		16: 24, // ### Sub A2
		17: 19, // - item 1 -> nested list
		22: 24, // <!-- ... -->
		28: 29, // ## Section C (empty ## Section B at 26 is not foldable)
	}
	assertFoldsEqual(t, "doc.md", content, want)
	assertFoldsEqual(t, "doc.mdx", content, want)
}

func TestMarkdownSetextAndTildeFence(t *testing.T) {
	content := "" +
		"Main\n" + // 0: Setext H1
		"====\n" + // 1
		"intro\n" + // 2
		"\n" + // 3
		"Sub\n" + // 4: Setext H2
		"---\n" + // 5
		"~~~go\n" + // 6: tilde fence
		"# comment\n" + // 7
		"~~~\n" + // 8
		"\n" + // 9
		"Empty\n" + // 10: empty Setext H2 at EOF (no body)
		"---" // 11

	want := map[int]int{
		0: 11,
		4: 8,
		6: 8,
	}
	assertFoldsEqual(t, "setext.md", content, want)
}

func TestMarkdownVSCodeBlocksHTMLTablesQuotesRegions(t *testing.T) {
	content := "" +
		"<p align=\"center\">\n" + // 0: multi-line HTML block (0..2)
		"  <img src=\"packaging/icon.png\" width=\"128\">\n" + // 1
		"</p>\n" + // 2
		"\n" + // 3
		"<h1 align=\"center\">MTE</h1>\n" + // 4: single-line HTML (not folded)
		"\n" + // 5
		"<p align=\"center\"><a href=\"README.md\">EN</a> · <strong>ZH</strong></p>\n" + // 6: single-line (not folded)
		"\n" + // 7
		"<p align=\"center\">\n" + // 8: multi-line HTML block (8..11)
		"  <a href=\"a\"><img src=\"1\"></a>\n" + // 9
		"  <a href=\"b\"><img src=\"2\"></a>\n" + // 10
		"</p>\n" + // 11
		"\n" + // 12
		"<!-- #region Features -->\n" + // 13: region start (13..24)
		"## Table\n" + // 14: heading (14..18)
		"| Col A | Col B |\n" + // 15: GFM table (15..18)
		"| --- | --- |\n" + // 16
		"| 1 | 2 |\n" + // 17
		"| 3 | 4 |\n" + // 18
		"\n" + // 19
		"> Quote line 1\n" + // 20: blockquote (20..23)
		">> Nested 1\n" + // 21: nested blockquote (21..22)
		">> Nested 2\n" + // 22
		"> Quote line 4\n" + // 23
		"<!-- #endregion -->\n" + // 24: region end
		"\n" + // 25
		"> Single line quote\n" + // 26: single line (not folded)
		"\n" + // 27
		"<details>\n" + // 28: container HTML with blank lines & inner heading (28..35)
		"  <summary>More</summary>\n" + // 29
		"\n" + // 30
		"### Inside\n" + // 31: heading closed before </details> (31..32)
		"detail text\n" + // 32
		"\n" + // 33
		"See <https://example.com> for docs.\n" + // 34: autolink must not open HTML tag
		"</details>\n" + // 35
		"\n" + // 36
		"- Step 1\n" + // 37: list item with indented fence (37..41)
		"  ```sh\n" + // 38: indented fence (38..41)
		"echo col0\n" + // 39: column-0 line inside indented fence
		"  echo hi\n" + // 40
		"  ```\n" + // 41
		"- Step 2" // 42

	want := map[int]int{
		0:  2,  // <p>...</p>
		8:  11, // <p>...</p>
		13: 24, // <!-- #region --> ... <!-- #endregion -->
		14: 42, // ## Table (runs to EOF)
		15: 18, // GFM table
		20: 23, // > blockquote
		21: 22, // >> nested blockquote
		28: 35, // <details>...</details>
		31: 34, // ### Inside (closed before </details>, lastNonBlank=34)
		37: 41, // - Step 1 with indented fence
		38: 41, // indented ```sh ... ```
	}
	assertFoldsEqual(t, "README.zh-CN.md", content, want)
}

func TestOrgFolding(t *testing.T) {
	content := "" +
		"* Top\n" + // 0
		":PROPERTIES:\n" + // 1
		":ID: 123\n" + // 2
		":END:\n" + // 3
		"** Child\n" + // 4
		"#+BEGIN_SRC python\n" + // 5
		"* not a heading\n" + // 6
		"#+END_SRC\n" + // 7
		"\n" + // 8
		"* Next\n" + // 9
		"body" // 10

	want := map[int]int{
		0: 7,
		1: 3,
		4: 7,
		5: 7,
		9: 10,
	}
	assertFoldsEqual(t, "notes.org", content, want)
}

func TestAsciiDocFolding(t *testing.T) {
	content := "" +
		"= Doc Title\n" + // 0
		"== Chapter 1\n" + // 1
		"----\n" + // 2
		"== not a heading\n" + // 3
		"----\n" + // 4
		"=== Section 1.1\n" + // 5
		"text\n" + // 6
		"\n" + // 7
		"== Chapter 2\n" + // 8
		"more" // 9

	want := map[int]int{
		0: 9,
		1: 6,
		2: 4,
		5: 6,
		8: 9,
	}
	assertFoldsEqual(t, "guide.adoc", content, want)
}

func TestTypstFolding(t *testing.T) {
	content := "" +
		"= Heading 1\n" + // 0
		"== Heading 2\n" + // 1
		"#let f(x) = {\n" + // 2
		"  x + 1\n" + // 3
		"}\n" + // 4
		"```typ\n" + // 5
		"= ignored\n" + // 6
		"```\n" + // 7
		"\n" + // 8
		"== Heading 2b\n" + // 9
		"done" // 10

	want := map[int]int{
		0: 10,
		1: 7,
		2: 3,
		5: 7,
		9: 10,
	}
	assertFoldsEqual(t, "paper.typ", content, want)
}

func TestRSTFolding(t *testing.T) {
	content := "" +
		"=====\n" + // 0: overline H1
		"Title\n" + // 1
		"=====\n" + // 2
		"\n" + // 3
		"Section\n" + // 4: underline H2
		"-------\n" + // 5
		".. note::\n" + // 6: indented directive
		"   line 1\n" + // 7
		"   line 2\n" + // 8
		"\n" + // 9
		"Section 2\n" + // 10: underline H2
		"---------\n" + // 11
		"body" // 12

	want := map[int]int{
		0:  12,
		4:  8,
		6:  8,
		10: 12,
	}
	assertFoldsEqual(t, "readme.rst", content, want)
}

func TestWikitextFolding(t *testing.T) {
	content := "" +
		"= Top =\n" + // 0
		"== Sub ==\n" + // 1
		"text\n" + // 2
		"<!--\n" + // 3
		"== ignored ==\n" + // 4
		"-->\n" + // 5
		"== Sub 2 ==\n" + // 6
		"end" // 7

	want := map[int]int{
		0: 7,
		1: 5,
		3: 5,
		6: 7,
	}
	assertFoldsEqual(t, "page.wiki", content, want)
}

func TestLaTeXFolding(t *testing.T) {
	content := "" +
		`\begin{document}` + "\n" + // 0
		`\section{Intro}` + "\n" + // 1
		`\subsection{Details}` + "\n" + // 2
		`\begin{verbatim}` + "\n" + // 3
		`\section{Ignored}` + "\n" + // 4
		`\end{verbatim}` + "\n" + // 5
		`\section{Next}` + "\n" + // 6
		"body\n" + // 7
		`\end{document}` // 8

	want := map[int]int{
		0: 8,
		1: 5,
		2: 5,
		3: 5,
		6: 7,
	}
	assertFoldsEqual(t, "main.tex", content, want)
}

func TestTOMLAndINIFolding(t *testing.T) {
	tomlContent := "" +
		"[package]\n" + // 0
		`name = "mte"` + "\n" + // 1
		`desc = """` + "\n" + // 2
		"[not.a.table]\n" + // 3
		`"""` + "\n" + // 4
		"\n" + // 5
		"[dependencies]\n" + // 6
		`a = "1"` + "\n" + // 7
		"[dependencies.bar]\n" + // 8
		"features = [\n" + // 9
		`  "x",` + "\n" + // 10
		"]\n" + // 11
		"\n" + // 12
		"[profile.release]\n" + // 13
		"opt-level = 3" // 14

	assertFoldsEqual(t, "Cargo.toml", tomlContent, map[int]int{
		0:  4,  // [package]
		2:  4,  // multiline string
		6:  11, // [dependencies] encloses [dependencies.bar]
		8:  11, // [dependencies.bar]
		9:  10, // features = [ ... ]
		13: 14, // [profile.release]
	})

	iniContent := "" +
		"[core]\n" + // 0
		"editor = mte\n" + // 1
		"\n" + // 2
		`[branch "main"]` + "\n" + // 3
		"remote = origin\n" + // 4
		"\n" + // 5
		"[database]\n" + // 6
		"host = localhost\n" + // 7
		"[database.pool]\n" + // 8
		"max = 10" // 9

	assertFoldsEqual(t, ".gitconfig", iniContent, map[int]int{
		0: 1,
		3: 4,
		6: 9,
		8: 9,
	})
}

func TestFoldingRecomputesAfterEdit(t *testing.T) {
	lang := Default().For("notes.md")
	fn := lang.Tokenizer.(editor.HighlighterFunc)
	buf := editor.NewBuffer("# H1\nbody\n")
	oldSnap := buf.Snapshot()
	hl := fn(oldSnap, func() {})
	folder := hl.(editor.Folder)

	if end, ok := folder.FoldEnd(0); !ok || end != 1 {
		t.Fatalf("initial FoldEnd(0) = (%d, %v), want (1, true)", end, ok)
	}

	inserted := "## H2\nchild\n"
	pos := buf.Len()
	buf.Edit(editor.Edit{Start: pos, End: pos, Text: inserted})
	newSnap := buf.Snapshot()
	hl.Edit(oldSnap, newSnap, []editor.Change{{
		OldStart: pos, OldEnd: pos,
		NewStart: pos, NewEnd: pos + len(inserted),
	}})

	if end, ok := folder.FoldEnd(0); !ok || end != 3 {
		t.Fatalf("after edit FoldEnd(0) = (%d, %v), want (3, true)", end, ok)
	}
	if end, ok := folder.FoldEnd(2); !ok || end != 3 {
		t.Fatalf("after edit FoldEnd(2) = (%d, %v), want (3, true)", end, ok)
	}
}

func TestNonSectionLanguagesDoNotOverrideMyGoFolder(t *testing.T) {
	for _, filename := range []string{"main.go", "app.ts", "data.json", "script.py"} {
		lang := Default().For(filename)
		if lang == nil {
			t.Fatalf("no language for %q", filename)
		}
		fn, ok := lang.Tokenizer.(editor.HighlighterFunc)
		if !ok {
			continue
		}
		hl := fn(editor.NewBuffer("x\n").Snapshot(), func() {})
		if _, isFolder := hl.(editor.Folder); isFolder {
			t.Fatalf("%q (%s) should not override MyGo's default folder", filename, lang.Name)
		}
	}
}


func TestScopeHeadersMarkdownHierarchyAndExclusions(t *testing.T) {
	lang := Default().For("guide.md")
	fn := lang.Tokenizer.(editor.HighlighterFunc)
	src := strings.Join([]string{
		"# Top",          // 0
		"intro",          // 1
		"## Sub A",       // 2
		"```go",          // 3 (fenced code block must not become a sticky header)
		"# not heading",  // 4
		"func f() {}",    // 5
		"```",            // 6
		"- list item",    // 7 (list must not become a sticky header)
		"  - nested",     // 8
		"### Deep",       // 9
		"body",           // 10
		"",               // 11 (trailing blank line stays inside ### Deep, no flicker)
		"## Sub B",       // 12
		"Setext Title",   // 13
		"------------",   // 14
		"after setext",   // 15
		"# Second Top",   // 16
		"end",            // 17
	}, "\n")
	buf := editor.NewBuffer(src)
	hl := fn(buf.Snapshot(), func() {})
	sh, ok := hl.(editor.ScopeHeaderer)
	if !ok {
		t.Fatal("Markdown highlighter does not implement editor.ScopeHeaderer")
	}

	cases := []struct {
		line int
		want []int
	}{
		{0, nil},
		{1, []int{0}},
		{2, []int{0}},
		{5, []int{2, 0}},     // inside code fence: only real headings, not ```go or # not heading
		{8, []int{2, 0}},     // inside nested list: only headings
		{9, []int{2, 0}},     // heading line itself only reports enclosing parents
		{10, []int{9, 2, 0}}, // innermost first
		{11, []int{9, 2, 0}}, // trailing blank line before ## Sub B stays in ### Deep
		{12, []int{0}},       // ## Sub B closes ## Sub A and ### Deep
		{15, []int{13, 0}},   // Setext H2 closes ## Sub B, pins title line 13
		{16, nil},            // # Second Top closes # Top
		{17, []int{16}},
	}
	for _, tc := range cases {
		got := sh.ScopeHeaders(tc.line)
		if !slices.Equal(got, tc.want) {
			t.Errorf("ScopeHeaders(%d) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

func TestScopeHeadersOtherSectionLanguages(t *testing.T) {
	// TOML nested tables.
	tomlSrc := "[server]\nhost = 'a'\n[server.tls]\nenabled = true\n[db]\nurl = 'x'\n"
	tomlHL := Default().For("config.toml").Tokenizer.(editor.HighlighterFunc)(editor.NewBuffer(tomlSrc).Snapshot(), func() {})
	tomlSH := tomlHL.(editor.ScopeHeaderer)
	if got := tomlSH.ScopeHeaders(3); !slices.Equal(got, []int{2, 0}) {
		t.Fatalf("TOML ScopeHeaders(3) = %v, want [2 0]", got)
	}
	if got := tomlSH.ScopeHeaders(5); !slices.Equal(got, []int{4}) {
		t.Fatalf("TOML ScopeHeaders(5) = %v, want [4]", got)
	}

	// RST overline heading should pin title line (1), not adornment line (0).
	rstSrc := "=====\nTitle\n=====\n\nbody\n"
	rstHL := Default().For("doc.rst").Tokenizer.(editor.HighlighterFunc)(editor.NewBuffer(rstSrc).Snapshot(), func() {})
	rstSH := rstHL.(editor.ScopeHeaderer)
	if got := rstSH.ScopeHeaders(4); !slices.Equal(got, []int{1}) {
		t.Fatalf("RST ScopeHeaders(4) = %v, want [1]", got)
	}

	// LaTeX section hierarchy.
	texSrc := "\\begin{document}\n\\section{Intro}\ntext\n\\subsection{Details}\nmore\n\\end{document}\n"
	texHL := Default().For("paper.tex").Tokenizer.(editor.HighlighterFunc)(editor.NewBuffer(texSrc).Snapshot(), func() {})
	texSH := texHL.(editor.ScopeHeaderer)
	if got := texSH.ScopeHeaders(4); !slices.Equal(got, []int{3, 1}) {
		t.Fatalf("LaTeX ScopeHeaders(4) = %v, want [3 1]", got)
	}
}

func TestScopeHeadersUpdateAfterEdit(t *testing.T) {
	lang := Default().For("notes.md")
	fn := lang.Tokenizer.(editor.HighlighterFunc)
	buf := editor.NewBuffer("# H1\nbody\n")
	oldSnap := buf.Snapshot()
	hl := fn(oldSnap, func() {})
	sh := hl.(editor.ScopeHeaderer)
	if got := sh.ScopeHeaders(1); !slices.Equal(got, []int{0}) {
		t.Fatalf("initial ScopeHeaders(1) = %v, want [0]", got)
	}

	inserted := "## H2\nchild\n"
	pos := buf.Len()
	buf.Edit(editor.Edit{Start: pos, End: pos, Text: inserted})
	newSnap := buf.Snapshot()
	hl.Edit(oldSnap, newSnap, []editor.Change{{
		OldStart: pos, OldEnd: pos,
		NewStart: pos, NewEnd: pos + len(inserted),
	}})

	if got := sh.ScopeHeaders(3); !slices.Equal(got, []int{2, 0}) {
		t.Fatalf("after edit ScopeHeaders(3) = %v, want [2 0]", got)
	}
}
