package settings

import (
	"testing"
)

func TestEditorAssociationsParseAndStore(t *testing.T) {
	store := Store{Dir: t.TempDir()}
	encoded := FormatEditorAssociations(map[string]string{
		"*.md":  "mte.markdownPreview",
		"*.svg": "default",
	})
	if err := store.Save("", Values{EditorAssociations: encoded}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load("")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := ParseEditorAssociations(loaded[EditorAssociations])
	if err != nil {
		t.Fatal(err)
	}
	if rules["*.md"] != "mte.markdownPreview" || rules["*.svg"] != "default" {
		t.Fatalf("unexpected loaded associations: %+v", rules)
	}

	for _, bad := range []string{"[]", "null", `{"*.md": 123}`, `{"": "default"}`} {
		if _, err := ParseEditorAssociations(bad); err == nil {
			t.Fatalf("expected error for invalid associations %q", bad)
		}
	}
}

func TestMatchEditorAssociationSpecificity(t *testing.T) {
	rules := map[string]string{
		"*":            "default",
		"*.md":         "mte.markdownPreview",
		"docs/*.md":    "default",
		"CHANGELOG.md": "mte.markdownPreview",
		"*.svg":        "",
	}
	cases := []struct {
		path string
		want string
	}{
		{"/repo/README.MD", "mte.markdownPreview"},
		{"/repo/docs/guide.md", "default"},
		{"/repo/CHANGELOG.md", "mte.markdownPreview"},
		{"/repo/main.go", "default"},
		{"/repo/icon.svg", "default"}, // empty rule for *.svg falls back to *
	}
	for _, tc := range cases {
		if got := MatchEditorAssociation(tc.path, rules); got != tc.want {
			t.Fatalf("MatchEditorAssociation(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}

	if !ValidEditorAssociationPattern("*.md") || !ValidEditorAssociationPattern("docs/*.md") || !ValidEditorAssociationPattern("**/README.md") {
		t.Fatal("valid patterns rejected")
	}
	if ValidEditorAssociationPattern("") || ValidEditorAssociationPattern("[") || ValidEditorAssociationPattern("**/") {
		t.Fatal("invalid patterns accepted")
	}

	shorthand := map[string]string{
		".md":  "mte.markdownPreview",
		".env": "default",
	}
	if got := MatchEditorAssociation("/repo/README.zh-CN.md", shorthand); got != "mte.markdownPreview" {
		t.Fatalf("extension shorthand .md did not match README.zh-CN.md: got %q", got)
	}
	if got := MatchEditorAssociation("/repo/.env", shorthand); got != "default" {
		t.Fatalf("dotfile .env did not match: got %q", got)
	}
}
