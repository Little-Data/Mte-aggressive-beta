package app

import (
	"context"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"mte/internal/loc"
)

const maxMarkdownPreviewBytes = 16 << 20

func isMarkdown(path string) bool {
	ext := filepath.Ext(path)
	return strings.EqualFold(ext, ".md") || strings.EqualFold(ext, ".markdown")
}

func (d *document) showingPreview() bool {
	if d == nil {
		return false
	}
	return isPreviewEditorKind(d.kind())
}

// Switch the page and its controls together without replacing the tab or
// losing the source editor's undo history, cursor and scroll position.
type documentView struct {
	doc      *document
	kind     editorID
	rendered bool
	merge    *mergeEditor
}

func (a *app) currentView() documentView {
	return a.tabs.active.Get().currentView()
}

func (g *editorGroup) currentView() documentView {
	d := g.current()
	if d == nil {
		return documentView{}
	}
	k := d.kind()
	v := documentView{
		doc:      d,
		kind:     k,
		rendered: isPreviewEditorKind(k),
	}
	if k == editorMerge && d.merge != nil {
		v.merge = d.merge.Get()
	}
	return v
}

func (a *app) previewPage(d *document) {
	if d == nil {
		return
	}
	if d.image != nil || isSVG(d.path) {
		a.imagePreviewPage(d)
		return
	}
	a.markdownPreviewPage(d)
}

func (a *app) markdownPreviewPage(d *document) {
	if d.edit == nil {
		return
	}
	if d.edit.Buffer.Len() > maxMarkdownPreviewBytes {
		ui.Column().Style(fill, s.Height(0), s.Padding(24), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
			hint(loc.FilesPreviewTooLarge())
		})
		return
	}

	c := ui.Current()
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	previewRoot := a.root.Peek()
	if previewRoot == "" && d.path != "" {
		previewRoot = filepath.Dir(d.path)
	}
	remoteBlocked := ui.NewSignal(false)
	var mdView *markdown.ViewElement
	onLink := func(dest string) { a.openMarkdownLink(c, d, &mdView, dest) }
	handleLink := func(dest string) bool {
		onLink(dest)
		return true
	}
	ext := parser.Default | parser.ExtDollarMath | parser.ExtFrontmatter
	type previewState struct {
		palette *themePalette
		trusted bool
	}
	ui.Column().Label(loc.FilesMarkdownPreview()).Style(fill, s.Height(0), s.Overflow(s.Scroll)).Children(func() {
		ui.Show(func() bool {
			return !a.isWorkspaceTrustedReactive(previewRoot) && remoteBlocked.Get()
		}, func() {
			ui.Row().Style(fixedRow, s.Width(s.Fill), s.Padding(8, 18, 8, 28), s.Gap(10),
				a.bg(tpPanelBG), s.BorderWidth(0, 0, 1, 0), a.border(tpLine)).Children(func() {
				icon(lockIcon, 14).Style(s.TextColor(func() s.Color { return a.theme.sig.Get().amber }))
				ui.Text(loc.WorkspaceTrustBannerMarkdown()).Style(flex, s.FontSize(12), s.TextColor(ink))
				ui.ButtonBase().Label(loc.WorkspaceTrustEnableAction()).KeepFocus().
					Style(fixedRow, s.Height(24), s.PaddingX(10), s.Radius(4), s.FontSize(12),
						s.Background(blue), s.TextColor(s.Palette.AccentText), s.Hover(s.Background(s.Palette.AccentHover))).
					OnClick(func() { a.promptWorkspaceTrust(previewRoot) }).
					Children(func() {
						ui.Text(loc.WorkspaceTrustEnableAction()).Style(single)
					})
			})
		})
		ui.DynamicOn(func() previewState {
			return previewState{
				palette: a.currentPalette(),
				trusted: a.isWorkspaceTrustedReactive(previewRoot),
			}
		}, func(st previewState) {
			cache := newMarkdownImageCache(ctx, a.root.Peek(), filepath.Dir(d.path))
			cache.shared = a.mdImages
			if a.markdownClient != nil {
				cache.client = a.markdownClient
			}
			cache.allowRemote = st.trusted
			if !st.trusted {
				cache.onRemoteBlocked = func() {
					c.Post(func() { remoteBlocked.Set(true) })
				}
			}
			mdTheme := &markdown.Theme{FontSize: 15, Link: st.palette.link, Strong: st.palette.bright, CodeColors: hoverMarkdownCodeColorsFor(st.palette.codeTheme)}
			opts := &markdown.Options{
				Theme:      mdTheme,
				Extensions: ext,
				LoadImage:  cache.load,
				OnLink:     handleLink,
				OnTask:     func(line int, checked bool) { toggleMarkdownTask(d, line, checked) },
			}
			// README headers and docs often use HTML for badges, sized logos, tables,
			// and <details>. Render them as native widgets without executing scripts.
			inner := &markdown.Options{
				Theme:          mdTheme,
				Extensions:     ext,
				LoadImage:      cache.load,
				OnLink:         handleLink,
				ShareSelection: true,
			}
			cache.seedMarkdownOptions(opts)
			cache.seedMarkdownOptions(inner)
			renderer := &markdownHTMLRenderer{app: a, cache: cache, inner: inner, onLink: onLink}
			opts.HTML = renderer.renderFragment
			opts.Block = renderer.renderBlock
			mdView = markdown.View(func() string {
				d.contentVersion()
				return d.edit.Buffer.String()
			}, opts)
			mdView.Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(18, 28, 40, 28))
		})
	})
}

// A document can load local workspace images (without symlink traversal) as
// well as remote HTTP/HTTPS and inline data-URI images.
func markdownImages(ctx context.Context, root, dir string) func(string) (ui.ImageSource, error) {
	cache := newMarkdownImageCache(ctx, root, dir)
	return func(dest string) (ui.ImageSource, error) { return cache.load(ctx, dest) }
}
