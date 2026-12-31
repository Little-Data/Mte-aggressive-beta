package app

import (
	"fmt"
	"strings"
	"unicode"
)

const (
	windowsFileAssociationProgIDPrefix = "com.example.mte.prebeta."
	windowsFileAssociationMaxExtLen    = 32
)

type windowsFileAssociationSpec struct {
	ext         string
	progID      string
	classKey    string
	description string
	icon        string
	command     string
	openWithKey string
}

var windowsKnownFileAssociationNames = map[string]string{
	// Text and Source Code
	"txt":    "Text and Source Code",
	"log":    "Text and Source Code",
	"ini":    "Text and Source Code",
	"cfg":    "Text and Source Code",
	"conf":   "Text and Source Code",
	"env":    "Text and Source Code",
	"go":     "Text and Source Code",
	"rs":     "Text and Source Code",
	"py":     "Text and Source Code",
	"rb":     "Text and Source Code",
	"java":   "Text and Source Code",
	"kt":     "Text and Source Code",
	"c":      "Text and Source Code",
	"h":      "Text and Source Code",
	"cpp":    "Text and Source Code",
	"hpp":    "Text and Source Code",
	"cc":     "Text and Source Code",
	"cs":     "Text and Source Code",
	"swift":  "Text and Source Code",
	"php":    "Text and Source Code",
	"sh":     "Text and Source Code",
	"bash":   "Text and Source Code",
	"zsh":    "Text and Source Code",
	"sql":    "Text and Source Code",
	"ts":     "Text and Source Code",
	"tsx":    "Text and Source Code",
	"jsx":    "Text and Source Code",
	"scss":   "Text and Source Code",
	"less":   "Text and Source Code",
	"vue":    "Text and Source Code",
	"svelte": "Text and Source Code",
	// Dedicated document types (matching mygo.json)
	"md":       "Markdown Document",
	"markdown": "Markdown Document",
	"json":     "JSON Document",
	"jsonc":    "JSON Document",
	"yaml":     "YAML Document",
	"yml":      "YAML Document",
	"toml":     "TOML Document",
	"html":     "HTML Document",
	"htm":      "HTML Document",
	"css":      "CSS Stylesheet",
	"js":       "JavaScript File",
	"mjs":      "JavaScript File",
	"cjs":      "JavaScript File",
	"xml":      "XML Document",
	"svg":      "XML Document",
	"csv":      "CSV File",
}

// parseWindowsFileAssociationExtensions splits, normalizes, validates, and
// deduplicates user-provided extension lists such as ".txt, md; *.mdx，prisma".
func parseWindowsFileAssociationExtensions(raw string) []string {
	tokens := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '，' || r == '、' || unicode.IsSpace(r)
	})
	seen := make(map[string]struct{}, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		ext, ok := normalizeWindowsFileAssociationExt(tok)
		if !ok {
			continue
		}
		if _, dup := seen[ext]; dup {
			continue
		}
		seen[ext] = struct{}{}
		out = append(out, ext)
	}
	return out
}

func normalizeWindowsFileAssociationExt(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimLeft(s, "*.")
	s = strings.ToLower(s)
	if s == "" || len(s) > windowsFileAssociationMaxExtLen {
		return "", false
	}
	hasAlphaNum := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		switch {
		case (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9'):
			hasAlphaNum = true
		case b == '_' || b == '-' || b == '+':
		default:
			return "", false
		}
	}
	if !hasAlphaNum {
		return "", false
	}
	return s, true
}

func windowsFileAssociationDescription(ext string) string {
	if name, ok := windowsKnownFileAssociationNames[ext]; ok {
		return name
	}
	return strings.ToUpper(ext) + " File"
}

func windowsFileAssociationEntries(exePath string, exts []string) []windowsFileAssociationSpec {
	icon := exePath + ",0"
	command := fmt.Sprintf(`"%s" "%%1"`, exePath)
	out := make([]windowsFileAssociationSpec, 0, len(exts))
	for _, rawExt := range exts {
		ext, ok := normalizeWindowsFileAssociationExt(rawExt)
		if !ok {
			continue
		}
		progID := windowsFileAssociationProgIDPrefix + ext
		out = append(out, windowsFileAssociationSpec{
			ext:         ext,
			progID:      progID,
			classKey:    `Software\Classes\` + progID,
			description: windowsFileAssociationDescription(ext),
			icon:        icon,
			command:     command,
			openWithKey: `Software\Classes\.` + ext + `\OpenWithProgids`,
		})
	}
	return out
}

func windowsFileAssociationExtFromProgID(progID string) (string, bool) {
	if len(progID) <= len(windowsFileAssociationProgIDPrefix) {
		return "", false
	}
	if !strings.EqualFold(progID[:len(windowsFileAssociationProgIDPrefix)], windowsFileAssociationProgIDPrefix) {
		return "", false
	}
	return normalizeWindowsFileAssociationExt(progID[len(windowsFileAssociationProgIDPrefix):])
}

func windowsFileAssociationCleanupKeys(progID, ext string) (openWithKey, progIDValue string, deleteKeys []string) {
	classKey := `Software\Classes\` + progID
	return `Software\Classes\.` + ext + `\OpenWithProgids`, progID, []string{
		classKey + `\shell\open\command`,
		classKey + `\shell\open`,
		classKey + `\shell`,
		classKey + `\DefaultIcon`,
		classKey,
	}
}
