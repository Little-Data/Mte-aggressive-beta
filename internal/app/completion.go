package app

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mte/internal/loc"
	"mte/internal/lsp"
	"mte/internal/settings"
)

// The editor owns filtering, keyboard navigation, and insertion at each
// caret. Only mounted text views need providers. In particular, a change of
// language or settings must invalidate the menu already open in each split.
func (a *app) bindEditingAssist(d *document) {
	c := ui.Current()
	st := d.edit
	st.HoverDelay = editorHoverDefaultDelay
	st.RenderHover = func(panel ui.Element, h *editor.HoverCard) {
		a.renderEditorHover(d, panel, h)
	}
	st.RenderCompletions = func(panel ui.Element, menu *editor.CompletionMenu) {
		// The native list keeps filtering while typing without requesting a
		// new list. A fully typed word must leave Enter free for a newline.
		items := menu.Items()
		if len(items) > 0 && items[0].Snippet == nil && items[0].Label == menu.Prefix() {
			menu.Close()
			return
		}
		a.renderEditorCompletions(panel, menu, !a.isSettingsDocument(d))
	}
	type options struct {
		words, keywords, snippets, symbols bool
		lspComp, lspDef, lspHover, hover   bool
		lspMenu                            bool
		pluginMenu                         bool
		gitBlame                           bool
		pluginRev                          int
		language                           *editor.Language
		user, workspace                    string
	}
	ui.Watch(func() options {
		p := a.prefs
		on := func(key string) bool { return p.get(key, workspaceScope) == "true" }
		a.lsp.revision.Get()
		pluginRev := 0
		if a.plugins != nil {
			pluginRev = a.plugins.revision.Get()
		}
		lspOn, hoverOn := on(lspEnabled), on(lspHoverEnabled)
		var lspComp, lspDef, lspHover, lspMenu bool
		if lspOn {
			for _, t := range a.lsp.readyServersFor(d) {
				if t.server.caps.Completion {
					lspComp = true
				}
				if t.server.caps.Definition {
					lspDef = true
				}
				if hoverOn && t.server.caps.Hover {
					lspHover = true
				}
				if t.server.caps.Definition || t.server.caps.TypeDefinition || t.server.caps.References ||
					t.server.caps.Rename || t.server.caps.Formatting || t.server.caps.RangeFormatting {
					lspMenu = true
				}
			}
		}
		if !lspMenu && !st.ReadOnly {
			if langID := lspLanguageID(d.language.Get(), d.path); langID != "" {
				userCmds, _ := settings.ParseFormatCommands(p.layers[userScope].Get()[settings.FormatCommands])
				wsCmds, _ := settings.ParseFormatCommands(p.layers[workspaceScope].Get()[settings.FormatCommands])
				merged := settings.MergeFormatConfigs(
					settings.FormatConfig{Commands: userCmds},
					settings.FormatConfig{Commands: wsCmds},
				)
				if cmd, ok := lookupFormatCommand(merged.Commands, langID); ok {
					if !strings.EqualFold(strings.TrimSpace(cmd), "off") {
						lspMenu = true
					}
				} else if a.plugins != nil {
					for _, pf := range a.plugins.formatterSnapshot() {
						if slices.Contains(pf.languages, langID) {
							lspMenu = true
							break
						}
					}
				}
			}
		}
		return options{
			words: on(wordSuggestions), keywords: on(keywordSuggestions),
			snippets: on(snippetSuggestions), symbols: on(sameNameEnabled),
			lspComp: lspComp, lspDef: lspDef, lspHover: lspHover, hover: hoverOn,
			lspMenu:    lspMenu,
			pluginMenu: a.hasPluginMenus("editor"),
			gitBlame:   on(gitBlameEnabled),
			pluginRev:  pluginRev,
			language:   d.language.Get(),
			user:       p.layers[userScope].Get()[snippetTemplates], workspace: p.layers[workspaceScope].Get()[snippetTemplates],
		}
	}, func(o, _ options) {
		st.OnDefinition, st.LinkAt, st.OnCompletion, st.OnHover = nil, nil, nil, nil
		st.NoPointerHover = !o.hover
		if d.gitEdit == nil || !d.gitEdit.lineMarkers {
			if o.lspMenu || o.pluginMenu {
				st.ContextMenu = func(menu *ui.Menu) {
					added := false
					if o.lspMenu {
						added = a.appendLSPEditorMenu(menu, d)
					}
					a.appendPluginMenus(menu, "editor", d.path, added)
				}
			} else {
				st.ContextMenu = nil
			}
		}
		if o.lspHover || o.gitBlame || o.hover {
			st.OnHover = func(req editor.HoverRequest) {
				hc := d.ensureHoverController()
				hc.cancelRearm()
				if hc.mounted {
					hc.rev.Set(hc.rev.Peek() + 1)
				}
				if o.gitBlame && a.showBlameHover(d, req) {
					return
				}
				if a.showSettingsHover(d, req) {
					return
				}
				if a.showEditorImageHover(c, d, req) {
					return
				}
				if o.lspHover {
					a.requestLSPHover(d, req)
					return
				}
				a.showEditorLinkHover(d, req)
			}
		}
		if isMarkdownLanguage(o.language) {
			st.LinkAt = func(offset int) (int, int, bool) {
				start, end, _, ok := markdownLinkAt(d.buffer.Snapshot(), offset)
				return start, end, ok
			}
			st.OnDefinition = func(offset int) {
				if _, _, dest, ok := markdownLinkAt(d.buffer.Snapshot(), offset); ok {
					a.openMarkdownEditorLink(d, dest)
					return
				}
				if o.lspDef || o.symbols {
					a.goToLSPDefinition(d, offset, o.symbols)
				}
			}
		} else if o.lspDef || o.symbols {
			st.LinkAt = func(offset int) (int, int, bool) {
				snap := d.buffer.Snapshot()
				if start, end, _, ok := urlLinkAt(snap, offset); ok {
					return start, end, true
				}
				if offset < 0 || offset >= snap.Len() {
					return 0, 0, false
				}
				line := snap.LineOf(offset)
				lineStart := snap.LineStart(line)
				s, e := identifierSpanAtOffset(snap.Line(line), offset-lineStart)
				if e > s {
					return lineStart + s, lineStart + e, true
				}
				return 0, 0, false
			}
			st.OnDefinition = func(offset int) {
				if _, _, dest, ok := urlLinkAt(d.buffer.Snapshot(), offset); ok {
					ui.Current().OpenURL(dest)
					return
				}
				a.goToLSPDefinition(d, offset, o.symbols)
			}
		} else {
			st.LinkAt = func(offset int) (int, int, bool) {
				start, end, _, ok := urlLinkAt(d.buffer.Snapshot(), offset)
				return start, end, ok
			}
			st.OnDefinition = func(offset int) {
				if _, _, dest, ok := urlLinkAt(d.buffer.Snapshot(), offset); ok {
					ui.Current().OpenURL(dest)
				}
			}
		}
		isSettings := a.isSettingsDocument(d)
		if isSettings || o.lspComp || o.words || o.keywords || o.snippets {
			var templates []snippetTemplate
			if o.snippets {
				var pluginSnips []snippetTemplate
				if a.plugins != nil {
					pluginSnips = a.plugins.snippetSnapshot()
				}
				templates = a.prefs.snippetsForWithPlugins(o.language, pluginSnips)
			}
			var extraKeywords []string
			if o.keywords && o.language != nil && a.plugins != nil {
				extraKeywords = a.plugins.keywordsFor(o.language.Name)
			}
			// While replacing a selection (in particular a snippet field),
			// don't steal Tab for an automatic suggestion. An explicit
			// request still works. Cursor movement ends the replacement.
			replacing, typed := -1, -1
			ui.Watch(st.Selection, func(sel, _ editor.Selection) {
				if !sel.Empty() {
					replacing = sel.Start()
				} else if sel.Head != typed {
					replacing = -1
				}
				typed = -1
			})
			st.OnCompletion = func(req editor.CompletionRequest) {
				if !req.Explicit && req.Offset-len(req.Prefix) == replacing {
					typed = req.Offset
					return
				}
				if at, items, handled := a.settingsCompletions(d, req); handled {
					st.ShowCompletions(at, items)
					return
				}
				var local []editor.Completion
				if o.words || o.keywords || o.snippets {
					local = completionItemsWithKeywords(d, req, o.words, o.keywords, templates, extraKeywords)
				}
				if o.lspComp {
					a.requestLSPCompletion(d, req, local)
					return
				}
				st.ShowCompletions(req.Offset-len(req.Prefix), local)
			}
		}
		st.ShowCompletions(-1, nil)
	})
	lastVersion := d.edit.Buffer.Version()
	ui.Watch(d.edit.Version, func(v, _ uint64) {
		if v == lastVersion {
			return
		}
		lastVersion = v
		a.lsp.notifyBufferChanged(a, d)
		a.maybeAutoTriggerSignatureHelp(d)
		a.maybeAutoTriggerSettingsCompletion(d)
	})
	a.watchSettingsDiagnostics(d)
	a.watchSearchHighlights(d)

	// VS Code-aligned LSP editor decorations: Document Highlights on caret rest,
	// Inlay Hints on visible viewport / edits, and Semantic Tokens on edits.
	var stopHighlight, stopInlay, stopSemantic func()
	ui.OnCleanup(func() {
		if stopHighlight != nil {
			stopHighlight()
		}
		if stopInlay != nil {
			stopInlay()
		}
		if stopSemantic != nil {
			stopSemantic()
		}
	})

	type highlightKey struct {
		rev    int
		ver    uint64
		cursor editor.Pos
	}
	ui.Watch(func() highlightKey {
		return highlightKey{
			rev:    a.lsp.revision.Get(),
			ver:    d.edit.Version(),
			cursor: d.edit.CursorPos(),
		}
	}, func(_, _ highlightKey) {
		if stopHighlight != nil {
			stopHighlight()
			stopHighlight = nil
		}
		if _, srv, _ := a.lsp.readyServerWithCap(d, func(cap lsp.ServerCapabilities) bool { return cap.DocumentHighlight }); srv == nil {
			a.clearLSPDocumentHighlights(d)
			return
		}
		stopHighlight = c.After(lspHighlightDebounce, func() {
			stopHighlight = nil
			a.requestLSPDocumentHighlights(d)
		})
	})

	type inlayKey struct {
		rev     int
		ver     uint64
		enabled string
		first   int
		last    int
	}
	ui.Watch(func() inlayKey {
		first, last := d.edit.VisibleLines()
		return inlayKey{
			rev:     a.lsp.revision.Get(),
			ver:     d.edit.Version(),
			enabled: a.prefs.get(lspInlayHintsEnabled, workspaceScope),
			first:   first / 20,
			last:    last / 20,
		}
	}, func(k, _ inlayKey) {
		if stopInlay != nil {
			stopInlay()
			stopInlay = nil
		}
		if k.enabled == "false" {
			d.setLSPInlays(nil)
			return
		}
		if _, srv, _ := a.lsp.readyServerWithCap(d, func(cap lsp.ServerCapabilities) bool { return cap.InlayHint }); srv == nil {
			d.setLSPInlays(nil)
			return
		}
		stopInlay = c.After(lspInlayDebounce, func() {
			stopInlay = nil
			a.requestLSPInlayHints(d)
		})
	})

	type semanticKey struct {
		rev int
		ver uint64
	}
	ui.Watch(func() semanticKey {
		return semanticKey{
			rev: a.lsp.revision.Get(),
			ver: d.edit.Version(),
		}
	}, func(_, _ semanticKey) {
		if stopSemantic != nil {
			stopSemantic()
			stopSemantic = nil
		}
		if _, srv, _ := a.lsp.readyServerWithCap(d, func(cap lsp.ServerCapabilities) bool { return cap.SemanticTokensFull }); srv == nil {
			return
		}
		stopSemantic = c.After(lspSemanticDebounce, func() {
			stopSemantic = nil
			a.requestLSPSemanticTokens(d)
		})
	})
}

func isIdentifierRune(r rune, lang *editor.Language) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) ||
		lang != nil && strings.ContainsRune(lang.WordChars, r)
}

const (
	completionRadius = 64 << 10
	maxWordBytes     = 128
	maxSuggestions   = 128
)

func completionItems(d *document, req editor.CompletionRequest, words, keywords bool, templates []snippetTemplate) []editor.Completion {
	return completionItemsWithKeywords(d, req, words, keywords, templates, nil)
}

func completionItemsWithKeywords(d *document, req editor.CompletionRequest, words, keywords bool, templates []snippetTemplate, extraKeywords []string) []editor.Completion {
	prefix := req.Prefix
	if len(prefix) > maxWordBytes || !req.Explicit && utf8.RuneCountInString(prefix) < 2 {
		return nil
	}
	buf := d.edit.Buffer
	src, lang := buf.Snapshot(), buf.Language()
	if req.Version != src.Version() || req.Offset < len(prefix) || req.Offset > src.Len() {
		return nil
	}
	// MyGo replaces only the prefix, so don't offer to duplicate the
	// remainder of a word in the middle of an identifier.
	if req.Offset < src.Len() {
		next, _ := utf8.DecodeRuneInString(src.Slice(req.Offset, min(src.Len(), req.Offset+utf8.UTFMax)))
		if isIdentifierRune(next, lang) {
			return nil
		}
	}
	var items []editor.Completion
	seen := make(map[string]bool)
	match := func(label string) bool {
		return len(items) < maxSuggestions && len(label) >= len(prefix) &&
			strings.EqualFold(label[:len(prefix)], prefix) && !seen[label]
	}
	for _, tmpl := range templates {
		if match(tmpl.Prefix) {
			if sn := tmpl.expand(d, src, req.Offset); sn != nil {
				items = append(items, editor.Completion{Label: tmpl.Prefix, Kind: editor.CompletionSnippet,
					Detail: loc.Snippet(), Snippet: sn, Documentation: sn.Text()})
				seen[tmpl.Prefix] = true
			}
		}
	}
	if keywords {
		detail := loc.CompletionKeyword()
		for _, word := range languageKeywordsWithExtra(lang, extraKeywords) {
			if word != prefix && match(word) {
				items = append(items, editor.Completion{Label: word, Kind: editor.CompletionKeyword, Detail: detail})
				seen[word] = true
			}
		}
	}
	if words && len(items) < maxSuggestions {
		detail := loc.CompletionWord()
		nearbyWords(src, req.Offset, lang, func(word string) bool {
			if word != prefix && match(word) {
				// A tiny candidate must not retain a large rope chunk.
				word = strings.Clone(word)
				items = append(items, editor.Completion{Label: word, Detail: detail})
				seen[word] = true
			}
			return len(items) < maxSuggestions
		})
	}
	return items
}

// Scan only text near the caret on a new request, with no persistent index
// or per-keystroke copy of the whole buffer. Skip tokens cut by either edge.
func nearbyWords(src editor.Snapshot, pos int, lang *editor.Language, visit func(string) bool) {
	start, end := max(0, pos-completionRadius), min(src.Len(), pos+completionRadius)
	text := src.Slice(start, end)
	first := -1
	emit := func(i int) bool {
		if first < 0 || first == 0 && start > 0 || i-first > maxWordBytes ||
			start+first <= pos && pos <= start+i {
			return true
		}
		word := text[first:i]
		r, size := utf8.DecodeRuneInString(word)
		if size == len(word) || unicode.IsDigit(r) {
			return true
		}
		return visit(word)
	}
	for i, r := range text {
		if isIdentifierRune(r, lang) {
			if first < 0 {
				first = i
			}
		} else if first >= 0 {
			if !emit(i) {
				return
			}
			first = -1
		}
	}
	if end == src.Len() {
		emit(len(text))
	}
}
