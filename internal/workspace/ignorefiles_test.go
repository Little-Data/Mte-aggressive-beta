package workspace

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSearchIgnoreFilesAndNegation(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".gitignore", strings.Join([]string{
		"# comment",
		"/.mygo/",
		"*.log",
		"!keep.log",
		"logs/**",
		"!logs/important.txt",
		"blocked/",
		"!blocked/cannot-reinclude.txt",
		"/root-only.txt",
		"trailing\\ ",
		"[unclosed-pattern",
	}, "\n")+"\n")
	write(t, root, ".ignore", "!override.log\nextra.tmp\n")
	write(t, root, ".git/info/exclude", "private.txt\n")
	write(t, root, "sub/.gitignore", "*.gen.go\n!keep.log\n")

	for _, name := range []string{
		"main.go",
		".mygo/deps/pkg.go",
		"debug.log",
		"keep.log",
		"override.log",
		"extra.tmp",
		"private.txt",
		"logs/skip.txt",
		"logs/nested/skip.txt",
		"logs/important.txt",
		"blocked/cannot-reinclude.txt",
		"root-only.txt",
		"sub/root-only.txt",
		"sub/a.gen.go",
		"sub/a.go",
		"other/a.gen.go",
	} {
		write(t, root, name, "needle")
	}

	opts := SearchOptions{
		Exclusions:     &Exclusions{},
		UseIgnoreFiles: true,
	}
	hits, more, err := SearchWithOptions(t.Context(), root, "needle", opts, -1, nil)
	if err != nil || more {
		t.Fatalf("search failed: hits=%d more=%v err=%v", len(hits), more, err)
	}
	var got []string
	for _, h := range hits {
		got = append(got, filepath.ToSlash(h.Path))
	}
	want := []string{
		"keep.log",
		"logs/important.txt",
		"main.go",
		"other/a.gen.go",
		"override.log",
		"sub/a.go",
		"sub/root-only.txt",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("UseIgnoreFiles=true:\n got: %v\nwant: %v", got, want)
	}

	// Disabling UseIgnoreFiles should reveal gitignored paths (except .git).
	opts.UseIgnoreFiles = false
	allHits, _, err := SearchWithOptions(t.Context(), root, "needle", opts, -1, nil)
	if err != nil {
		t.Fatal(err)
	}
	var allPaths []string
	for _, h := range allHits {
		allPaths = append(allPaths, filepath.ToSlash(h.Path))
	}
	for _, expected := range []string{".mygo/deps/pkg.go", "debug.log", "blocked/cannot-reinclude.txt", "private.txt", "sub/a.gen.go"} {
		if !slices.Contains(allPaths, expected) {
			t.Fatalf("expected %q when UseIgnoreFiles=false, got %v", expected, allPaths)
		}
	}

	// Folder search inside an ignored directory returns no hits; inside a visible
	// subdirectory still enforces root and local .gitignore rules.
	folderOpts := SearchOptions{Exclusions: &Exclusions{}, UseIgnoreFiles: true, Folder: ".mygo"}
	if rows, _, err := SearchWithOptions(t.Context(), root, "needle", folderOpts, -1, nil); err != nil || len(rows) != 0 {
		t.Fatalf("expected no hits inside ignored folder, got %v %v", rows, err)
	}
	folderOpts.Folder = "sub"
	subHits, _, err := SearchWithOptions(t.Context(), root, "needle", folderOpts, -1, nil)
	if err != nil {
		t.Fatal(err)
	}
	var subGot []string
	for _, h := range subHits {
		subGot = append(subGot, filepath.ToSlash(h.Path))
	}
	if !slices.Equal(subGot, []string{"sub/a.go", "sub/root-only.txt"}) {
		t.Fatalf("folder sub got %v", subGot)
	}

	// OpenFilesOnly respects ignore files when UseIgnoreFiles is true.
	buffers := map[string]func() string{
		filepath.FromSlash(".mygo/deps/pkg.go"): func() string { return "needle" },
		filepath.FromSlash("debug.log"):         func() string { return "needle" },
		filepath.FromSlash("keep.log"):          func() string { return "needle" },
		filepath.FromSlash("sub/a.gen.go"):      func() string { return "needle" },
		filepath.FromSlash("sub/a.go"):          func() string { return "needle" },
	}
	openOpts := SearchOptions{Exclusions: &Exclusions{}, UseIgnoreFiles: true, OpenFilesOnly: true}
	openHits, _, err := SearchWithOptions(t.Context(), root, "needle", openOpts, -1, buffers)
	if err != nil {
		t.Fatal(err)
	}
	var openGot []string
	for _, h := range openHits {
		openGot = append(openGot, filepath.ToSlash(h.Path))
	}
	if !slices.Equal(openGot, []string{"keep.log", "sub/a.go"}) {
		t.Fatalf("OpenFilesOnly with ignore files got %v", openGot)
	}

	// QuickIndex and SearchPathsWithOptions also respect UseIgnoreFiles.
	idx, err := NewQuickIndexWithOptions(t.Context(), root, &Exclusions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	quickPaths, _, err := idx.Search(t.Context(), "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{".mygo/deps/pkg.go", "debug.log", "extra.tmp", "private.txt"} {
		if slices.Contains(quickPaths, filepath.FromSlash(hidden)) {
			t.Fatalf("QuickIndex leaked ignored file %q: %v", hidden, quickPaths)
		}
	}
	if !slices.Contains(quickPaths, filepath.FromSlash("logs/important.txt")) || !slices.Contains(quickPaths, "override.log") {
		t.Fatalf("QuickIndex missed un-ignored files: %v", quickPaths)
	}
}

func TestSearchUnlimitedResults(t *testing.T) {
	root := t.TempDir()
	write(t, root, "many.txt", strings.Repeat("x", 500))
	hits, more, err := SearchWithOptions(t.Context(), root, "x", SearchOptions{}, -1, nil)
	if err != nil || more || len(hits) != 500 {
		t.Fatalf("unlimited search: len=%d more=%v err=%v", len(hits), more, err)
	}
	edits, more, err := ReplacementEdits(t.Context(), strings.Repeat("x", 500), "x", "y", SearchOptions{}, -1)
	if err != nil || more || len(edits) != 500 {
		t.Fatalf("unlimited replacement edits: len=%d more=%v err=%v", len(edits), more, err)
	}
}

func TestSearchGlobalIgnoreFiles(t *testing.T) {
	root := t.TempDir()
	globalDir := t.TempDir()
	globalIgnore := filepath.Join(globalDir, "global.ignore")
	write(t, globalDir, "global.ignore", "*.bak\nsecret/\n")
	write(t, root, ".gitignore", "!keep.bak\n")
	write(t, root, "main.go", "needle")
	write(t, root, "drop.bak", "needle")
	write(t, root, "keep.bak", "needle")
	write(t, root, "secret/token.txt", "needle")

	prev := GlobalIgnorePath
	GlobalIgnorePath = func() string { return globalIgnore }
	t.Cleanup(func() { GlobalIgnorePath = prev })

	opts := SearchOptions{
		Exclusions:           &Exclusions{},
		UseIgnoreFiles:       true,
		UseGlobalIgnoreFiles: true,
	}
	hits, _, err := SearchWithOptions(t.Context(), root, "needle", opts, -1, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range hits {
		got = append(got, filepath.ToSlash(h.Path))
	}
	if !slices.Equal(got, []string{"keep.bak", "main.go"}) {
		t.Fatalf("global + local ignore got %v", got)
	}

	// Disabling UseGlobalIgnoreFiles reveals globally ignored files.
	opts.UseGlobalIgnoreFiles = false
	hits, _, err = SearchWithOptions(t.Context(), root, "needle", opts, -1, nil)
	if err != nil {
		t.Fatal(err)
	}
	got = got[:0]
	for _, h := range hits {
		got = append(got, filepath.ToSlash(h.Path))
	}
	if !slices.Equal(got, []string{"drop.bak", "keep.bak", "main.go", "secret/token.txt"}) {
		t.Fatalf("without global ignore got %v", got)
	}

	// Verify gitconfig [core] excludesFile parser.
	cfg := []byte("# comment\n[user]\n\tname = Test\n[core]\n\texcludesFile = \"~/my-ignore\" ; trailing\n")
	if v, ok := parseGitCoreExcludesFile(cfg); !ok || v != "~/my-ignore" {
		t.Fatalf("parseGitCoreExcludesFile = %q, %v", v, ok)
	}
}

func TestSearchSmartCase(t *testing.T) {
	root := t.TempDir()
	write(t, root, "a.txt", "cat Cat CAT\nfoo_bar FOO_BAR\n")

	// All lowercase with SmartCase -> case-insensitive.
	hits, _, err := SearchWithOptions(t.Context(), root, "cat", SearchOptions{SmartCase: true}, -1, nil)
	if err != nil || len(hits) != 3 {
		t.Fatalf("smartCase lowercase: len=%d err=%v", len(hits), err)
	}
	// Contains uppercase with SmartCase -> case-sensitive.
	hits, _, err = SearchWithOptions(t.Context(), root, "Cat", SearchOptions{SmartCase: true}, -1, nil)
	if err != nil || len(hits) != 1 || hits[0].Column != 5 {
		t.Fatalf("smartCase mixed case: %+v err=%v", hits, err)
	}
	// Regex escape \S must not trigger case sensitivity.
	hits, _, err = SearchWithOptions(t.Context(), root, `foo\S+`, SearchOptions{Regex: true, SmartCase: true}, -1, nil)
	if err != nil || len(hits) != 2 {
		t.Fatalf("smartCase regex escape \\S: len=%d err=%v", len(hits), err)
	}
	// Regex with real uppercase literal triggers case sensitivity.
	hits, _, err = SearchWithOptions(t.Context(), root, `FOO\S+`, SearchOptions{Regex: true, SmartCase: true}, -1, nil)
	if err != nil || len(hits) != 1 {
		t.Fatalf("smartCase regex uppercase: len=%d err=%v", len(hits), err)
	}
}
