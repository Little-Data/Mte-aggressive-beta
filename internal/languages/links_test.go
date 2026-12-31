package languages

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

func TestScanLineLinks(t *testing.T) {
	mdLine := "See [docs](guide.md), ![shot](pic.png), `https://skip.me`, and https://example.com/a(1)."
	spans := ScanLineLinks(mdLine, true)
	if len(spans) != 3 {
		t.Fatalf("expected 3 markdown links, got %+v", spans)
	}
	if spans[0].Dest != "guide.md" || spans[0].IsImage {
		t.Fatalf("span 0 = %+v, want guide.md non-image", spans[0])
	}
	if spans[1].Dest != "pic.png" || !spans[1].IsImage {
		t.Fatalf("span 1 = %+v, want pic.png image", spans[1])
	}
	if spans[2].Dest != "https://example.com/a(1)" || spans[2].IsImage {
		t.Fatalf("span 2 = %+v, want https://example.com/a(1)", spans[2])
	}

	codeLine := `// Ref: https://go.dev/doc/effective_go, and "http://example.org/test?x=1".`
	codeSpans := ScanLineLinks(codeLine, false)
	if len(codeSpans) != 2 {
		t.Fatalf("expected 2 code URLs, got %+v", codeSpans)
	}
	if codeSpans[0].Dest != "https://go.dev/doc/effective_go" {
		t.Fatalf("code span 0 = %+v", codeSpans[0])
	}
	if codeSpans[1].Dest != "http://example.org/test?x=1" {
		t.Fatalf("code span 1 = %+v", codeSpans[1])
	}
}

func TestLinksPreserveNativeSyntaxTokens(t *testing.T) {
	reg := Default()

	// URL inside a Go comment must retain TokenComment (not overwritten with TokenLink).
	goLang := reg.Named("Go")
	if goLang == nil || goLang.Tokenizer == nil {
		t.Fatal("missing Go language")
	}
	goText := "// Visit https://example.com/docs for details\n"
	buf := editor.NewBuffer(goText)
	buf.SetLanguage(goLang)
	hf, ok := goLang.Tokenizer.(editor.HighlighterFunc)
	if !ok {
		t.Fatalf("expected HighlighterFunc for Go, got %T", goLang.Tokenizer)
	}
	hl := hf(buf.Snapshot(), nil)
	hl.Highlight(0, time.Second)
	toks, ready := hl.Tokens(0, buf.Line(0), nil)
	if !ready {
		t.Fatal("Go highlighter not ready")
	}
	for _, tok := range toks {
		if tok.Kind == editor.TokenLink {
			t.Fatalf("Go comment URL should preserve native syntax token instead of TokenLink: %+v", toks)
		}
	}

	// Registry.LineTokens should return the exact active syntax tokens for the line.
	cached := reg.LineTokens(goLang, buf.Snapshot(), 0, nil)
	if len(cached) == 0 || cached[0].Kind != editor.TokenComment {
		t.Fatalf("expected LineTokens to return TokenComment, got %+v", cached)
	}
}
