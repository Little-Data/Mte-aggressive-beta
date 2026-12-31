package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestMarkdownEditorHierarchicalFolding(t *testing.T) {
	content := "" +
		"# Chapter 1\n" + // 0
		"intro\n" + // 1
		"\n" + // 2
		"## Section 1.1\n" + // 3
		"### Topic A\n" + // 4
		"```txt\n" + // 5
		"code line\n" + // 6
		"```\n" + // 7
		"note\n" + // 8
		"\n" + // 9
		"### Topic B\n" + // 10
		"body B\n" + // 11
		"\n" + // 12
		"## Section 1.2\n" + // 13
		"body 1.2\n" // 14

	a, tt, d := openStatusFile(t, "guide.md", content)
	tt.Frame()

	// Clicking the gutter fold marker on ### Topic A (line 4) folds and unfolds it.
	view := a.activeEditor().Bounds()
	lineOff := d.buffer.Offset(editor.Pos{Line: 4})
	r, ok := d.edit.Rect(lineOff)
	if !ok {
		t.Fatal("missing rect for heading line 4")
	}
	foldPt := ui.Point{X: view.X + d.edit.GutterWidth() - r.H*0.4, Y: view.Y + r.Y + r.H/2}
	tt.MoveTo(foldPt)
	tt.ClickAt(foldPt)
	if got := d.edit.Folded(); !slices.Equal(got, []int{4}) {
		t.Fatalf("gutter click folded = %v, want [4]", got)
	}
	tt.ClickAt(foldPt)
	if got := d.edit.Folded(); len(got) != 0 {
		t.Fatalf("second gutter click folded = %v, want empty", got)
	}

	// Fold Level 2 should fold ## Section 1.1 and ## Section 1.2 (depth 2 under # Chapter 1).
	if !d.edit.Run(editor.FoldLevel2) {
		t.Fatal("FoldLevel2 did not run on Markdown document")
	}
	tt.Frame()
	got := d.edit.Folded()
	slices.Sort(got)
	if !slices.Equal(got, []int{3, 13}) {
		t.Fatalf("FoldLevel2 folded lines = %v, want [3 13]", got)
	}

	// Fold Level 3 should fold ### Topic A and ### Topic B.
	if !d.edit.Run(editor.FoldLevel3) {
		t.Fatal("FoldLevel3 did not run on Markdown document")
	}
	tt.Frame()
	got = d.edit.Folded()
	slices.Sort(got)
	if !slices.Equal(got, []int{4, 10}) {
		t.Fatalf("FoldLevel3 folded lines = %v, want [4 10]", got)
	}

	// Fold All should fold Chapter, Sections, Topics, and the fenced code block.
	if !d.edit.Run(editor.FoldAll) {
		t.Fatal("FoldAll did not run on Markdown document")
	}
	tt.Frame()
	got = d.edit.Folded()
	slices.Sort(got)
	if !slices.Equal(got, []int{0, 3, 4, 5, 10, 13}) {
		t.Fatalf("FoldAll folded lines = %v, want [0 3 4 5 10 13]", got)
	}

	// Unfold All clears all folds, then Fold at a line inside Topic A folds Topic A.
	d.edit.Run(editor.UnfoldAll)
	d.edit.GoTo(editor.Pos{Line: 8})
	if !d.edit.Run(editor.Fold) {
		t.Fatal("Fold at cursor inside ### Topic A did not fold")
	}
	tt.Frame()
	if got := d.edit.Folded(); !slices.Equal(got, []int{4}) {
		t.Fatalf("Fold at line 8 folded = %v, want [4]", got)
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatal(tt.Untracked(), tt.StaticEffects())
	}
}

func TestMarkdownEditorHTMLAndTableFolding(t *testing.T) {
	content := "" +
		"<p align=\"center\">\n" + // 0
		"  <img src=\"icon.png\">\n" + // 1
		"</p>\n" + // 2
		"\n" + // 3
		"## Overview\n" + // 4
		"\n" + // 5
		"| A | B |\n" + // 6
		"| --- | --- |\n" + // 7
		"| 1 | 2 |\n" // 8

	_, tt, d := openStatusFile(t, "README.zh-CN.md", content)
	tt.Frame()

	if !d.edit.Run(editor.FoldAll) {
		t.Fatal("FoldAll did not run")
	}
	tt.Frame()
	got := d.edit.Folded()
	slices.Sort(got)
	if !slices.Equal(got, []int{0, 4, 6}) {
		t.Fatalf("FoldAll folded = %v, want [0 4 6]", got)
	}
}

func TestTOMLEditorSectionFolding(t *testing.T) {
	content := "" +
		"[package]\n" + // 0
		`name = "mte"` + "\n" + // 1
		"\n" + // 2
		"[dependencies]\n" + // 3
		`a = "1"` + "\n" + // 4
		"[dependencies.b]\n" + // 5
		`version = "2"` + "\n" // 6

	_, tt, d := openStatusFile(t, "Cargo.toml", content)
	tt.Frame()

	if !d.edit.Run(editor.FoldLevel1) {
		t.Fatal("FoldLevel1 did not run on TOML document")
	}
	tt.Frame()
	got := d.edit.Folded()
	slices.Sort(got)
	if !slices.Equal(got, []int{0, 3}) {
		t.Fatalf("TOML FoldLevel1 folded = %v, want [0 3]", got)
	}

	if !d.edit.Run(editor.FoldLevel2) {
		t.Fatal("FoldLevel2 did not run on TOML document")
	}
	tt.Frame()
	if got := d.edit.Folded(); !slices.Equal(got, []int{5}) {
		t.Fatalf("TOML FoldLevel2 folded = %v, want [5]", got)
	}
}
