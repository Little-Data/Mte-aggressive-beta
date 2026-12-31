package languages

import (
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui/editor"
)

type foldKind uint8

const (
	foldNone foldKind = iota
	foldMarkdown
	foldOrg
	foldAsciiDoc
	foldTypst
	foldRST
	foldWikitext
	foldLaTeX
	foldTOML
	foldINI
)

// maxFoldScanLines bounds eager structural fold scanning so huge files never
// stall the UI thread while maintaining full accuracy for normal documents.
const maxFoldScanLines = 100_000

func foldKindForLimn(name string) foldKind {
	switch name {
	case "md", "mdx":
		return foldMarkdown
	case "org":
		return foldOrg
	case "asciidoc":
		return foldAsciiDoc
	case "typst":
		return foldTypst
	case "rst":
		return foldRST
	case "wikitext":
		return foldWikitext
	case "tex":
		return foldLaTeX
	case "toml":
		return foldTOML
	case "ini":
		return foldINI
	default:
		return foldNone
	}
}

// foldingLimnHighlighter wraps limnHighlighter to implement editor.Folder and
// editor.ScopeHeaderer for heading- and section-based languages (Markdown, MDX,
// Org, AsciiDoc, Typst, reStructuredText, Wikitext, LaTeX, TOML, INI) where
// MyGo's default bracket and indentation rules cannot detect hierarchical
// document sections.
type foldingLimnHighlighter struct {
	*limnHighlighter
	kind         foldKind
	computed     bool
	version      uint64
	foldEnds     []int
	scopes       []headingScope
	scopeParents []int
}

type headingScope struct {
	line int // title line shown in sticky scroll
	end  int // inclusive last line covered by this heading/section
}

var (
	_ editor.Folder        = (*foldingLimnHighlighter)(nil)
	_ editor.ScopeHeaderer = (*foldingLimnHighlighter)(nil)
)

func (h *foldingLimnHighlighter) Edit(old, new editor.Snapshot, changes []editor.Change) {
	h.limnHighlighter.Edit(old, new, changes)
	h.computed = false
}

func (h *foldingLimnHighlighter) ensureComputed() bool {
	n := h.text.LineCount()
	if n == 0 || n > maxFoldScanLines || len(h.restarts) > 0 {
		return false
	}
	if !h.computed || h.version != h.text.Version() || len(h.foldEnds) != n {
		if cap(h.foldEnds) >= n {
			h.foldEnds = h.foldEnds[:n]
			clear(h.foldEnds)
		} else {
			h.foldEnds = make([]int, n)
		}
		h.scopes = h.scopes[:0]
		computeFoldEnds(h.kind, h.text, h.foldEnds, &h.scopes)
		buildScopeParents(&h.scopes, &h.scopeParents)
		h.version = h.text.Version()
		h.computed = true
	}
	return true
}

func (h *foldingLimnHighlighter) FoldEnd(line int) (int, bool) {
	n := h.text.LineCount()
	if line < 0 || line >= n-1 || !h.ensureComputed() {
		return 0, false
	}
	end := h.foldEnds[line]
	return end, end > line
}

// ScopeHeaders returns the heading or section lines enclosing line, innermost
// first, for sticky scroll.
func (h *foldingLimnHighlighter) ScopeHeaders(line int) []int {
	if line <= 0 || line >= h.text.LineCount() || !h.ensureComputed() || len(h.scopes) == 0 {
		return nil
	}
	hi, _ := slices.BinarySearchFunc(h.scopes, line, func(s headingScope, target int) int {
		return s.line - target
	})
	cur := hi - 1
	for cur >= 0 && h.scopes[cur].end < line {
		cur = h.scopeParents[cur]
	}
	if cur < 0 {
		return nil
	}
	var headers []int
	for cur >= 0 {
		headers = append(headers, h.scopes[cur].line)
		cur = h.scopeParents[cur]
	}
	return headers
}

func buildScopeParents(scopes *[]headingScope, parents *[]int) {
	s := *scopes
	if len(s) == 0 {
		*parents = (*parents)[:0]
		return
	}
	slices.SortFunc(s, func(a, b headingScope) int {
		if a.line != b.line {
			return a.line - b.line
		}
		return b.end - a.end
	})
	w := 0
	for _, sc := range s {
		if w > 0 && s[w-1].line == sc.line {
			if sc.end > s[w-1].end {
				s[w-1].end = sc.end
			}
			continue
		}
		s[w] = sc
		w++
	}
	s = s[:w]
	*scopes = s

	if cap(*parents) >= len(s) {
		*parents = (*parents)[:len(s)]
	} else {
		*parents = make([]int, len(s))
	}
	p := *parents
	var stack []int
	for i, sc := range s {
		for len(stack) > 0 && s[stack[len(stack)-1]].end < sc.line {
			stack = stack[:len(stack)-1]
		}
		if len(stack) > 0 {
			p[i] = stack[len(stack)-1]
		} else {
			p[i] = -1
		}
		stack = append(stack, i)
	}
}

func computeFoldEnds(kind foldKind, snap editor.Snapshot, ends []int, scopes *[]headingScope) {
	switch kind {
	case foldMarkdown:
		computeMarkdownFolds(snap, ends, scopes)
	case foldOrg:
		computeOrgFolds(snap, ends, scopes)
	case foldAsciiDoc:
		computeAsciiDocFolds(snap, ends, scopes)
	case foldTypst:
		computeTypstFolds(snap, ends, scopes)
	case foldRST:
		computeRSTFolds(snap, ends, scopes)
	case foldWikitext:
		computeWikitextFolds(snap, ends, scopes)
	case foldLaTeX:
		computeLaTeXFolds(snap, ends, scopes)
	case foldTOML:
		computeTOMLFolds(snap, ends, scopes)
	case foldINI:
		computeINIFolds(snap, ends, scopes)
	}
}

type headingFrame struct {
	line        int
	headerEnd   int
	level       int
	titleOffset int // offset from line to display title (e.g. +1 for RST overline headings)
}

func setFold(ends []int, start, end int) {
	if start >= 0 && end > start && end < len(ends) && end > ends[start] {
		ends[start] = end
	}
}

func recordScope(scopes *[]headingScope, line, end, n int) {
	if scopes == nil || line < 0 || end <= line {
		return
	}
	if end >= n {
		end = n - 1
	}
	if end > line {
		*scopes = append(*scopes, headingScope{line: line, end: end})
	}
}

func closeHeadings(stack *[]headingFrame, minLevel, end, stickyEnd int, ends []int, scopes *[]headingScope) {
	s := *stack
	for len(s) > 0 && s[len(s)-1].level >= minLevel {
		top := s[len(s)-1]
		s = s[:len(s)-1]
		if end > top.headerEnd {
			setFold(ends, top.line, end)
		}
		recordScope(scopes, top.line+top.titleOffset, stickyEnd, len(ends))
	}
	*stack = s
}

func isBlankLine(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' && s[i] != '\r' {
			return false
		}
	}
	return true
}

func leadingIndent(s string) int {
	w := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			w++
		case '\t':
			w += 4 - (w % 4)
		default:
			return w
		}
	}
	return w
}

// fillIndentFolds fills indentation-based folds for lines not already folded
// by structural rules, never crossing lines marked in boundary. Lines marked in
// skip stay part of any open outer indent fold without altering stack depth
// (e.g. interior lines of an indented fenced code block inside a list item).
// If listOnly is true, zero-indented lines start an indent fold only when they
// begin a list item (so prose paragraphs do not accidentally fold indented code blocks).
func fillIndentFolds(snap editor.Snapshot, ends []int, boundary, skip []bool, listOnly bool) {
	n := len(ends)
	type indentFrame struct {
		line   int
		indent int
		allow  bool
	}
	var stack []indentFrame
	lastNonBlank := -1

	flush := func(end int) {
		for _, f := range stack {
			if f.allow && ends[f.line] == 0 {
				setFold(ends, f.line, end)
			}
		}
		stack = stack[:0]
	}

	for i := range n {
		if boundary[i] {
			flush(lastNonBlank)
			lastNonBlank = -1
			continue
		}
		s := snap.Line(i)
		if isBlankLine(s) {
			continue
		}
		if skip != nil && skip[i] {
			lastNonBlank = i
			continue
		}
		in := leadingIndent(s)
		for len(stack) > 0 && stack[len(stack)-1].indent >= in {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.allow && ends[top.line] == 0 {
				setFold(ends, top.line, lastNonBlank)
			}
		}
		allow := !listOnly || in > 0 || isListItemLine(s)
		stack = append(stack, indentFrame{line: i, indent: in, allow: allow})
		lastNonBlank = i
	}
	flush(lastNonBlank)
}

func isListItemLine(s string) bool {
	t := strings.TrimLeft(s, " \t")
	if len(t) < 2 {
		return false
	}
	if (t[0] == '-' || t[0] == '*' || t[0] == '+') && (t[1] == ' ' || t[1] == '\t') {
		return true
	}
	if t[0] >= '0' && t[0] <= '9' {
		i := 0
		for i < len(t) && i < 9 && t[i] >= '0' && t[i] <= '9' {
			i++
		}
		return i < len(t)-1 && (t[i] == '.' || t[i] == ')') && (t[i+1] == ' ' || t[i+1] == '\t')
	}
	return false
}

// --- Markdown & MDX ---

func parseMarkdownATX(s string) int {
	spaces := 0
	for spaces < len(s) && spaces < 4 && s[spaces] == ' ' {
		spaces++
	}
	if spaces >= 4 || spaces >= len(s) || s[spaces] != '#' {
		return 0
	}
	j := spaces
	for j < len(s) && j-spaces < 7 && s[j] == '#' {
		j++
	}
	level := j - spaces
	if level < 1 || level > 6 {
		return 0
	}
	if j < len(s) && s[j] != ' ' && s[j] != '\t' && s[j] != '\r' {
		return 0
	}
	return level
}

func parseMarkdownFenceOpen(s string) (byte, int) {
	spaces := 0
	for spaces < len(s) && spaces < 4 && s[spaces] == ' ' {
		spaces++
	}
	if spaces >= 4 || spaces >= len(s) {
		return 0, 0
	}
	ch := s[spaces]
	if ch != '`' && ch != '~' {
		return 0, 0
	}
	j := spaces
	for j < len(s) && s[j] == ch {
		j++
	}
	count := j - spaces
	if count < 3 {
		return 0, 0
	}
	// Per CommonMark, backtick info strings cannot contain backticks; this
	// prevents inline code spans like ```foo``` from opening a fenced block.
	if ch == '`' && strings.IndexByte(s[j:], '`') >= 0 {
		return 0, 0
	}
	return ch, count
}

func isMarkdownFenceClose(s string, ch byte, minCount int) bool {
	spaces := 0
	for spaces < len(s) && spaces < 4 && s[spaces] == ' ' {
		spaces++
	}
	if spaces >= 4 || spaces >= len(s) || s[spaces] != ch {
		return false
	}
	j := spaces
	for j < len(s) && s[j] == ch {
		j++
	}
	if j-spaces < minCount {
		return false
	}
	return isBlankLine(s[j:])
}

func parseMarkdownSetextUnderline(s string) int {
	spaces := 0
	for spaces < len(s) && spaces < 4 && s[spaces] == ' ' {
		spaces++
	}
	if spaces >= 4 || spaces >= len(s) {
		return 0
	}
	ch := s[spaces]
	if ch != '=' && ch != '-' {
		return 0
	}
	j := spaces
	for j < len(s) && s[j] == ch {
		j++
	}
	if !isBlankLine(s[j:]) {
		return 0
	}
	count := j - spaces
	if ch == '=' && count >= 1 {
		return 1
	}
	if ch == '-' && count >= 2 {
		return 2
	}
	return 0
}

func isMarkdownParagraphCandidate(s string) bool {
	if isBlankLine(s) {
		return false
	}
	spaces := 0
	for spaces < len(s) && spaces < 4 && s[spaces] == ' ' {
		spaces++
	}
	if spaces >= 4 {
		return false
	}
	rest := s[spaces:]
	if rest == "" || rest[0] == '>' || rest[0] == '#' || isListItemLine(rest) {
		return false
	}
	if _, n := parseMarkdownFenceOpen(s); n > 0 {
		return false
	}
	return true
}

func markdownFrontmatterEnd(snap editor.Snapshot) int {
	n := snap.LineCount()
	if n < 2 {
		return -1
	}
	first := strings.TrimRight(snap.Line(0), " \t\r")
	if first != "---" && first != "+++" {
		return -1
	}
	for i := 1; i < n; i++ {
		trimmed := strings.TrimRight(snap.Line(i), " \t\r")
		if trimmed == first || (first == "---" && trimmed == "...") {
			return i
		}
	}
	return -1
}

// parseMarkdownRegion reports whether s is a VS Code-style Markdown region
// comment: <!-- #region ... --> or <!-- #endregion ... --> (with optional #).
func parseMarkdownRegion(s string) (isStart, isEnd bool) {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "<!--") || !strings.HasSuffix(t, "-->") {
		return false, false
	}
	inner := strings.TrimSpace(t[4 : len(t)-3])
	inner = strings.TrimPrefix(inner, "#")
	lower := strings.ToLower(inner)
	isWordBoundary := func(rest string) bool {
		if rest == "" {
			return true
		}
		c := rest[0]
		return !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_')
	}
	if rest, ok := strings.CutPrefix(lower, "endregion"); ok && isWordBoundary(rest) {
		return false, true
	}
	if rest, ok := strings.CutPrefix(lower, "region"); ok && isWordBoundary(rest) {
		return true, false
	}
	return false, false
}

func markdownQuoteDepth(s string) int {
	i := 0
	for i < len(s) && i < 3 && s[i] == ' ' {
		i++
	}
	if i >= len(s) || s[i] != '>' {
		return 0
	}
	depth := 0
	for i < len(s) {
		spaces := 0
		for i < len(s) && spaces < 3 && s[i] == ' ' {
			i++
			spaces++
		}
		if i < len(s) && s[i] == '>' {
			depth++
			i++
			if i < len(s) && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
			continue
		}
		break
	}
	return depth
}

func isMarkdownTableDelimiter(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" || !strings.ContainsRune(t, '-') {
		return false
	}
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case '|', '-', ':', ' ', '\t':
		default:
			return false
		}
	}
	inner := strings.TrimPrefix(t, "|")
	inner = strings.TrimSuffix(inner, "|")
	cells := strings.Split(inner, "|")
	if len(cells) == 0 {
		return false
	}
	for _, cell := range cells {
		c := strings.TrimSpace(cell)
		if c == "" {
			return false
		}
		c = strings.TrimPrefix(c, ":")
		c = strings.TrimSuffix(c, ":")
		if c == "" {
			return false
		}
		for i := 0; i < len(c); i++ {
			if c[i] != '-' {
				return false
			}
		}
	}
	return true
}

func isMarkdownTableRow(s string) bool {
	if isBlankLine(s) || !strings.ContainsRune(s, '|') {
		return false
	}
	if parseMarkdownATX(s) > 0 || markdownQuoteDepth(s) > 0 {
		return false
	}
	if _, n := parseMarkdownFenceOpen(s); n > 0 {
		return false
	}
	return true
}

func isVoidHTMLTag(lower string) bool {
	switch lower {
	case "area", "base", "br", "col", "embed", "hr", "img", "input",
		"link", "meta", "param", "source", "track", "wbr":
		return true
	default:
		return false
	}
}

func isRawHTMLBlockTag(lower string) bool {
	switch lower {
	case "pre", "script", "style", "textarea":
		return true
	default:
		return false
	}
}

type htmlTagEvent struct {
	name        string
	closing     bool
	selfClosing bool
}

func isHTMLTagNameStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isHTMLTagNameChar(c byte) bool {
	return isHTMLTagNameStart(c) || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
}

// scanHTMLTags extracts HTML/JSX open and close tags from a line while skipping
// inline backtick code spans and quoted attribute values.
func scanHTMLTags(s string) []htmlTagEvent {
	var events []htmlTagEvent
	n := len(s)
	for i := 0; i < n; i++ {
		if s[i] == '`' {
			// Skip inline code span.
			ticks := 0
			for i < n && s[i] == '`' {
				ticks++
				i++
			}
			for i < n {
				if s[i] == '`' {
					closeTicks := 0
					for i < n && s[i] == '`' {
						closeTicks++
						i++
					}
					if closeTicks == ticks {
						break
					}
					continue
				}
				i++
			}
			i--
			continue
		}
		if s[i] != '<' || i+1 >= n {
			continue
		}
		if s[i+1] == '!' || s[i+1] == '?' {
			// Comment / doctype / processing instruction handled elsewhere.
			continue
		}
		closing := false
		j := i + 1
		if s[j] == '/' {
			closing = true
			j++
		}
		if j >= n || !isHTMLTagNameStart(s[j]) {
			continue
		}
		nameStart := j
		for j < n && isHTMLTagNameChar(s[j]) {
			j++
		}
		name := strings.ToLower(s[nameStart:j])
		if closing {
			for j < n && (s[j] == ' ' || s[j] == '\t') {
				j++
			}
			if j < n && s[j] == '>' {
				events = append(events, htmlTagEvent{name: name, closing: true})
				i = j
			}
			continue
		}
		// Opening tag name must end at whitespace, '>', '/', or EOL (rejects
		// autolinks like <https://...> and <user@example.com>).
		if j < n && s[j] != ' ' && s[j] != '\t' && s[j] != '>' && s[j] != '/' && s[j] != '\r' {
			continue
		}
		var quote byte
		selfClosing := false
		for j < n {
			c := s[j]
			if quote != 0 {
				if c == quote {
					quote = 0
				}
				j++
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
				j++
				continue
			}
			if c == '>' {
				k := j - 1
				for k > nameStart && (s[k] == ' ' || s[k] == '\t') {
					k--
				}
				if s[k] == '/' {
					selfClosing = true
				}
				break
			}
			j++
		}
		events = append(events, htmlTagEvent{name: name, selfClosing: selfClosing})
		i = j
	}
	return events
}

func computeMarkdownFolds(snap editor.Snapshot, ends []int, scopes *[]headingScope) {
	n := len(ends)
	boundary := make([]bool, n)
	skipIndent := make([]bool, n)
	var headings []headingFrame
	var regions []int

	type quoteFrame struct {
		line  int
		depth int
	}
	var quotes []quoteFrame
	closeQuotes := func(minDepth, end int) {
		for len(quotes) > 0 && quotes[len(quotes)-1].depth >= minDepth {
			top := quotes[len(quotes)-1]
			quotes = quotes[:len(quotes)-1]
			setFold(ends, top.line, end)
		}
	}

	type htmlFrame struct {
		tag      string
		line     int
		blankEnd int
	}
	var htmlStack []htmlFrame
	rawHTMLTag := ""
	rawHTMLStart := -1

	start := 0
	lastNonBlank := -1
	prevNonBlankBefore := -1
	prevParagraphLine := -1

	if fmEnd := markdownFrontmatterEnd(snap); fmEnd > 0 {
		setFold(ends, 0, fmEnd)
		for i := 0; i <= fmEnd; i++ {
			boundary[i] = true
		}
		start = fmEnd + 1
		lastNonBlank = fmEnd
	}

	var fenceChar byte
	fenceCount := 0
	fenceStart := -1
	fenceIndented := false
	commentStart := -1
	tableStart := -1
	tableEnd := -1

	flushTable := func() {
		if tableStart >= 0 {
			setFold(ends, tableStart, tableEnd)
			tableStart, tableEnd = -1, -1
		}
	}

	for i := start; i < n; i++ {
		s := snap.Line(i)
		blank := isBlankLine(s)

		if fenceStart >= 0 {
			if fenceIndented {
				skipIndent[i] = true
			}
			if isMarkdownFenceClose(s, fenceChar, fenceCount) {
				setFold(ends, fenceStart, i)
				if !fenceIndented {
					boundary[i] = true
				}
				fenceStart, fenceChar, fenceCount, fenceIndented = -1, 0, 0, false
			}
			if !blank {
				prevNonBlankBefore = lastNonBlank
				lastNonBlank = i
			}
			prevParagraphLine = -1
			continue
		}

		if rawHTMLTag != "" {
			boundary[i] = true
			if strings.Contains(strings.ToLower(s), "</"+rawHTMLTag+">") {
				setFold(ends, rawHTMLStart, i)
				rawHTMLTag, rawHTMLStart = "", -1
			}
			if !blank {
				prevNonBlankBefore = lastNonBlank
				lastNonBlank = i
			}
			prevParagraphLine = -1
			continue
		}

		if commentStart >= 0 {
			boundary[i] = true
			if strings.Contains(s, "-->") {
				setFold(ends, commentStart, i)
				commentStart = -1
			}
			if !blank {
				prevNonBlankBefore = lastNonBlank
				lastNonBlank = i
			}
			prevParagraphLine = -1
			continue
		}

		if blank {
			flushTable()
			closeQuotes(1, lastNonBlank)
			for idx := range htmlStack {
				if htmlStack[idx].blankEnd < 0 {
					htmlStack[idx].blankEnd = lastNonBlank
				}
			}
			prevParagraphLine = -1
			continue
		}

		// Active GFM table continues while consecutive rows contain '|'.
		if tableStart >= 0 {
			if isMarkdownTableRow(s) {
				tableEnd = i
				boundary[i] = true
				prevParagraphLine = -1
				prevNonBlankBefore = lastNonBlank
				lastNonBlank = i
				continue
			}
			flushTable()
		}

		// VS Code region comments: <!-- #region --> / <!-- #endregion -->.
		if isStart, isEnd := parseMarkdownRegion(s); isStart || isEnd {
			closeQuotes(1, lastNonBlank)
			boundary[i] = true
			if isStart {
				regions = append(regions, i)
			} else if len(regions) > 0 {
				rStart := regions[len(regions)-1]
				regions = regions[:len(regions)-1]
				setFold(ends, rStart, i)
			}
			prevParagraphLine = -1
			prevNonBlankBefore = lastNonBlank
			lastNonBlank = i
			continue
		}

		// Fenced code blocks (``` or ~~~).
		if ch, count := parseMarkdownFenceOpen(s); count > 0 {
			closeQuotes(1, lastNonBlank)
			fenceChar, fenceCount, fenceStart = ch, count, i
			fenceIndented = leadingIndent(s) > 0
			if !fenceIndented {
				boundary[i] = true
			}
			prevParagraphLine = -1
			prevNonBlankBefore = lastNonBlank
			lastNonBlank = i
			continue
		}

		// Multi-line HTML block comments (<!-- ... -->).
		if trimmed := strings.TrimLeft(s, " \t"); strings.HasPrefix(trimmed, "<!--") {
			if !strings.Contains(trimmed[4:], "-->") {
				closeQuotes(1, lastNonBlank)
				commentStart = i
				boundary[i] = true
				prevParagraphLine = -1
				prevNonBlankBefore = lastNonBlank
				lastNonBlank = i
				continue
			}
		}

		// Multi-line blockquotes (> ...), including nested >> quotes.
		if qd := markdownQuoteDepth(s); qd > 0 {
			closeQuotes(qd+1, lastNonBlank)
			curDepth := 0
			if len(quotes) > 0 {
				curDepth = quotes[len(quotes)-1].depth
			}
			for d := curDepth + 1; d <= qd; d++ {
				quotes = append(quotes, quoteFrame{line: i, depth: d})
			}
			boundary[i] = true
			prevParagraphLine = -1
			prevNonBlankBefore = lastNonBlank
			lastNonBlank = i
			continue
		}
		closeQuotes(1, lastNonBlank)

		// ATX headings (# .. ######).
		if level := parseMarkdownATX(s); level > 0 {
			closeHeadings(&headings, level, lastNonBlank, i-1, ends, scopes)
			headings = append(headings, headingFrame{line: i, headerEnd: i, level: level})
			boundary[i] = true
			prevParagraphLine = -1
			prevNonBlankBefore = lastNonBlank
			lastNonBlank = i
			continue
		}

		// GFM table header + delimiter row (checked before Setext underlines).
		if prevParagraphLine == i-1 && strings.ContainsRune(snap.Line(i-1), '|') && isMarkdownTableDelimiter(s) {
			tableStart, tableEnd = i-1, i
			boundary[i-1] = true
			boundary[i] = true
			prevParagraphLine = -1
			prevNonBlankBefore = lastNonBlank
			lastNonBlank = i
			continue
		}

		// Setext headings (Title followed by === or ---).
		if prevParagraphLine == i-1 {
			if level := parseMarkdownSetextUnderline(s); level > 0 {
				closeHeadings(&headings, level, prevNonBlankBefore, i-2, ends, scopes)
				headings = append(headings, headingFrame{line: i - 1, headerEnd: i, level: level})
				boundary[i-1] = true
				boundary[i] = true
				prevParagraphLine = -1
				prevNonBlankBefore = lastNonBlank
				lastNonBlank = i
				continue
			}
		}

		// Multi-line HTML / JSX blocks (<p>...</p>, <div>...</div>, <details>...</details>, etc.).
		trimmed := strings.TrimLeft(s, " \t")
		if len(htmlStack) > 0 || (len(trimmed) >= 2 && trimmed[0] == '<' && (trimmed[1] == '/' || isHTMLTagNameStart(trimmed[1]))) {
			if tags := scanHTMLTags(s); len(tags) > 0 {
				openedRaw := false
				for _, ev := range tags {
					if ev.closing {
						for k := len(htmlStack) - 1; k >= 0; k-- {
							if htmlStack[k].tag == ev.name {
								openLine := htmlStack[k].line
								for len(headings) > 0 && headings[len(headings)-1].line > openLine {
									top := headings[len(headings)-1]
									headings = headings[:len(headings)-1]
									if lastNonBlank > top.headerEnd {
										setFold(ends, top.line, lastNonBlank)
									}
									recordScope(scopes, top.line+top.titleOffset, i-1, len(ends))
								}
								setFold(ends, openLine, i)
								htmlStack = htmlStack[:k]
								break
							}
						}
						continue
					}
					if ev.selfClosing || isVoidHTMLTag(ev.name) {
						continue
					}
					if isRawHTMLBlockTag(ev.name) {
						if !strings.Contains(strings.ToLower(s), "</"+ev.name+">") {
							rawHTMLTag, rawHTMLStart = ev.name, i
							openedRaw = true
							break
						}
						continue
					}
					htmlStack = append(htmlStack, htmlFrame{tag: ev.name, line: i, blankEnd: -1})
				}
				if openedRaw || len(htmlStack) > 0 || trimmed[0] == '<' {
					boundary[i] = true
					prevParagraphLine = -1
					prevNonBlankBefore = lastNonBlank
					lastNonBlank = i
					continue
				}
			}
		}

		prevNonBlankBefore = lastNonBlank
		lastNonBlank = i
		if isMarkdownParagraphCandidate(s) {
			prevParagraphLine = i
		} else {
			prevParagraphLine = -1
		}
	}

	flushTable()
	closeQuotes(1, lastNonBlank)
	if fenceStart >= 0 {
		setFold(ends, fenceStart, lastNonBlank)
	}
	if rawHTMLTag != "" && rawHTMLStart >= 0 {
		setFold(ends, rawHTMLStart, lastNonBlank)
	}
	if commentStart >= 0 {
		setFold(ends, commentStart, lastNonBlank)
	}
	// Any unclosed HTML tag falls back to its CommonMark Type-6 blank-line end
	// rather than swallowing the rest of the document.
	for _, f := range htmlStack {
		if f.blankEnd > f.line {
			setFold(ends, f.line, f.blankEnd)
		} else if f.blankEnd < 0 && lastNonBlank > f.line {
			setFold(ends, f.line, lastNonBlank)
		}
	}
	closeHeadings(&headings, 1, lastNonBlank, n-1, ends, scopes)

	// Allow multi-line / nested list items (and indented blocks inside fences)
	// to fold cleanly within their enclosing section.
	fillIndentFolds(snap, ends, boundary, skipIndent, true)
}

// --- Org-mode ---

func parseOrgHeading(s string) int {
	if len(s) < 2 || s[0] != '*' {
		return 0
	}
	i := 0
	for i < len(s) && s[i] == '*' {
		i++
	}
	if i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		return i
	}
	return 0
}

func parseOrgBlockDirective(s string) (kind string, isBegin, isEnd bool) {
	t := strings.TrimLeft(s, " \t")
	if len(t) < 8 || t[0] != '#' || t[1] != '+' {
		return "", false, false
	}
	upper := strings.ToUpper(t[2:])
	if rest, ok := strings.CutPrefix(upper, "BEGIN_"); ok {
		name, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
		return name, name != "", false
	}
	if rest, ok := strings.CutPrefix(upper, "END_"); ok {
		name, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
		return name, false, name != ""
	}
	return "", false, false
}

func isOrgDrawerStart(s string) bool {
	t := strings.TrimSpace(s)
	if len(t) < 3 || t[0] != ':' || t[len(t)-1] != ':' {
		return false
	}
	if strings.EqualFold(t, ":END:") {
		return false
	}
	for i := 1; i < len(t)-1; i++ {
		c := t[i]
		if c == ' ' || c == '\t' || c == ':' {
			return false
		}
	}
	return true
}

func computeOrgFolds(snap editor.Snapshot, ends []int, scopes *[]headingScope) {
	n := len(ends)
	boundary := make([]bool, n)
	var headings []headingFrame
	lastNonBlank := -1

	blockStart := -1
	blockName := ""
	drawerStart := -1

	for i := range n {
		s := snap.Line(i)
		blank := isBlankLine(s)

		if blockStart >= 0 {
			if name, _, isEnd := parseOrgBlockDirective(s); isEnd && name == blockName {
				setFold(ends, blockStart, i)
				boundary[i] = true
				blockStart, blockName = -1, ""
			}
			if !blank {
				lastNonBlank = i
			}
			continue
		}

		if drawerStart >= 0 {
			if strings.EqualFold(strings.TrimSpace(s), ":END:") {
				setFold(ends, drawerStart, i)
				boundary[i] = true
				drawerStart = -1
				lastNonBlank = i
				continue
			}
			if parseOrgHeading(s) > 0 {
				// Unclosed drawer ends before next heading.
				drawerStart = -1
			}
		}

		if level := parseOrgHeading(s); level > 0 {
			closeHeadings(&headings, level, lastNonBlank, i-1, ends, scopes)
			headings = append(headings, headingFrame{line: i, headerEnd: i, level: level})
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if name, isBegin, _ := parseOrgBlockDirective(s); isBegin {
			blockStart, blockName = i, name
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if drawerStart < 0 && isOrgDrawerStart(s) {
			drawerStart = i
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if !blank {
			lastNonBlank = i
		}
	}

	if blockStart >= 0 {
		setFold(ends, blockStart, lastNonBlank)
	}
	closeHeadings(&headings, 1, lastNonBlank, n-1, ends, scopes)
	fillIndentFolds(snap, ends, boundary, nil, true)
}

// --- AsciiDoc ---

func parseAsciiDocHeading(s string) int {
	if len(s) < 3 {
		return 0
	}
	ch := s[0]
	if ch != '=' && ch != '#' {
		return 0
	}
	i := 0
	for i < len(s) && i < 7 && s[i] == ch {
		i++
	}
	if i < 1 || i > 6 || i >= len(s) || (s[i] != ' ' && s[i] != '\t') {
		return 0
	}
	if isBlankLine(s[i:]) {
		return 0
	}
	return i
}

func parseAsciiDocDelimiter(s string) (byte, int) {
	t := strings.TrimRight(s, " \t\r")
	if len(t) < 4 {
		return 0, 0
	}
	ch := t[0]
	switch ch {
	case '-', '.', '=', '*', '_', '+', '/':
	default:
		return 0, 0
	}
	for i := 1; i < len(t); i++ {
		if t[i] != ch {
			return 0, 0
		}
	}
	return ch, len(t)
}

func computeAsciiDocFolds(snap editor.Snapshot, ends []int, scopes *[]headingScope) {
	n := len(ends)
	boundary := make([]bool, n)
	var headings []headingFrame
	lastNonBlank := -1

	var delimChar byte
	delimLen := 0
	delimStart := -1

	for i := range n {
		s := snap.Line(i)
		blank := isBlankLine(s)

		if delimStart >= 0 {
			if ch, count := parseAsciiDocDelimiter(s); ch == delimChar && count == delimLen {
				setFold(ends, delimStart, i)
				boundary[i] = true
				delimStart, delimChar, delimLen = -1, 0, 0
			}
			if !blank {
				lastNonBlank = i
			}
			continue
		}

		if ch, count := parseAsciiDocDelimiter(s); count > 0 {
			delimChar, delimLen, delimStart = ch, count, i
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if level := parseAsciiDocHeading(s); level > 0 {
			closeHeadings(&headings, level, lastNonBlank, i-1, ends, scopes)
			headings = append(headings, headingFrame{line: i, headerEnd: i, level: level})
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if !blank {
			lastNonBlank = i
		}
	}

	if delimStart >= 0 {
		setFold(ends, delimStart, lastNonBlank)
	}
	closeHeadings(&headings, 1, lastNonBlank, n-1, ends, scopes)
	fillIndentFolds(snap, ends, boundary, nil, true)
}

// --- Typst ---

func parseTypstHeading(s string) int {
	t := strings.TrimLeft(s, " \t")
	if len(t) < 2 || t[0] != '=' {
		return 0
	}
	i := 0
	for i < len(t) && t[i] == '=' {
		i++
	}
	if i < len(t) && (t[i] == ' ' || t[i] == '\t') {
		return i
	}
	return 0
}

func computeTypstFolds(snap editor.Snapshot, ends []int, scopes *[]headingScope) {
	n := len(ends)
	boundary := make([]bool, n)
	var headings []headingFrame
	lastNonBlank := -1

	var fenceChar byte
	fenceCount := 0
	fenceStart := -1
	commentStart := -1

	for i := range n {
		s := snap.Line(i)
		blank := isBlankLine(s)

		if fenceStart >= 0 {
			if isMarkdownFenceClose(s, fenceChar, fenceCount) {
				setFold(ends, fenceStart, i)
				boundary[i] = true
				fenceStart, fenceChar, fenceCount = -1, 0, 0
			}
			if !blank {
				lastNonBlank = i
			}
			continue
		}

		if commentStart >= 0 {
			boundary[i] = true
			if strings.Contains(s, "*/") {
				setFold(ends, commentStart, i)
				commentStart = -1
			}
			if !blank {
				lastNonBlank = i
			}
			continue
		}

		if ch, count := parseMarkdownFenceOpen(s); ch == '`' && count >= 3 {
			fenceChar, fenceCount, fenceStart = ch, count, i
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if idx := strings.Index(s, "/*"); idx >= 0 && !strings.Contains(s[idx+2:], "*/") {
			commentStart = i
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if level := parseTypstHeading(s); level > 0 {
			closeHeadings(&headings, level, lastNonBlank, i-1, ends, scopes)
			headings = append(headings, headingFrame{line: i, headerEnd: i, level: level})
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if !blank {
			lastNonBlank = i
		}
	}

	if fenceStart >= 0 {
		setFold(ends, fenceStart, lastNonBlank)
	}
	if commentStart >= 0 {
		setFold(ends, commentStart, lastNonBlank)
	}
	closeHeadings(&headings, 1, lastNonBlank, n-1, ends, scopes)
	fillBracketFolds(snap, ends, boundary, false)
	fillIndentFolds(snap, ends, boundary, nil, false)
}

// --- reStructuredText ---

func rstAdornmentChar(s string) (byte, int) {
	t := strings.TrimRight(s, " \t\r")
	if len(t) < 2 {
		return 0, 0
	}
	ch := t[0]
	if !strings.ContainsRune("=-`:.'\"~^_*+#", rune(ch)) {
		return 0, 0
	}
	for i := 1; i < len(t); i++ {
		if t[i] != ch {
			return 0, 0
		}
	}
	return ch, len(t)
}

func computeRSTFolds(snap editor.Snapshot, ends []int, scopes *[]headingScope) {
	n := len(ends)
	boundary := make([]bool, n)
	var headings []headingFrame

	type rstStyle struct {
		ch       byte
		overline bool
	}
	styleLevel := make(map[rstStyle]int)
	levelOf := func(st rstStyle) int {
		if lv, ok := styleLevel[st]; ok {
			return lv
		}
		lv := len(styleLevel) + 1
		styleLevel[st] = lv
		return lv
	}

	lastNonBlank := -1
	for i := 0; i < n; i++ {
		s := snap.Line(i)
		if isBlankLine(s) {
			continue
		}
		// Overline + title + matching underline.
		if ch, count := rstAdornmentChar(s); count >= 3 && i+2 < n {
			title := strings.TrimSpace(snap.Line(i + 1))
			ch2, count2 := rstAdornmentChar(snap.Line(i + 2))
			if title != "" && ch2 == ch && count2 >= 3 {
				level := levelOf(rstStyle{ch: ch, overline: true})
				closeHeadings(&headings, level, lastNonBlank, i-1, ends, scopes)
				headings = append(headings, headingFrame{line: i, headerEnd: i + 2, level: level, titleOffset: 1})
				boundary[i], boundary[i+1], boundary[i+2] = true, true, true
				lastNonBlank = i + 2
				i += 2
				continue
			}
		}
		// Unindented title + underline.
		if s[0] != ' ' && s[0] != '\t' && i+1 < n {
			if ch, count := rstAdornmentChar(snap.Line(i + 1)); count >= 3 {
				level := levelOf(rstStyle{ch: ch, overline: false})
				closeHeadings(&headings, level, lastNonBlank, i-1, ends, scopes)
				headings = append(headings, headingFrame{line: i, headerEnd: i + 1, level: level})
				boundary[i], boundary[i+1] = true, true
				lastNonBlank = i + 1
				i++
				continue
			}
		}
		lastNonBlank = i
	}
	closeHeadings(&headings, 1, lastNonBlank, n-1, ends, scopes)
	fillIndentFolds(snap, ends, boundary, nil, false)
}

// --- Wikitext / MediaWiki ---

func parseWikitextHeading(s string) int {
	t := strings.TrimSpace(s)
	if len(t) < 3 || t[0] != '=' || t[len(t)-1] != '=' {
		return 0
	}
	left := 0
	for left < len(t) && left < 6 && t[left] == '=' {
		left++
	}
	right := 0
	for right < len(t) && right < 6 && t[len(t)-1-right] == '=' {
		right++
	}
	level := min(left, right)
	if level < 1 || left+right >= len(t) {
		return 0
	}
	if strings.TrimSpace(t[level:len(t)-level]) == "" {
		return 0
	}
	return level
}

func computeWikitextFolds(snap editor.Snapshot, ends []int, scopes *[]headingScope) {
	n := len(ends)
	boundary := make([]bool, n)
	var headings []headingFrame
	lastNonBlank := -1
	commentStart := -1

	for i := range n {
		s := snap.Line(i)
		blank := isBlankLine(s)

		if commentStart >= 0 {
			boundary[i] = true
			if strings.Contains(s, "-->") {
				setFold(ends, commentStart, i)
				commentStart = -1
			}
			if !blank {
				lastNonBlank = i
			}
			continue
		}

		if trimmed := strings.TrimLeft(s, " \t"); strings.HasPrefix(trimmed, "<!--") && !strings.Contains(trimmed[4:], "-->") {
			commentStart = i
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if level := parseWikitextHeading(s); level > 0 {
			closeHeadings(&headings, level, lastNonBlank, i-1, ends, scopes)
			headings = append(headings, headingFrame{line: i, headerEnd: i, level: level})
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if !blank {
			lastNonBlank = i
		}
	}

	if commentStart >= 0 {
		setFold(ends, commentStart, lastNonBlank)
	}
	closeHeadings(&headings, 1, lastNonBlank, n-1, ends, scopes)
}

// --- LaTeX ---

var latexSectionLevels = map[string]int{
	"part":          1,
	"chapter":       2,
	"section":       3,
	"subsection":    4,
	"subsubsection": 5,
	"paragraph":     6,
	"subparagraph":  7,
}

func stripLaTeXComment(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == '%' {
			return s[:i]
		}
	}
	return s
}

func parseLaTeXSection(s string) int {
	t := strings.TrimLeft(stripLaTeXComment(s), " \t")
	if !strings.HasPrefix(t, `\`) {
		return 0
	}
	i := 1
	for i < len(t) && ((t[i] >= 'a' && t[i] <= 'z') || (t[i] >= 'A' && t[i] <= 'Z')) {
		i++
	}
	level, ok := latexSectionLevels[t[1:i]]
	if !ok {
		return 0
	}
	if i < len(t) && t[i] == '*' {
		i++
	}
	for i < len(t) && (t[i] == ' ' || t[i] == '\t') {
		i++
	}
	if i < len(t) && (t[i] == '{' || t[i] == '[') {
		return level
	}
	return 0
}

func parseLaTeXEnv(s, cmd string) string {
	code := stripLaTeXComment(s)
	needle := `\` + cmd + `{`
	idx := strings.Index(code, needle)
	if idx < 0 {
		return ""
	}
	rest := code[idx+len(needle):]
	closeIdx := strings.IndexByte(rest, '}')
	if closeIdx <= 0 {
		return ""
	}
	return strings.TrimSpace(rest[:closeIdx])
}

func isLaTeXVerbatimEnv(name string) bool {
	switch strings.ToLower(strings.TrimSuffix(name, "*")) {
	case "verbatim", "lstlisting", "minted", "comment":
		return true
	default:
		return false
	}
}

func computeLaTeXFolds(snap editor.Snapshot, ends []int, scopes *[]headingScope) {
	n := len(ends)
	boundary := make([]bool, n)
	var headings []headingFrame
	type envFrame struct {
		line int
		name string
	}
	var envs []envFrame
	verbatimEnv := ""
	lastNonBlank := -1

	for i := range n {
		s := snap.Line(i)
		blank := isBlankLine(s)

		if verbatimEnv != "" {
			if endEnv := parseLaTeXEnv(s, "end"); endEnv == verbatimEnv {
				for j := len(envs) - 1; j >= 0; j-- {
					if envs[j].name == endEnv {
						setFold(ends, envs[j].line, i)
						envs = envs[:j]
						break
					}
				}
				verbatimEnv = ""
				boundary[i] = true
			}
			if !blank {
				lastNonBlank = i
			}
			continue
		}

		beginEnv := parseLaTeXEnv(s, "begin")
		endEnv := parseLaTeXEnv(s, "end")
		if beginEnv != "" && beginEnv != endEnv {
			if beginEnv == "document" {
				// \begin{document} opens the document body; close any preamble sections.
				closeHeadings(&headings, 1, lastNonBlank, i-1, ends, scopes)
			}
			envs = append(envs, envFrame{line: i, name: beginEnv})
			if isLaTeXVerbatimEnv(beginEnv) {
				verbatimEnv = beginEnv
			}
			boundary[i] = true
			lastNonBlank = i
			continue
		}
		if endEnv != "" && beginEnv != endEnv {
			if endEnv == "document" {
				closeHeadings(&headings, 1, lastNonBlank, i-1, ends, scopes)
			}
			for j := len(envs) - 1; j >= 0; j-- {
				if envs[j].name == endEnv {
					setFold(ends, envs[j].line, i)
					envs = envs[:j]
					break
				}
			}
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if level := parseLaTeXSection(s); level > 0 {
			closeHeadings(&headings, level, lastNonBlank, i-1, ends, scopes)
			headings = append(headings, headingFrame{line: i, headerEnd: i, level: level})
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if !blank {
			lastNonBlank = i
		}
	}

	closeHeadings(&headings, 1, lastNonBlank, n-1, ends, scopes)
	fillIndentFolds(snap, ends, boundary, nil, false)
}

// --- TOML & INI ---

type sectionFrame struct {
	line int
	path []string
}

func isSectionChild(parent, child []string) bool {
	return len(child) > len(parent) && slices.Equal(parent, child[:len(parent)])
}

func closeSections(stack *[]sectionFrame, nextPath []string, end, stickyEnd int, ends []int, scopes *[]headingScope) {
	s := *stack
	for len(s) > 0 && (nextPath == nil || !isSectionChild(s[len(s)-1].path, nextPath)) {
		top := s[len(s)-1]
		s = s[:len(s)-1]
		setFold(ends, top.line, end)
		recordScope(scopes, top.line, stickyEnd, len(ends))
	}
	*stack = s
}

func parseTOMLHeader(s string) ([]string, bool) {
	t := strings.TrimLeft(s, " \t")
	if !strings.HasPrefix(t, "[") {
		return nil, false
	}
	arrayTable := strings.HasPrefix(t, "[[")
	start := 1
	if arrayTable {
		start = 2
	}
	// Find closing ] or ]] outside quoted key segments.
	var quote byte
	escaped := false
	closeAt := -1
	for i := start; i < len(t); i++ {
		c := t[i]
		if quote != 0 {
			if quote == '"' && !escaped && c == '\\' {
				escaped = true
				continue
			}
			if !escaped && c == quote {
				quote = 0
			}
			escaped = false
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '#' {
			return nil, false
		}
		if c == ']' {
			if arrayTable {
				if i+1 < len(t) && t[i+1] == ']' {
					closeAt = i
					break
				}
				return nil, false
			}
			closeAt = i
			break
		}
	}
	if closeAt <= start {
		return nil, false
	}
	after := t[closeAt+1:]
	if arrayTable {
		after = t[closeAt+2:]
	}
	after = strings.TrimLeft(after, " \t")
	if after != "" && after[0] != '#' && after[0] != '\r' {
		return nil, false
	}
	inner := strings.TrimSpace(t[start:closeAt])
	if inner == "" {
		return nil, false
	}
	return splitSectionPath(inner, '.'), true
}

func splitSectionPath(inner string, sep byte) []string {
	var parts []string
	var buf strings.Builder
	var quote byte
	escaped := false
	flush := func() {
		seg := strings.TrimSpace(buf.String())
		if seg != "" {
			parts = append(parts, seg)
		}
		buf.Reset()
	}
	for i := 0; i < len(inner); i++ {
		c := inner[i]
		if quote != 0 {
			if quote == '"' && !escaped && c == '\\' {
				escaped = true
				buf.WriteByte(c)
				continue
			}
			if !escaped && c == quote {
				quote = 0
				continue
			}
			escaped = false
			buf.WriteByte(c)
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == sep {
			flush()
			continue
		}
		buf.WriteByte(c)
	}
	flush()
	return parts
}

func advanceTOMLMultiline(s string, quote byte) byte {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if quote == '"' && c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if i+2 < len(s) && s[i] == quote && s[i+1] == quote && s[i+2] == quote {
				quote = 0
				i += 2
			}
			continue
		}
		if c == '#' {
			return 0
		}
		if c == '"' || c == '\'' {
			if i+2 < len(s) && s[i+1] == c && s[i+2] == c {
				quote = c
				i += 2
				continue
			}
			// Single-line string literal.
			end := c
			i++
			for i < len(s) {
				if end == '"' && s[i] == '\\' && i+1 < len(s) {
					i += 2
					continue
				}
				if s[i] == end {
					break
				}
				i++
			}
		}
	}
	return quote
}

func computeTOMLFolds(snap editor.Snapshot, ends []int, scopes *[]headingScope) {
	n := len(ends)
	boundary := make([]bool, n)
	var sections []sectionFrame
	lastNonBlank := -1

	var mlQuote byte
	mlStart := -1

	for i := range n {
		s := snap.Line(i)
		blank := isBlankLine(s)

		if mlQuote != 0 {
			boundary[i] = true
			next := advanceTOMLMultiline(s, mlQuote)
			if next == 0 {
				setFold(ends, mlStart, i)
				mlStart = -1
			}
			mlQuote = next
			if !blank {
				lastNonBlank = i
			}
			continue
		}

		if path, ok := parseTOMLHeader(s); ok {
			closeSections(&sections, path, lastNonBlank, i-1, ends, scopes)
			sections = append(sections, sectionFrame{line: i, path: path})
			boundary[i] = true
			lastNonBlank = i
			continue
		}

		if next := advanceTOMLMultiline(s, 0); next != 0 {
			mlQuote = next
			mlStart = i
			boundary[i] = true
		}

		if !blank {
			lastNonBlank = i
		}
	}

	if mlQuote != 0 && mlStart >= 0 {
		setFold(ends, mlStart, lastNonBlank)
	}
	closeSections(&sections, nil, lastNonBlank, n-1, ends, scopes)
	fillBracketFolds(snap, ends, boundary, true)
	fillIndentFolds(snap, ends, boundary, nil, false)
}

func parseINIHeader(s string) ([]string, bool) {
	t := strings.TrimLeft(s, " \t")
	if len(t) < 3 || t[0] != '[' {
		return nil, false
	}
	closeIdx := strings.LastIndexByte(t, ']')
	if closeIdx <= 1 {
		return nil, false
	}
	after := strings.TrimLeft(t[closeIdx+1:], " \t")
	if after != "" && after[0] != '#' && after[0] != ';' && after[0] != '\r' {
		return nil, false
	}
	inner := strings.TrimSpace(t[1:closeIdx])
	if inner == "" {
		return nil, false
	}
	// Support both dotted sections ([a.b]) and space-quoted subsections
	// ([remote "origin"]). Unrelated top-level sections remain flat siblings.
	if strings.ContainsRune(inner, '"') {
		fields := strings.FieldsFunc(inner, func(r rune) bool { return unicode.IsSpace(r) })
		if len(fields) >= 2 {
			parts := make([]string, 0, len(fields))
			for _, f := range fields {
				parts = append(parts, strings.Trim(f, `"`))
			}
			return parts, true
		}
	}
	return splitSectionPath(inner, '.'), true
}

func computeINIFolds(snap editor.Snapshot, ends []int, scopes *[]headingScope) {
	n := len(ends)
	boundary := make([]bool, n)
	var sections []sectionFrame
	lastNonBlank := -1

	for i := range n {
		s := snap.Line(i)
		blank := isBlankLine(s)
		if path, ok := parseINIHeader(s); ok {
			closeSections(&sections, path, lastNonBlank, i-1, ends, scopes)
			sections = append(sections, sectionFrame{line: i, path: path})
			boundary[i] = true
			lastNonBlank = i
			continue
		}
		if !blank {
			lastNonBlank = i
		}
	}
	closeSections(&sections, nil, lastNonBlank, n-1, ends, scopes)
	fillIndentFolds(snap, ends, boundary, nil, false)
}

// fillBracketFolds adds multi-line bracket folds ({...}, [...], (...)) inside
// non-boundary regions (used by TOML arrays/tables and Typst code blocks).
func fillBracketFolds(snap editor.Snapshot, ends []int, boundary []bool, hashComment bool) {
	type bracketFrame struct {
		line int
		ch   byte
	}
	var stack []bracketFrame
	matchClose := func(open, close byte) bool {
		return open == '{' && close == '}' || open == '[' && close == ']' || open == '(' && close == ')'
	}
	for i := range len(ends) {
		if boundary[i] {
			stack = stack[:0]
			continue
		}
		s := snap.Line(i)
		var quote byte
		escaped := false
		for j := 0; j < len(s); j++ {
			c := s[j]
			if quote != 0 {
				if quote == '"' && !escaped && c == '\\' {
					escaped = true
					continue
				}
				if !escaped && c == quote {
					quote = 0
				}
				escaped = false
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
				continue
			}
			if hashComment && c == '#' {
				break
			}
			if !hashComment && c == '/' && j+1 < len(s) && s[j+1] == '/' {
				break
			}
			switch c {
			case '{', '[', '(':
				stack = append(stack, bracketFrame{line: i, ch: c})
			case '}', ']', ')':
				for k := len(stack) - 1; k >= 0; k-- {
					if matchClose(stack[k].ch, c) {
						openLine := stack[k].line
						stack = stack[:k]
						if i > openLine+1 && ends[openLine] == 0 {
							setFold(ends, openLine, i-1)
						}
						break
					}
				}
			}
		}
	}
}
