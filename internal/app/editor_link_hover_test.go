package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"mte/internal/loc"
)

func TestEditorLinkThemeUnderlineAndAllFileLinks(t *testing.T) {
	root := t.TempDir()
	write(t, root, "main.go", "package main\n// https://example.com/go-docs\nconst u = \"https://example.com/go-str\"\n")
	write(t, root, "notes.txt", "Check https://example.com/plain now\n")
	a, tt := testApp(t, root)

	// Theme must provide TokenLink color for Cmd/Ctrl+hover without forcing TokenLink.Underline globally.
	th := a.currentPalette().codeTheme
	if !th.Tokens[editor.TokenLink].Color.IsSet() {
		t.Fatal("expected TokenLink.Color to be set for Cmd/Ctrl+hover")
	}

	// Go file exposes URL via LinkAt and draws syntax-matched solid underlines.
	goDoc := openPreferenceFile(t, a, tt, "main.go")
	tt.Frame()
	frame := tt.Image()
	if goDoc.edit.LinkAt == nil {
		t.Fatal("expected LinkAt on Go document")
	}
	goURLIdx := strings.Index(goDoc.buffer.String(), "https://example.com/go-docs")
	s, e, ok := goDoc.edit.LinkAt(goURLIdx + 4)
	if !ok || goDoc.buffer.Slice(s, e) != "https://example.com/go-docs" {
		t.Fatalf("Go LinkAt = (%d,%d,%v) %q", s, e, ok, goDoc.buffer.Slice(s, e))
	}
	// Verify rendered underline colors differ between comment URL and string URL,
	// matching each token's own syntax color rather than a uniform link color.
	strURLIdx := strings.Index(goDoc.buffer.String(), "https://example.com/go-str")
	edBox := a.tabs.active.Peek().editor.Bounds()
	commentRect, ok1 := goDoc.edit.Rect(goURLIdx + 4)
	stringRect, ok2 := goDoc.edit.Rect(strURLIdx + 4)
	if !ok1 || !ok2 {
		t.Fatalf("missing link rects: ok1=%v ok2=%v", ok1, ok2)
	}
	commentPx := frame.RGBAAt(int(edBox.X+commentRect.X+2), int(edBox.Y+commentRect.Y+commentRect.H-2))
	stringPx := frame.RGBAAt(int(edBox.X+stringRect.X+2), int(edBox.Y+stringRect.Y+stringRect.H-2))
	bgPx := frame.RGBAAt(int(edBox.X+commentRect.X+2), int(edBox.Y+commentRect.Y+commentRect.H-1))
	if commentPx == bgPx || stringPx == bgPx {
		t.Fatalf("expected visible solid underline under URLs: comment=%v string=%v bg=%v", commentPx, stringPx, bgPx)
	}
	if commentPx == stringPx {
		t.Fatalf("expected comment and string URL underlines to follow their own syntax colors, both got %v", commentPx)
	}
	goDoc.edit.OnHover(editor.HoverRequest{Offset: goURLIdx + 4, Version: goDoc.buffer.Version()})
	tt.Frame()
	if !tt.HasExactText(loc.EditorFollowLink()) || !tt.HasExactText("("+followLinkShortcutText()+")") {
		t.Fatalf("expected compact follow-link hover tooltip, got %q", tt.Texts())
	}

	// Plain-text file also exposes URL via LinkAt while keeping Buffer.Language() == nil.
	txtDoc := openPreferenceFile(t, a, tt, "notes.txt")
	tt.Frame()
	if txtDoc.buffer.Language() != nil {
		t.Fatalf("plain text should keep nil Language, got %v", txtDoc.buffer.Language())
	}
	if txtDoc.edit.LinkAt == nil {
		t.Fatal("expected LinkAt on plain text document")
	}
	txtURLIdx := strings.Index(txtDoc.buffer.String(), "https://example.com/plain")
	s, e, ok = txtDoc.edit.LinkAt(txtURLIdx + 6)
	if !ok || txtDoc.buffer.Slice(s, e) != "https://example.com/plain" {
		t.Fatalf("plain text LinkAt = (%d,%d,%v) %q", s, e, ok, txtDoc.buffer.Slice(s, e))
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestMarkdownImageHoverPreviewAndSecurityPolicy(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte(previewPNG(t, 40, 20)))
	}))
	t.Cleanup(srv.Close)

	root := t.TempDir()
	write(t, root, "local.png", previewPNG(t, 80, 40))
	mdContent := "![local](local.png)\n![remote](" + srv.URL + "/pic.png)\n![escape](../secret.png)\n"
	write(t, root, "doc.md", mdContent)

	a, tt := testApp(t, root)
	a.markdownClient = srv.Client()
	d := openPreferenceFile(t, a, tt, "doc.md")
	tt.Frame()

	// 1. Local image hover shows image preview, dimensions, and Follow link button.
	localIdx := strings.Index(mdContent, "local.png")
	if d.edit.OnHover == nil {
		t.Fatal("expected OnHover on Markdown document")
	}
	d.edit.OnHover(editor.HoverRequest{Offset: localIdx + 2, Version: d.buffer.Version()})
	tt.Frame()
	until(t, tt, func() bool { return tt.HasText("80 × 40 px") })
	if !tt.HasText(loc.EditorFollowLink()) {
		t.Fatalf("expected Follow link action in hover card: %q", tt.Texts())
	}

	// 2. Remote image in untrusted workspace must be blocked with 0 HTTP hits.
	a.trust.untrust(root)
	tt.Frame()
	remoteIdx := strings.Index(mdContent, srv.URL+"/pic.png")
	d.edit.OnHover(editor.HoverRequest{Offset: remoteIdx + 10, Version: d.buffer.Version()})
	tt.Frame()
	until(t, tt, func() bool { return tt.HasText(loc.EditorImageHoverBlocked()) })
	if hits.Load() != 0 {
		t.Fatalf("untrusted workspace sent %d remote image requests, want 0", hits.Load())
	}

	// 3. Trusting workspace allows remote image hover preview and caches it.
	a.trust.trust(root)
	tt.Frame()
	d.edit.OnHover(editor.HoverRequest{Offset: remoteIdx + 10, Version: d.buffer.Version()})
	tt.Frame()
	until(t, tt, func() bool { return tt.HasText("40 × 20 px") })
	if hits.Load() != 1 {
		t.Fatalf("expected 1 remote image request in trusted workspace, got %d", hits.Load())
	}

	// 4. Path traversal outside workspace fails safely.
	escIdx := strings.Index(mdContent, "../secret.png")
	d.edit.OnHover(editor.HoverRequest{Offset: escIdx + 3, Version: d.buffer.Version()})
	tt.Frame()
	until(t, tt, func() bool { return tt.HasText(loc.EditorImageHoverFailed()) })

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}

func TestEditorLinkUnderlineClippedBelowStickyScroll(t *testing.T) {
	root := t.TempDir()
	var b strings.Builder
	b.WriteString("## Section\n")
	b.WriteString("### Sub\n")
	b.WriteString("![alt text](925370-20250113105253537-573756509.png)\n")
	for i := range 60 {
		if i == 10 {
			b.WriteString("Visible link: https://example.com/visible-below-sticky\n")
		} else {
			b.WriteString("body line content\n")
		}
	}
	write(t, root, "index.md", b.String())
	var goSrc strings.Builder
	goSrc.WriteString("package main\nfunc demo() {\n\t// https://example.com/very-long-url-under-sticky-header\n")
	for range 60 {
		goSrc.WriteString("\t_ = 1\n")
	}
	goSrc.WriteString("}\n")
	write(t, root, "demo.go", goSrc.String())

	a, tt := testApp(t, root)
	d := openPreferenceFile(t, a, tt, "index.md")
	d.preview.Set(false)
	tt.Frame()

	// Scroll so line 2 (the image link) sits directly underneath the two sticky
	// header rows (lines 0 and 1: "## Section" and "### Sub").
	line2Top := d.edit.LineTop(2)
	line1Top := d.edit.LineTop(1)
	lh := line2Top - line1Top
	// Put line 2 into sticky row 1 (y ≈ lh), so its underline would land inside
	// the sticky scroll band if unclipped.
	d.edit.SetScrollY(line2Top - lh*0.5)
	tt.Frame()

	edBox := a.activeEditor().Bounds()
	frame := tt.Image()

	// Sample the underline row for the scrolled-under Markdown link, to the right
	// of "### Sub" where sticky row 1 has pure background.
	underIdx := strings.Index(d.buffer.String(), "573756509.png")
	underRect, ok := d.edit.Rect(underIdx + 2)
	if !ok {
		t.Fatal("missing rect for scrolled-under link")
	}
	sampleX := int(edBox.X + underRect.X + 4)
	sampleY := int(edBox.Y + underRect.Y + underRect.H - 2)
	bgY := int(edBox.Y + underRect.Y + underRect.H - 1)
	if got, bg := frame.RGBAAt(sampleX, sampleY), frame.RGBAAt(sampleX, bgY); got != bg {
		t.Fatalf("link underline bled onto sticky scroll area at (%d,%d): got=%v bg=%v", sampleX, sampleY, got, bg)
	}

	// Meanwhile, a visible link below the sticky scroll band still renders its underline.
	visIdx := strings.Index(d.buffer.String(), "https://example.com/visible-below-sticky")
	visRect, ok := d.edit.Rect(visIdx + 6)
	if !ok {
		t.Fatal("missing rect for visible link below sticky scroll")
	}
	visX := int(edBox.X + visRect.X + 4)
	visY := int(edBox.Y + visRect.Y + visRect.H - 2)
	visBG := frame.RGBAAt(visX, int(edBox.Y+visRect.Y+visRect.H-1))
	if got := frame.RGBAAt(visX, visY); got == visBG {
		t.Fatalf("visible link below sticky scroll lost its underline: got=%v bg=%v", got, visBG)
	}

	// Also verify bracket-based sticky scroll in Go files clips scrolled-under URL underlines.
	gd := openPreferenceFile(t, a, tt, "demo.go")
	tt.Frame()
	goLine2Top := gd.edit.LineTop(2)
	goLH := goLine2Top - gd.edit.LineTop(1)
	gd.edit.SetScrollY(goLine2Top + goLH*0.25)
	tt.Frame()

	goBox := a.activeEditor().Bounds()
	goFrame := tt.Image()
	goIdx := strings.Index(gd.buffer.String(), "very-long-url-under-sticky-header")
	goRect, ok := gd.edit.Rect(goIdx + 4)
	if !ok {
		t.Fatal("missing rect for Go URL under sticky scroll")
	}
	gx := int(goBox.X + goRect.X + 4)
	gy := int(goBox.Y + goRect.Y + goRect.H - 2)
	gbg := goFrame.RGBAAt(gx, int(goBox.Y+goRect.Y+goRect.H-1))
	if got := goFrame.RGBAAt(gx, gy); got != gbg {
		t.Fatalf("Go URL underline bled onto sticky scroll area at (%d,%d): got=%v bg=%v", gx, gy, got, gbg)
	}

	if len(tt.Untracked()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactivity: %v %v", tt.Untracked(), tt.StaticEffects())
	}
}
