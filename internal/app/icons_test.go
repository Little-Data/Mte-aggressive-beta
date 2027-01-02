package app

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"strconv"
	"strings"
	"testing"
)

func TestUIIconTrySVGFallsBackWhenMissing(t *testing.T) {
	if svg := uiIcon("codicons/does-not-exist").trySVG(); svg != nil {
		t.Fatal("missing icon should return nil")
	}
	if icon := uiIcon("codicons/check").trySVG(); icon == nil {
		t.Fatal("embedded check icon should parse")
	}
}

func TestEmbeddedUIIconsValidAndCached(t *testing.T) {
	dirs := []string{"codicons", "icons"}
	embedded := make(map[uiIcon]bool)
	for _, dir := range dirs {
		entries, err := fs.ReadDir(uiIconsFS, "assets/"+dir)
		if err != nil {
			t.Fatalf("read embedded %s dir: %v", dir, err)
		}
		if len(entries) == 0 {
			t.Fatalf("expected embedded SVG icons in assets/%s", dir)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".svg") {
				t.Fatalf("unexpected entry in assets/%s: %s", dir, name)
			}
			id := uiIcon(dir + "/" + strings.TrimSuffix(name, ".svg"))
			embedded[id] = true
			first := id.svg()
			if first == nil {
				t.Fatalf("icon %q parsed to nil", id)
			}
			if unsup := first.Unsupported(); len(unsup) > 0 {
				t.Fatalf("icon %q uses unsupported SVG features: %v", id, unsup)
			}
			if second := id.svg(); second != first {
				t.Fatalf("icon %q was not cached", id)
			}
		}
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "icons.go", nil, 0)
	if err != nil {
		t.Fatalf("parse icons.go: %v", err)
	}
	referenced := make(map[uiIcon]bool)
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			ident, ok := vs.Type.(*ast.Ident)
			if !ok || ident.Name != "uiIcon" || len(vs.Values) != 1 {
				continue
			}
			lit, ok := vs.Values[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				continue
			}
			val, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatalf("unquote %s: %v", lit.Value, err)
			}
			id := uiIcon(val)
			if !embedded[id] {
				t.Fatalf("icon constant %s references missing SVG %q", vs.Names[0].Name, id)
			}
			referenced[id] = true
		}
	}
	for id := range embedded {
		if !referenced[id] {
			t.Fatalf("embedded SVG %q is not referenced by any uiIcon constant", id)
		}
	}
}
