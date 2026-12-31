package languages

import (
	"slices"
	"strings"
)

// LinkSpan describes an interactive link destination within a single line.
type LinkSpan struct {
	Start   int // byte offset within line (inclusive)
	End     int // byte offset within line (exclusive)
	Dest    string
	IsImage bool
}

func isSafeLinkScheme(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "mailto:")
}

// ScanLineLinks finds clickable link spans on a single line.
// For Markdown/MDX lines it detects inline links/images, reference link
// definitions, autolinks, and bare HTTP(S) URLs while skipping inline code
// spans. For all other languages it detects bare HTTP(S) URLs.
func ScanLineLinks(line string, markdown bool) []LinkSpan {
	n := len(line)
	if n == 0 {
		return nil
	}
	if !markdown {
		if !strings.Contains(line, "://") {
			return nil
		}
		return scanBareURLs(line, nil, nil)
	}
	if !strings.ContainsAny(line, "]:<") && !strings.Contains(line, "://") {
		return nil
	}

	// Build a quick mask of inline code spans (`...`) so links inside code
	// examples like `[foo](bar.png)` are ignored.
	inCode := make([]bool, n)
	for i := 0; i < n; {
		if line[i] != '`' {
			i++
			continue
		}
		tickStart := i
		for i < n && line[i] == '`' {
			i++
		}
		ticks := i - tickStart
		closeEnd := -1
		for j := i; j < n; {
			if line[j] != '`' {
				j++
				continue
			}
			k := j
			for k < n && line[k] == '`' {
				k++
			}
			if k-j == ticks {
				closeEnd = k
				break
			}
			j = k
		}
		if closeEnd > 0 {
			for k := tickStart; k < closeEnd; k++ {
				inCode[k] = true
			}
			i = closeEnd
		}
	}

	var spans []LinkSpan
	addSpan := func(start, end int, dest string, isImage bool) {
		if start < 0 || end <= start || end > n || dest == "" {
			return
		}
		for _, existing := range spans {
			if start < existing.End && end > existing.Start {
				return
			}
		}
		spans = append(spans, LinkSpan{Start: start, End: end, Dest: dest, IsImage: isImage})
	}

	// 1. Reference link definition: [label]: dest "optional title"
	if s, e, d, ok := parseMarkdownRefDef(line, inCode); ok {
		addSpan(s, e, d, false)
	}

	// 2. Inline links and images: [text](dest) and ![alt](dest), including
	// nested image links like [![alt](img.png)](https://example.com).
	for i := 0; i < n-1; i++ {
		if inCode[i] || line[i] != ']' || line[i+1] != '(' {
			continue
		}
		if i > 0 && line[i-1] == '\\' {
			continue
		}
		openBracket, ok := findMatchingOpenBracket(line, inCode, i)
		if !ok {
			continue
		}
		isImg := openBracket > 0 && line[openBracket-1] == '!' && (openBracket < 2 || line[openBracket-2] != '\\')
		if s, e, d, ok := parseMarkdownParenDest(line, inCode, i+1); ok {
			addSpan(s, e, d, isImg)
		}
	}

	// 3. Autolinks: <https://...>, <http://...>, <mailto:...>
	for i := 0; i < n; i++ {
		if inCode[i] || line[i] != '<' {
			continue
		}
		closeIdx := strings.IndexByte(line[i+1:], '>')
		if closeIdx <= 0 {
			continue
		}
		innerStart := i + 1
		innerEnd := innerStart + closeIdx
		inner := line[innerStart:innerEnd]
		if !strings.ContainsAny(inner, " \t\r\n<>") && isSafeLinkScheme(inner) {
			addSpan(innerStart, innerEnd, inner, false)
			i = innerEnd
		}
	}

	// 4. Bare HTTP(S) URLs outside already-matched spans.
	spans = scanBareURLs(line, inCode, spans)

	if len(spans) > 1 {
		slices.SortFunc(spans, func(a, b LinkSpan) int {
			return a.Start - b.Start
		})
	}
	return spans
}

func scanBareURLs(line string, inCode []bool, existing []LinkSpan) []LinkSpan {
	n := len(line)
	spans := existing
	overlaps := func(start, end int) bool {
		for _, ex := range spans {
			if start < ex.End && end > ex.Start {
				return true
			}
		}
		return false
	}
	for i := 0; i < n; i++ {
		if inCode != nil && inCode[i] {
			continue
		}
		var prefixLen int
		if strings.HasPrefix(line[i:], "https://") {
			prefixLen = len("https://")
		} else if strings.HasPrefix(line[i:], "http://") {
			prefixLen = len("http://")
		} else {
			continue
		}
		j := i + prefixLen
		parens := 0
		for j < n && (inCode == nil || !inCode[j]) {
			c := line[j]
			if c == ' ' || c == '\t' || c == '\r' || c == '<' || c == '>' || c == '"' || c == '\'' || c == '`' || c == '\\' {
				break
			}
			if c == '(' {
				parens++
			} else if c == ')' {
				if parens == 0 {
					break
				}
				parens--
			}
			j++
		}
		for j > i+prefixLen {
			last := line[j-1]
			if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' || last == ']' || last == '}' {
				j--
				continue
			}
			break
		}
		if j > i+prefixLen {
			urlStr := line[i:j]
			if isSafeLinkScheme(urlStr) && !overlaps(i, j) {
				spans = append(spans, LinkSpan{Start: i, End: j, Dest: urlStr})
			}
		}
		i = j
	}
	return spans
}

func findMatchingOpenBracket(line string, inCode []bool, closeIdx int) (int, bool) {
	depth := 0
	for i := closeIdx; i >= 0; i-- {
		if inCode[i] {
			continue
		}
		if i > 0 && line[i-1] == '\\' {
			continue
		}
		switch line[i] {
		case ']':
			depth++
		case '[':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return -1, false
}

func parseMarkdownParenDest(line string, inCode []bool, openParen int) (start, end int, dest string, ok bool) {
	n := len(line)
	j := openParen + 1
	for j < n && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	if j >= n || line[j] == ')' {
		return 0, 0, "", false
	}
	if line[j] == '<' {
		destStart := j + 1
		k := destStart
		for k < n {
			if line[k] == '\\' && k+1 < n {
				k += 2
				continue
			}
			if line[k] == '>' {
				if strings.IndexByte(line[k+1:], ')') < 0 {
					return 0, 0, "", false
				}
				d := strings.TrimSpace(line[destStart:k])
				return destStart, k, d, d != ""
			}
			k++
		}
		return 0, 0, "", false
	}

	destStart := j
	parens := 0
	k := j
	for k < n && !inCode[k] {
		c := line[k]
		if c == '\\' && k+1 < n {
			k += 2
			continue
		}
		if c == ' ' || c == '\t' || c == '\r' {
			break
		}
		if c == '(' {
			parens++
		} else if c == ')' {
			if parens == 0 {
				break
			}
			parens--
		}
		k++
	}
	destEnd := k
	if destEnd <= destStart {
		return 0, 0, "", false
	}
	rest := line[destEnd:]
	if parens != 0 || !strings.ContainsRune(rest, ')') {
		return 0, 0, "", false
	}
	return destStart, destEnd, line[destStart:destEnd], true
}

func parseMarkdownRefDef(line string, inCode []bool) (start, end int, dest string, ok bool) {
	n := len(line)
	i := 0
	for i < n && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= n || line[i] != '[' || inCode[i] {
		return 0, 0, "", false
	}
	closeBracket := -1
	for j := i + 1; j < n; j++ {
		if line[j] == '\\' && j+1 < n {
			j++
			continue
		}
		if line[j] == ']' {
			closeBracket = j
			break
		}
		if line[j] == '[' {
			return 0, 0, "", false
		}
	}
	if closeBracket <= i+1 || closeBracket+1 >= n || line[closeBracket+1] != ':' {
		return 0, 0, "", false
	}
	j := closeBracket + 2
	for j < n && (line[j] == ' ' || line[j] == '\t') {
		j++
	}
	if j >= n {
		return 0, 0, "", false
	}
	if line[j] == '<' {
		destStart := j + 1
		k := destStart
		for k < n && line[k] != '>' {
			k++
		}
		if k >= n || k <= destStart {
			return 0, 0, "", false
		}
		return destStart, k, line[destStart:k], true
	}
	destStart := j
	k := j
	for k < n && line[k] != ' ' && line[k] != '\t' && line[k] != '\r' {
		k++
	}
	if k <= destStart {
		return 0, 0, "", false
	}
	return destStart, k, line[destStart:k], true
}
