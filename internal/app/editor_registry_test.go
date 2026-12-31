package app

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
	"mte/internal/settings"
	"mte/internal/textfile"
)

func TestOpenWithAndConfigureDefaultEditor(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "CHANGELOG.md", "# 更新日志\n\n第一版")
	write(t, root, "other.md", "# 其他文档")
	a, tt, _ := preferenceApp(t, root, store)
	until(t, tt, func() bool { return tt.HasExactText("CHANGELOG.md") })

	// 1. Open With from explorer context menu.
	explorerMenu(t, tt, "CHANGELOG.md")
	chooseExplorerItem(t, tt, loc.FilesOpenWith())
	until(t, tt, func() bool { return tt.HasText(loc.EditorMarkdownPreviewName()) })
	if !tt.HasText(loc.EditorTextName()) || !tt.HasText(loc.EditorConfigureDefaultFor("*.md")) {
		t.Fatalf("unexpected Open With picker choices: %q", tt.Texts())
	}
	click(t, tt, loc.EditorMarkdownPreviewName())
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorMarkdownPreview })
	if !tt.HasExactText("更新日志") || !tt.HasExactText(loc.FilesMarkdownPreview()) {
		t.Fatalf("expected Markdown preview after Open With: %q", tt.Texts())
	}

	// 2. Reopen Editor With from tab context menu -> Configure default editor for "*.md".
	tabEl, ok := tt.AccessByRole(ui.RoleTab, "CHANGELOG.md")
	if !ok {
		t.Fatal("missing CHANGELOG.md tab")
	}
	tt.RightClickAt(tabEl.Bounds.Center())
	chooseMenuItem(t, tt, loc.ReopenEditorWith())
	until(t, tt, func() bool { return tt.HasText(loc.EditorConfigureDefaultFor("*.md")) })
	click(t, tt, loc.EditorConfigureDefaultFor("*.md"))
	until(t, tt, func() bool {
		return a.picker.Peek() != nil && a.picker.Peek().title == loc.EditorSelectDefaultFor("*.md")
	})
	click(t, tt, loc.EditorMarkdownPreviewName())
	until(t, tt, func() bool { return a.picker.Peek() == nil })

	if got := a.effectiveEditorAssociations()["*.md"]; got != string(editorMarkdownPreview) {
		t.Fatalf("expected *.md default association to be %q, got %q", editorMarkdownPreview, got)
	}

	// 3. Opening another .md file normally should now default to Markdown Preview.
	click(t, tt, "other.md")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "other.md" })
	if a.current().peekKind() != editorMarkdownPreview || !tt.HasExactText("其他文档") {
		t.Fatalf("other.md should open in configured default Markdown preview, got kind=%q texts=%q", a.current().peekKind(), tt.Texts())
	}

	// 4. Switch back to Text Editor via Reopen Editor With.
	a.pickEditorForTab(a.current())
	until(t, tt, func() bool { return tt.HasText(loc.EditorTextName()) })
	click(t, tt, loc.EditorTextName())
	until(t, tt, func() bool { return a.current().peekKind() == editorText })
	if !a.current().edit.Focused() {
		t.Fatal("reopening as text editor should focus the text editor")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestBinaryNoticeAndOpenAnyway(t *testing.T) {
	root := t.TempDir()
	write(t, root, "blob.bin", "BIN\x00\xffHELLO")
	write(t, root, "apple-touch-icon.png", previewPNG(t, 64, 64))
	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("blob.bin") })

	// 1. Opening an unsupported binary file shows the binary notice pane instead of failing with a toast.
	click(t, tt, "blob.bin")
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorBinaryNotice })
	if !tt.HasText(loc.EditorBinaryNotice()) || !tt.HasText(loc.EditorOpenAnyway()) {
		t.Fatalf("expected binary notice UI, got %q", tt.Texts())
	}

	// 2. Clicking "Open Anyway" opens the editor picker; choosing Text Editor forces a read-only lossy open.
	click(t, tt, loc.EditorOpenAnyway())
	until(t, tt, func() bool { return a.picker.Peek() != nil && tt.HasText(loc.EditorTextName()) })
	click(t, tt, loc.EditorTextName())
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorText })
	d := a.current()
	if !d.forcedBinary || d.edit == nil || !d.edit.ReadOnly || d.canSave() {
		t.Fatalf("forced binary text open should be read-only and non-saveable: forced=%v edit=%v", d.forcedBinary, d.edit != nil)
	}
	content := d.edit.Buffer.String()
	if !strings.Contains(content, "BIN") || !strings.Contains(content, "HELLO") || !strings.ContainsRune(content, utf8.RuneError) {
		t.Fatalf("unexpected forced binary text content: %q", content)
	}
	if !tt.HasText(loc.EditorBinaryReadOnly()) {
		t.Fatalf("expected binary read-only status label: %q", tt.Texts())
	}

	// 3. Opening a PNG explicitly in Text Editor shows the binary notice (VS Code screenshot 2 flow),
	// and clicking "Open Anyway" -> "Image Preview" restores the image preview.
	explorerMenu(t, tt, "apple-touch-icon.png")
	chooseExplorerItem(t, tt, loc.FilesOpenWith())
	until(t, tt, func() bool { return tt.HasText(loc.EditorImagePreviewName()) && tt.HasText(loc.EditorTextName()) })
	click(t, tt, loc.EditorTextName())
	until(t, tt, func() bool {
		return a.current() != nil && a.current().title() == "apple-touch-icon.png" && a.current().peekKind() == editorBinaryNotice
	})
	click(t, tt, loc.EditorOpenAnyway())
	until(t, tt, func() bool { return tt.HasText(loc.EditorImagePreviewName()) })
	click(t, tt, loc.EditorImagePreviewName())
	until(t, tt, func() bool { return a.current().peekKind() == editorImagePreview && a.current().image != nil })
	if a.current().image.width != 64 || a.current().image.height != 64 {
		t.Fatalf("expected restored 64x64 image, got %dx%d", a.current().image.width, a.current().image.height)
	}
}

func TestSVGUnifiedImagePreviewAndSharedBuffer(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	const svg = `<svg width="40" height="40"><rect width="40" height="40" fill="green"/></svg>`
	write(t, root, "logo.svg", svg)
	write(t, root, "second.svg", svg)
	a, tt, c := preferenceApp(t, root, store)
	d := openPreferenceFile(t, a, tt, "logo.svg")
	if d.peekKind() != editorImagePreview || d.edit == nil {
		t.Fatalf("SVG should default to unified image preview with shared text model, got kind=%q edit=%v", d.peekKind(), d.edit != nil)
	}

	// Reopen via picker as Text Editor -> edit -> switch back to Image Preview without losing edits or undo.
	c.Post(func() { a.pickEditorForTab(d) })
	until(t, tt, func() bool { return tt.HasText(loc.EditorImagePreviewName()) && tt.HasText(loc.EditorTextName()) })
	click(t, tt, loc.EditorTextName())
	until(t, tt, func() bool { return d.peekKind() == editorText })
	tt.Type("<!-- edit -->")
	if !d.modified() {
		t.Fatal("expected SVG edit to mark document modified")
	}
	c.Post(func() { a.reopenTabWithEditor(d, editorImagePreview, false) })
	until(t, tt, func() bool { return d.peekKind() == editorImagePreview })
	if !d.modified() || !strings.HasPrefix(d.edit.Buffer.String(), "<!-- edit -->") {
		t.Fatal("switching SVG between text and image preview lost unsaved buffer")
	}

	// Setting *.svg default to text editor opens second.svg directly in text mode.
	c.Post(func() { a.setEditorAssociation(userScope, "", "*.svg", editorText) })
	until(t, tt, func() bool { return a.effectiveEditorAssociations()["*.svg"] == string(editorText) })
	second := openPreferenceFile(t, a, tt, "second.svg")
	if second.peekKind() != editorText {
		t.Fatalf("second.svg should open in text editor after configuring default, got %q", second.peekKind())
	}
}

func TestEditorAssociationsSettingsUI(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	a, tt, c := preferenceApp(t, root, store)

	c.Post(func() { a.openSettingsAt(editorAssociations) })
	until(t, tt, func() bool { return tt.HasText(loc.EditorAssociationAdd()) })
	click(t, tt, loc.EditorAssociationAdd())
	until(t, tt, func() bool { return tt.HasText(loc.ExcludeApply()) })
	tt.Type("*.md")
	click(t, tt, loc.ExcludeApply())
	until(t, tt, func() bool { return a.effectiveEditorAssociations()["*.md"] == string(editorText) })
	if !tt.HasExactText("*.md") {
		t.Fatalf("added association pattern not displayed: %q", tt.Texts())
	}

	// Remove the association via its row button.
	click(t, tt, loc.EditorAssociationRemove("*.md"))
	until(t, tt, func() bool { return a.effectiveEditorAssociations()["*.md"] == "" })
	if !tt.HasText(loc.EditorAssociationEmpty()) {
		t.Fatalf("expected empty associations hint after removal: %q", tt.Texts())
	}
}

func TestSettingsEditorAssociationExtensionShorthandAndLiveApply(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "README.md", "# Hello MD\n\nBody text")
	write(t, root, "CHANGELOG.md", "# Changelog")
	a, tt, c := preferenceApp(t, root, store)
	until(t, tt, func() bool { return tt.HasExactText("README.md") })

	// Open README.md first in default Text Editor mode.
	readme := openPreferenceFile(t, a, tt, "README.md")
	if readme.peekKind() != editorText {
		t.Fatalf("expected initial README.md in text mode, got %q", readme.peekKind())
	}

	// Open Settings -> Workbench -> Editor -> Editor Associations and configure ".md" shorthand.
	c.Post(func() { a.openSettings() })
	until(t, tt, func() bool { return tt.HasText(loc.Workbench()) })
	click(t, tt, loc.Workbench())
	until(t, tt, func() bool { return tt.HasText(loc.SettingsWorkbenchEditor()) })
	click(t, tt, loc.SettingsWorkbenchEditor())
	until(t, tt, func() bool { return tt.HasText(loc.EditorAssociationAdd()) })
	click(t, tt, loc.EditorAssociationAdd())
	until(t, tt, func() bool { return tt.HasText(loc.ExcludeApply()) })

	tt.Type(".md")
	click(t, tt, loc.EditorAssociationEditor())
	until(t, tt, func() bool { return tt.HasText(loc.EditorMarkdownPreviewName()) })
	click(t, tt, loc.EditorMarkdownPreviewName())
	click(t, tt, loc.ExcludeApply())
	until(t, tt, func() bool { return a.effectiveEditorAssociations()[".md"] == string(editorMarkdownPreview) })

	// Already-open clean README.md tab should immediately reflect the new default,
	// without closing or stealing focus from Settings.
	if !a.prefs.open.Peek() {
		t.Fatal("applying editor association should keep Settings dialog open")
	}
	if readme.peekKind() != editorMarkdownPreview {
		t.Fatalf("already-open clean README.md did not update to Markdown Preview: got %q", readme.peekKind())
	}

	// Inline dropdown on the saved row can change the editor directly.
	click(t, tt, loc.EditorAssociationEditor()+" .md")
	until(t, tt, func() bool { return tt.HasText(loc.EditorTextName()) })
	click(t, tt, loc.EditorTextName())
	until(t, tt, func() bool { return a.effectiveEditorAssociations()[".md"] == string(editorText) })
	if readme.peekKind() != editorText {
		t.Fatalf("inline dropdown change did not update clean README.md back to text: got %q", readme.peekKind())
	}

	// Switch back to Markdown Preview via inline dropdown, close Settings, and open CHANGELOG.md.
	click(t, tt, loc.EditorAssociationEditor()+" .md")
	until(t, tt, func() bool { return tt.HasText(loc.EditorMarkdownPreviewName()) })
	click(t, tt, loc.EditorMarkdownPreviewName())
	until(t, tt, func() bool { return a.effectiveEditorAssociations()[".md"] == string(editorMarkdownPreview) })
	tt.Key(0, ui.KeyEscape)
	until(t, tt, func() bool { return !a.prefs.open.Peek() })

	click(t, tt, "CHANGELOG.md")
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "CHANGELOG.md" })
	if a.current().peekKind() != editorMarkdownPreview {
		t.Fatalf("CHANGELOG.md should open in Markdown Preview with .md shorthand, got %q", a.current().peekKind())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestMarkdownPreviewTabSwitchKeepsCachedImagesWithoutJitter(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "icon.png", previewPNG(t, 128, 128))
	write(t, root, "shot-en.png", previewPNG(t, 600, 320))
	write(t, root, "shot-zh.png", previewPNG(t, 600, 320))
	write(t, root, "README.md", "<p><img src=\"icon.png\" alt=\"Logo\" width=\"128\" height=\"128\"></p>\n\n![English Shot](shot-en.png)\n\n## Quick Start\n")
	write(t, root, "README.zh-CN.md", "<p><img src=\"icon.png\" alt=\"Logo\" width=\"128\" height=\"128\"></p>\n\n![Chinese Shot](shot-zh.png)\n\n## 快速开始\n")

	a, tt, c := preferenceApp(t, root, store)
	c.Post(func() { a.setEditorAssociation(userScope, "", "*.md", editorMarkdownPreview) })
	until(t, tt, func() bool { return a.effectiveEditorAssociations()["*.md"] == string(editorMarkdownPreview) })

	// Open both Markdown files permanently so both tabs exist and load their images once.
	c.Post(func() { a.openFile(filepath.Join(root, "README.md"), 0, 0) })
	until(t, tt, func() bool {
		img, ok := tt.AccessByRole(ui.RoleImage, "English Shot")
		return ok && img.Bounds.H > 200
	})
	c.Post(func() { a.openFile(filepath.Join(root, "README.zh-CN.md"), 0, 0) })
	until(t, tt, func() bool {
		img, ok := tt.AccessByRole(ui.RoleImage, "Chinese Shot")
		return ok && img.Bounds.H > 200
	})
	settledHeading, ok := tt.AccessByRole(ui.RoleHeading, "快速开始")
	if !ok {
		t.Fatal("missing heading 快速开始")
	}

	// Switch to README.md and immediately back to README.zh-CN.md.
	// Cached images must render synchronously on frame 0 without collapsing heading Y.
	c.Post(func() { a.openFile(filepath.Join(root, "README.md"), 0, 0) })
	tt.Frame()
	if img, ok := tt.AccessByRole(ui.RoleImage, "English Shot"); !ok || img.Bounds.H < 200 {
		t.Fatalf("English Shot collapsed on tab switch: ok=%v bounds=%+v", ok, img.Bounds)
	}

	c.Post(func() { a.openFile(filepath.Join(root, "README.zh-CN.md"), 0, 0) })
	tt.Frame()
	frame0Img, ok := tt.AccessByRole(ui.RoleImage, "Chinese Shot")
	if !ok || frame0Img.Bounds.H < 200 {
		t.Fatalf("Chinese Shot collapsed on frame 0 after tab switch: ok=%v bounds=%+v", ok, frame0Img.Bounds)
	}
	frame0Heading, ok := tt.AccessByRole(ui.RoleHeading, "快速开始")
	if !ok {
		t.Fatal("missing heading 快速开始 on frame 0")
	}
	if frame0Heading.Bounds.Y != settledHeading.Bounds.Y {
		t.Fatalf("heading jumped on tab switch: frame0 Y=%v, settled Y=%v", frame0Heading.Bounds.Y, settledHeading.Bounds.Y)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

type testHexEditorPane struct{}

func (testHexEditorPane) ID() editorID { return "test.hexEditor" }

func (testHexEditorPane) Mount(a *app, g *editorGroup, d *document) {
	a.breadcrumbs(g, documentView{doc: d, kind: "test.hexEditor", rendered: true})
	raw, _ := d.custom.([]byte)
	ui.Column().Style(fill, s.Height(0), s.Padding(16)).Children(func() {
		ui.Text("HEX:" + strings.ToUpper(hex.EncodeToString(raw)))
	})
	if a.tabs.active.Peek() == g {
		g.body.Focus()
	}
}

func (testHexEditorPane) RenderActions(_ *app, _ *editorGroup, _ *document, _ func(float32) bool) {}

func (testHexEditorPane) RenderStatus(_ *app, _ *document) {
	ui.Box().Style(flex)
	ui.Text("Hex Viewer")
}

func (testHexEditorPane) Focus(g *editorGroup, _ *document) { g.body.Focus() }

func (testHexEditorPane) Clone(_ *app, source *document) *document {
	view := *source
	view.preview = ui.NewSignal(false)
	view.pinned = ui.NewSignal(false)
	view.editorKind = ui.NewSignal(editorID("test.hexEditor"))
	return &view
}

func (testHexEditorPane) AllowSplit(_ *document) bool { return true }

// TestCustomInjectedBinaryEditor proves a brand-new non-text editor can be
// registered purely through registerCustomFileEditor without modifying
// workbench.go or documents.go.
func TestCustomInjectedBinaryEditor(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "sample.hexbin", "\xde\xad\xbe\xef\x00\x42")

	registerHex := func(a *app) {
		a.registerCustomFileEditor(testHexEditorPane{}, fileEditorSpec{
			ID:       "test.hexEditor",
			Label:    func() string { return "Hex Editor" },
			Detail:   func() string { return "Plugin" },
			Priority: editorPriorityDefault,
			Matches: func(path string) bool {
				return strings.EqualFold(filepath.Ext(path), ".hexbin")
			},
			Load: func(_ context.Context, _ *app, req fileLoadRequest) (*document, error) {
				raw, err := os.ReadFile(req.path)
				if err != nil {
					return nil, err
				}
				return &document{
					path:       req.path,
					custom:     raw,
					editorKind: ui.NewSignal(editorID("test.hexEditor")),
				}, nil
			},
		})
	}

	a, tt, c := preferenceApp(t, root, store)
	registerHex(a)
	until(t, tt, func() bool { return tt.HasExactText("sample.hexbin") })

	// 1. Default open resolves to injected Hex Editor via registry rules and renders custom payload + status.
	c.Post(func() { a.openFile(filepath.Join(root, "sample.hexbin"), 0, 0) })
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == "test.hexEditor" })
	if !tt.HasText("HEX:DEADBEEF0042") || !tt.HasText("Hex Viewer") {
		t.Fatalf("custom injected editor did not mount or render status: %q", tt.Texts())
	}

	// 2. Reopen Editor With lists the custom editor and allows switching to Text Editor (binary notice) and back.
	c.Post(func() { a.pickEditorForTab(a.current()) })
	until(t, tt, func() bool { return tt.HasText("Hex Editor") && tt.HasText(loc.EditorTextName()) })
	click(t, tt, loc.EditorTextName())
	until(t, tt, func() bool { return a.current().peekKind() == editorBinaryNotice })
	click(t, tt, loc.EditorOpenAnyway())
	until(t, tt, func() bool { return tt.HasText("Hex Editor") })
	click(t, tt, "Hex Editor")
	until(t, tt, func() bool { return a.current().peekKind() == "test.hexEditor" && tt.HasText("HEX:DEADBEEF0042") })

	// 3. Session save and restore works automatically through the registry's Load hook.
	snap := a.captureSession(false)
	if snap == nil {
		t.Fatal("captureSession returned nil")
	}
	if err := snap.write(store); err != nil {
		t.Fatal(err)
	}
	a2, tt2, c2 := preferenceApp(t, root, store)
	registerHex(a2)
	a2.session.busy = ui.NewSignal(false)
	c2.Post(func() { a2.resumeSession("") })
	until(t, tt2, func() bool { return a2.current() != nil && a2.current().peekKind() == "test.hexEditor" })
	if !tt2.HasText("HEX:DEADBEEF0042") {
		t.Fatalf("restored custom editor missing rendered content: %q", tt2.Texts())
	}
}

func TestSessionRestoresEditorIDAndLegacyRendered(t *testing.T) {
	root := t.TempDir()
	store := settings.Store{Dir: t.TempDir()}
	write(t, root, "guide.md", "# Title")
	write(t, root, "icon.svg", `<svg width="10" height="10"><rect width="10" height="10"/></svg>`)
	write(t, root, "pic.png", previewPNG(t, 16, 16))
	a, tt, c := preferenceApp(t, root, store)

	c.Post(func() { a.openFile(filepath.Join(root, "guide.md"), 0, 0) })
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "guide.md" })
	md := a.current()
	c.Post(func() { a.reopenTabWithEditor(md, editorMarkdownPreview, false) })
	until(t, tt, func() bool { return md.peekKind() == editorMarkdownPreview })

	c.Post(func() { a.openFile(filepath.Join(root, "icon.svg"), 0, 0) })
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "icon.svg" })
	svg := a.current()
	c.Post(func() { a.reopenTabWithEditor(svg, editorText, false) })
	until(t, tt, func() bool { return svg.peekKind() == editorText })

	c.Post(func() { a.openFile(filepath.Join(root, "pic.png"), 0, 0) })
	until(t, tt, func() bool { return a.current() != nil && a.current().title() == "pic.png" })

	snap := a.captureSession(false)
	if snap == nil {
		t.Fatal("captureSession returned nil")
	}
	if err := snap.write(store); err != nil {
		t.Fatal(err)
	}

	// Restore in a fresh app instance and verify all 3 editor modes round-trip.
	a2, tt2, c2 := preferenceApp(t, root, store)
	a2.session.busy = ui.NewSignal(false)
	c2.Post(func() { a2.resumeSession("") })
	until(t, tt2, func() bool { return len(a2.tabs.Peek()) == 3 })
	kinds := map[string]editorID{}
	for _, d := range a2.tabs.Peek() {
		kinds[filepath.Base(d.path)] = d.peekKind()
	}
	if kinds["guide.md"] != editorMarkdownPreview || kinds["icon.svg"] != editorText || kinds["pic.png"] != editorImagePreview {
		t.Fatalf("session did not restore editor IDs accurately: %+v", kinds)
	}

	// Also verify a legacy session snapshot (Rendered: true, empty EditorID) restores cleanly.
	legacy := &workspaceSession{
		Version: 1,
		Root:    a.root.Peek(),
		Files:   []sessionFile{{Path: filepath.Join(a.root.Peek(), "guide.md"), Encoding: textfile.UTF8}},
		Layout: &sessionLayout{
			Active: true,
			Tabs:   []sessionTab{{File: 0, Rendered: true}},
		},
	}
	if err := os.Remove(sessionPath(store, a.root.Peek())); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := legacy.write(store); err != nil {
		t.Fatal(err)
	}
	a3, tt3, c3 := preferenceApp(t, root, store)
	a3.session.busy = ui.NewSignal(false)
	c3.Post(func() { a3.resumeSession("") })
	until(t, tt3, func() bool { return a3.current() != nil })
	if a3.current().peekKind() != editorMarkdownPreview {
		t.Fatalf("legacy Rendered:true session restored as %q, want %q", a3.current().peekKind(), editorMarkdownPreview)
	}
}
