package settings

import (
	"encoding/json"
	"errors"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"mte/internal/loc"
)

const EditorAssociations = "workbench.editorAssociations"

// ParseEditorAssociations validates a JSON object mapping file glob patterns to
// editor IDs. An empty editor ID in a workspace override disables an inherited
// user association for that pattern.
func ParseEditorAssociations(value string) (map[string]string, error) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(value), &raw); err != nil || raw == nil {
		return nil, errors.New(loc.EditorAssociationsInvalidObject())
	}
	rules := make(map[string]string, len(raw))
	for pattern, v := range raw {
		p := strings.TrimSpace(pattern)
		if p == "" {
			return nil, errors.New(loc.EditorAssociationsInvalidObject())
		}
		editorID, ok := v.(string)
		if !ok {
			return nil, errors.New(loc.EditorAssociationsInvalidObject())
		}
		rules[p] = strings.TrimSpace(editorID)
	}
	return rules, nil
}

// FormatEditorAssociations encodes rules into canonical JSON, or "" when empty.
func FormatEditorAssociations(rules map[string]string) string {
	if len(rules) == 0 {
		return ""
	}
	data, err := json.Marshal(rules)
	if err != nil {
		return ""
	}
	return string(data)
}

// ValidEditorAssociationPattern reports whether pattern is a non-empty valid glob
// pattern accepted by MatchEditorAssociation.
func ValidEditorAssociationPattern(pattern string) bool {
	p := normalizeAssociationPattern(pattern)
	if p == "" {
		return false
	}
	// Strip leading "**/" segments when checking path.Match syntax.
	for strings.HasPrefix(p, "**/") {
		p = strings.TrimPrefix(p, "**/")
	}
	if p == "" {
		return false
	}
	_, err := path.Match(p, "sample")
	return err == nil
}

func normalizeAssociationPattern(pattern string) string {
	p := strings.TrimSpace(pattern)
	p = strings.ReplaceAll(p, "\\", "/")
	return p
}

// MatchEditorAssociation returns the editor ID for the most specific matching
// pattern in rules, or "" if no non-empty rule matches filePath.
func MatchEditorAssociation(filePath string, rules map[string]string) string {
	if filePath == "" || len(rules) == 0 {
		return ""
	}
	slashPath := strings.ToLower(filepath.ToSlash(filepath.Clean(filePath)))
	base := strings.ToLower(path.Base(slashPath))

	patterns := make([]string, 0, len(rules))
	for pattern := range rules {
		patterns = append(patterns, pattern)
	}
	slices.Sort(patterns)

	bestID := ""
	bestScore := -1
	bestLen := -1
	for _, pattern := range patterns {
		editorID := strings.TrimSpace(rules[pattern])
		if editorID == "" {
			continue
		}
		score, ok := matchAssociationPattern(slashPath, base, pattern)
		if !ok {
			continue
		}
		if score > bestScore || (score == bestScore && len(pattern) > bestLen) {
			bestScore = score
			bestLen = len(pattern)
			bestID = editorID
		}
	}
	return bestID
}

func matchAssociationPattern(slashPath, base, pattern string) (int, bool) {
	p := strings.ToLower(normalizeAssociationPattern(pattern))
	if p == "" {
		return 0, false
	}
	if strings.HasPrefix(p, "**/") {
		sub := strings.TrimPrefix(p, "**/")
		if sub == "" {
			return 0, false
		}
		if !strings.Contains(sub, "/") {
			if ok, _ := path.Match(sub, base); ok {
				return associationSpecificity(pattern), true
			}
			return 0, false
		}
		// Try matching against every path suffix starting after '/'.
		if ok, _ := path.Match(sub, slashPath); ok {
			return associationSpecificity(pattern), true
		}
		for i := 0; i < len(slashPath); i++ {
			if slashPath[i] == '/' {
				if ok, _ := path.Match(sub, slashPath[i+1:]); ok {
					return associationSpecificity(pattern), true
				}
			}
		}
		return 0, false
	}
	if strings.Contains(p, "/") {
		if ok, _ := path.Match(p, slashPath); ok {
			return associationSpecificity(pattern), true
		}
		// Allow relative path patterns like "docs/*.md" against absolute paths.
		for i := 0; i < len(slashPath); i++ {
			if slashPath[i] == '/' {
				if ok, _ := path.Match(p, slashPath[i+1:]); ok {
					return associationSpecificity(pattern), true
				}
			}
		}
		return 0, false
	}
	if ok, _ := path.Match(p, base); ok {
		return associationSpecificity(pattern), true
	}
	// Accept dot-prefixed extension shorthands such as ".md" or ".svg" so users
	// do not have to write "*.md" for extension rules to take effect.
	if strings.HasPrefix(p, ".") && !strings.ContainsAny(p, "*?[") && len(p) > 1 {
		if len(base) > len(p) && strings.HasSuffix(base, p) {
			return 2, true
		}
	}
	return 0, false
}

func associationSpecificity(pattern string) int {
	p := normalizeAssociationPattern(pattern)
	hasWildcard := strings.ContainsAny(p, "*?[")
	hasSlash := strings.Contains(p, "/") && !strings.HasPrefix(p, "**/")
	switch {
	case !hasWildcard && hasSlash:
		return 5 // exact relative/absolute path
	case !hasWildcard:
		return 4 // exact basename, e.g. CHANGELOG.md
	case hasSlash:
		return 3 // path glob, e.g. docs/*.md
	case p == "*" || p == "*.*" || p == "**/*":
		return 0 // catch-all wildcard
	default:
		return 2 // extension/basename glob, e.g. *.md
	}
}
