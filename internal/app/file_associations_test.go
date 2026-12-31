package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseWindowsFileAssociationExtensions(t *testing.T) {
	got := parseWindowsFileAssociationExtensions(" .txt, MD ; *.mdx，prisma、.jsonc\tC++ \n txt .YAML ")
	want := []string{"txt", "md", "mdx", "prisma", "jsonc", "c++", "yaml"}
	if !slices.Equal(got, want) {
		t.Fatalf("parseWindowsFileAssociationExtensions() = %v, want %v", got, want)
	}

	// Reject invalid tokens, path traversal, quotes, punctuation-only, or overly long names.
	invalid := parseWindowsFileAssociationExtensions(`"" ... *** --- ___ a/b a\b a:b foo?bar 中文 ` +
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa .ok_1 .my-ext")
	if !slices.Equal(invalid, []string{"ok_1", "my-ext"}) {
		t.Fatalf("invalid filter got %v, want [ok_1 my-ext]", invalid)
	}

	if empty := parseWindowsFileAssociationExtensions(" , ; \t\n "); len(empty) != 0 {
		t.Fatalf("expected empty slice, got %v", empty)
	}
}

func TestWindowsFileAssociationEntriesAndCleanup(t *testing.T) {
	entries := windowsFileAssociationEntries(`C:\Apps\MTE\MTE.exe`, []string{"md", "txt", "mdx"})
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}

	if entries[0].progID != "com.example.mte.prebeta.md" ||
		entries[0].classKey != `Software\Classes\com.example.mte.prebeta.md` ||
		entries[0].description != "Markdown Document" ||
		entries[0].icon != `C:\Apps\MTE\MTE.exe,0` ||
		entries[0].command != `"C:\Apps\MTE\MTE.exe" "%1"` ||
		entries[0].openWithKey != `Software\Classes\.md\OpenWithProgids` {
		t.Fatalf("unexpected md entry: %+v", entries[0])
	}
	if entries[1].description != "Text and Source Code" {
		t.Fatalf("unexpected txt description: %q", entries[1].description)
	}
	if entries[2].progID != "com.example.mte.prebeta.mdx" ||
		entries[2].description != "MDX File" ||
		entries[2].openWithKey != `Software\Classes\.mdx\OpenWithProgids` {
		t.Fatalf("unexpected custom mdx entry: %+v", entries[2])
	}

	ext, ok := windowsFileAssociationExtFromProgID("com.example.mte.prebeta.prisma")
	if !ok || ext != "prisma" {
		t.Fatalf("expected prisma from ProgID, got ok=%v ext=%q", ok, ext)
	}
	extUpper, ok := windowsFileAssociationExtFromProgID("COM.EXAMPLE.MTE.PREBETA.MDX")
	if !ok || extUpper != "mdx" {
		t.Fatalf("expected case-insensitive ProgID match, got ok=%v ext=%q", ok, extUpper)
	}
	for _, bad := range []string{"com.example.mte.prebeta.", "com.other.app.txt", "com.example.mte.prebeta.bad/ext", "txtfile"} {
		if gotExt, ok := windowsFileAssociationExtFromProgID(bad); ok {
			t.Fatalf("expected %q to be rejected, got %q", bad, gotExt)
		}
	}

	owKey, progIDVal, delKeys := windowsFileAssociationCleanupKeys("com.example.mte.prebeta.mdx", "mdx")
	if owKey != `Software\Classes\.mdx\OpenWithProgids` || progIDVal != "com.example.mte.prebeta.mdx" {
		t.Fatalf("unexpected cleanup OpenWith target: %q / %q", owKey, progIDVal)
	}
	wantDel := []string{
		`Software\Classes\com.example.mte.prebeta.mdx\shell\open\command`,
		`Software\Classes\com.example.mte.prebeta.mdx\shell\open`,
		`Software\Classes\com.example.mte.prebeta.mdx\shell`,
		`Software\Classes\com.example.mte.prebeta.mdx\DefaultIcon`,
		`Software\Classes\com.example.mte.prebeta.mdx`,
	}
	if !slices.Equal(delKeys, wantDel) {
		t.Fatalf("cleanup deleteKeys = %v, want %v", delKeys, wantDel)
	}
}

func TestWindowsFileAssociationCLIFlags(t *testing.T) {
	reqEq, err := parseCLIArgs([]string{cliFlagInstallFileAssociations + "=txt,md,.mdx"}, "")
	if err != nil || !reqEq.installFileAssociations || reqEq.installFileAssociationsRaw != "txt,md,.mdx" {
		t.Fatalf("unexpected = form parse result: %+v err=%v", reqEq, err)
	}

	reqSpace, err := parseCLIArgs([]string{cliFlagInstallFileAssociations, "json,yaml"}, "")
	if err != nil || !reqSpace.installFileAssociations || reqSpace.installFileAssociationsRaw != "json,yaml" {
		t.Fatalf("unexpected space form parse result: %+v err=%v", reqSpace, err)
	}

	reqEmpty, err := parseCLIArgs([]string{cliFlagInstallFileAssociations + "="}, "")
	if err != nil || !reqEmpty.installFileAssociations || reqEmpty.installFileAssociationsRaw != "" {
		t.Fatalf("unexpected empty form parse result: %+v err=%v", reqEmpty, err)
	}

	reqUninst, err := parseCLIArgs([]string{cliFlagUninstallFileAssociations}, "")
	if err != nil || !reqUninst.uninstallFileAssociations {
		t.Fatalf("unexpected uninstall parse result: %+v err=%v", reqUninst, err)
	}
}

func TestWindowsKnownFileAssociationNamesMatchMygoJSON(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatalf("read mygo.json: %v", err)
	}
	var cfg struct {
		FileAssociations []struct {
			Ext       []string `json:"ext"`
			Name      string   `json:"name"`
			Platforms []string `json:"platforms"`
		} `json:"fileAssociations"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse mygo.json: %v", err)
	}

	want := make(map[string]string)
	for _, fa := range cfg.FileAssociations {
		if !slices.Contains(fa.Platforms, "windows") {
			continue
		}
		for _, ext := range fa.Ext {
			want[ext] = fa.Name
		}
	}
	if len(want) != len(windowsKnownFileAssociationNames) {
		t.Fatalf("windowsKnownFileAssociationNames has %d entries, mygo.json has %d Windows extensions",
			len(windowsKnownFileAssociationNames), len(want))
	}
	for ext, wantName := range want {
		if gotName, ok := windowsKnownFileAssociationNames[ext]; !ok || gotName != wantName {
			t.Errorf("extension %q: got %q (ok=%v), want %q", ext, gotName, ok, wantName)
		}
	}
}
