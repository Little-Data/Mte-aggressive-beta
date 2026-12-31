package workspace

import (
	"bytes"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const maxIgnoreFileBytes = 1 << 20

// GlobalIgnorePath resolves Git's global ignore file path (core.excludesFile
// or ~/.config/git/ignore). Tests may override it to isolate host settings.
var GlobalIgnorePath = defaultGlobalIgnorePath

type ignoreRule struct {
	parts    []string
	anchored bool
	dirOnly  bool
	negated  bool
}

type ignoreFrame struct {
	dir      string   // "" for workspace root, otherwise slash-separated relative path
	dirParts []string // nil for workspace root
	rules    []ignoreRule
}

// ignoreMatcher evaluates global ignore files, .git/info/exclude, .gitignore,
// and .ignore files inside an os.Root while maintaining a directory stack for
// depth-first walks and a cache for random-access checks (such as open-file searches).
type ignoreMatcher struct {
	root      *os.Root
	useLocal  bool
	useGlobal bool
	stack     []ignoreFrame
	cache     map[string][]ignoreRule
}

func newIgnoreMatcher(r *os.Root, useLocal, useGlobal bool) *ignoreMatcher {
	return &ignoreMatcher{
		root:      r,
		useLocal:  useLocal,
		useGlobal: useGlobal,
		cache:     make(map[string][]ignoreRule),
	}
}

func (m *ignoreMatcher) loadDir(dir string) []ignoreRule {
	if rules, ok := m.cache[dir]; ok {
		return rules
	}
	var rules []ignoreRule
	// Precedence: global ignore < .git/info/exclude < .gitignore < .ignore.
	if dir == "" && m.useGlobal {
		if path := resolveGlobalIgnorePath(); path != "" {
			if data, ok := readExternalIgnoreFile(path); ok {
				rules = append(rules, parseIgnoreRules(data)...)
			}
		}
	}
	if m.useLocal {
		join := func(name string) string {
			if dir == "" {
				return name
			}
			return dir + "/" + name
		}
		if data, ok := readIgnoreFile(m.root, join(".git/info/exclude")); ok {
			rules = append(rules, parseIgnoreRules(data)...)
		}
		if data, ok := readIgnoreFile(m.root, join(".gitignore")); ok {
			rules = append(rules, parseIgnoreRules(data)...)
		}
		if data, ok := readIgnoreFile(m.root, join(".ignore")); ok {
			rules = append(rules, parseIgnoreRules(data)...)
		}
	}
	m.cache[dir] = rules
	return rules
}

func resolveGlobalIgnorePath() string {
	if GlobalIgnorePath == nil {
		return ""
	}
	return GlobalIgnorePath()
}

func defaultGlobalIgnorePath() string {
	home, homeErr := os.UserHomeDir()
	xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	var configPaths []string
	if xdg != "" {
		configPaths = append(configPaths, filepath.Join(xdg, "git", "config"))
	} else if homeErr == nil && home != "" {
		configPaths = append(configPaths, filepath.Join(home, ".config", "git", "config"))
	}
	if homeErr == nil && home != "" {
		configPaths = append(configPaths, filepath.Join(home, ".gitconfig"))
	}
	var configured string
	for _, cfgPath := range configPaths {
		if data, ok := readExternalIgnoreFile(cfgPath); ok {
			if val, found := parseGitCoreExcludesFile(data); found {
				configured = val
			}
		}
	}
	if configured != "" {
		return expandTilde(configured, home)
	}
	if xdg != "" {
		return filepath.Join(xdg, "git", "ignore")
	}
	if homeErr == nil && home != "" {
		return filepath.Join(home, ".config", "git", "ignore")
	}
	return ""
}

func expandTilde(p, home string) string {
	if home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(home, p[2:])
	}
	return p
}

func parseGitCoreExcludesFile(data []byte) (string, bool) {
	inCore := false
	var value string
	found := false
	for raw := range bytes.SplitSeq(data, []byte{'\n'}) {
		line := strings.TrimSpace(strings.TrimSuffix(string(raw), "\r"))
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				continue
			}
			header := strings.TrimSpace(line[1:end])
			inCore = strings.EqualFold(header, "core")
			continue
		}
		if !inCore {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(k), "excludesfile") {
			continue
		}
		value = unquoteGitConfigValue(strings.TrimSpace(v))
		found = true
	}
	return value, found
}

func unquoteGitConfigValue(v string) string {
	var out strings.Builder
	inQuote := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		if !inQuote && (c == '#' || c == ';') {
			break
		}
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if c == '\\' && i+1 < len(v) {
			i++
			switch v[i] {
			case 'n':
				out.WriteByte('\n')
			case 't':
				out.WriteByte('\t')
			default:
				out.WriteByte(v[i])
			}
			continue
		}
		out.WriteByte(c)
	}
	return strings.TrimSpace(out.String())
}

func readExternalIgnoreFile(filePath string) ([]byte, bool) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxIgnoreFileBytes {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxIgnoreFileBytes))
	if err != nil {
		return nil, false
	}
	return data, true
}

func readIgnoreFile(r *os.Root, rel string) ([]byte, bool) {
	f, err := r.Open(rel)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxIgnoreFileBytes {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxIgnoreFileBytes))
	if err != nil {
		return nil, false
	}
	return data, true
}

// enterDir loads rules for dir and pushes a frame onto the walk stack.
// dir is "" for the workspace root, or a slash-separated relative path.
func (m *ignoreMatcher) enterDir(dir string) {
	if dir == "." {
		dir = ""
	}
	m.popToParent(dir)
	rules := m.loadDir(dir)
	if len(rules) == 0 {
		return
	}
	var parts []string
	if dir != "" {
		parts = strings.Split(dir, "/")
	}
	m.stack = append(m.stack, ignoreFrame{dir: dir, dirParts: parts, rules: rules})
}

// popToParent trims frames that are not ancestors of slashPath.
func (m *ignoreMatcher) popToParent(slashPath string) {
	for len(m.stack) > 0 {
		top := m.stack[len(m.stack)-1].dir
		if top == "" || slashPath == top || strings.HasPrefix(slashPath, top+"/") {
			return
		}
		m.stack = m.stack[:len(m.stack)-1]
	}
}

// enterStart prepares the walk stack for a traversal starting at start ("." or
// a workspace-relative slash path). It returns false if start or any of its
// ancestors is ignored.
func (m *ignoreMatcher) enterStart(start string) bool {
	m.stack = m.stack[:0]
	m.enterDir("")
	if start == "" || start == "." {
		return true
	}
	parts := strings.Split(start, "/")
	for i := 1; i <= len(parts); i++ {
		sub := strings.Join(parts[:i], "/")
		if m.ignoredInWalk(sub, true) {
			return false
		}
		m.enterDir(sub)
	}
	return true
}

// ignoredInWalk evaluates slashPath against the current walk stack (whose
// frames must already include all ancestor directories of slashPath).
func (m *ignoreMatcher) ignoredInWalk(slashPath string, isDir bool) bool {
	m.popToParent(slashPath)
	if len(m.stack) == 0 {
		return false
	}
	parts := strings.Split(slashPath, "/")
	ignored := false
	for i := range m.stack {
		frame := &m.stack[i]
		sub := parts[len(frame.dirParts):]
		if len(sub) == 0 {
			continue
		}
		for _, rule := range frame.rules {
			if rule.matches(sub, isDir) {
				ignored = !rule.negated
			}
		}
	}
	return ignored
}

// ignoredPath checks a workspace-relative slash path independently of a walk,
// including checking every ancestor directory so a negated rule cannot reveal
// a file under an ignored directory.
func (m *ignoreMatcher) ignoredPath(slashPath string, isDir bool) bool {
	if slashPath == "" || slashPath == "." {
		return false
	}
	parts := strings.Split(slashPath, "/")
	// Load ancestor frames up to len(parts)-1.
	frames := make([]ignoreFrame, 0, len(parts))
	if rules := m.loadDir(""); len(rules) > 0 {
		frames = append(frames, ignoreFrame{rules: rules})
	}
	for i := 1; i <= len(parts); i++ {
		dirCheck := isDir || i < len(parts)
		cur := parts[:i]
		ignored := false
		for j := range frames {
			sub := cur[len(frames[j].dirParts):]
			if len(sub) == 0 {
				continue
			}
			for _, rule := range frames[j].rules {
				if rule.matches(sub, dirCheck) {
					ignored = !rule.negated
				}
			}
		}
		if ignored {
			return true
		}
		if i < len(parts) {
			dir := strings.Join(cur, "/")
			if rules := m.loadDir(dir); len(rules) > 0 {
				frames = append(frames, ignoreFrame{dir: dir, dirParts: cur, rules: rules})
			}
		}
	}
	return false
}

func parseIgnoreRules(data []byte) []ignoreRule {
	// Strip UTF-8 BOM if present.
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	var rules []ignoreRule
	for raw := range bytes.SplitSeq(data, []byte{'\n'}) {
		line := strings.TrimSuffix(string(raw), "\r")
		if rule, ok := parseIgnoreLine(line); ok {
			rules = append(rules, rule)
		}
	}
	return rules
}

func parseIgnoreLine(line string) (ignoreRule, bool) {
	line = trimTrailingIgnoreSpaces(line)
	if line == "" || line[0] == '#' {
		return ignoreRule{}, false
	}
	var rule ignoreRule
	if line[0] == '!' {
		rule.negated = true
		line = line[1:]
	}
	if line == "" {
		return ignoreRule{}, false
	}
	if strings.HasSuffix(line, "/") {
		rule.dirOnly = true
		line = strings.TrimRight(line, "/")
		if line == "" {
			return ignoreRule{}, false
		}
	}
	if strings.Contains(line, "/") {
		rule.anchored = true
		line = strings.TrimPrefix(line, "/")
		if line == "" {
			return ignoreRule{}, false
		}
	}
	parts := strings.Split(line, "/")
	// Collapse empty middle segments (e.g. a//b -> a/b) and validate globs.
	cleaned := parts[:0]
	for _, part := range parts {
		if part == "" {
			continue
		}
		if part != "**" {
			if _, err := path.Match(part, ""); err != nil {
				return ignoreRule{}, false
			}
		}
		cleaned = append(cleaned, part)
	}
	if len(cleaned) == 0 {
		return ignoreRule{}, false
	}
	// In gitignore, a trailing /** matches everything *inside* the directory,
	// never the directory itself (so !dir/keep remains reachable).
	if rule.anchored && cleaned[len(cleaned)-1] == "**" {
		cleaned[len(cleaned)-1] = "*"
		cleaned = append(cleaned, "**")
	}
	rule.parts = cleaned
	return rule, true
}

// trimTrailingIgnoreSpaces strips unescaped trailing spaces according to
// gitignore rules while preserving spaces escaped with a backslash.
func trimTrailingIgnoreSpaces(s string) string {
	end := len(s)
	for end > 0 && s[end-1] == ' ' {
		// Count consecutive backslashes immediately before this space.
		bs := 0
		for i := end - 2; i >= 0 && s[i] == '\\'; i-- {
			bs++
		}
		if bs%2 == 1 {
			break
		}
		end--
	}
	return s[:end]
}

func (r ignoreRule) matches(sub []string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	if !r.anchored {
		ok, _ := path.Match(r.parts[0], sub[len(sub)-1])
		return ok
	}
	return matchIgnoreSegments(r.parts, sub)
}

func matchIgnoreSegments(pattern, parts []string) bool {
	i, j, star, retry := 0, 0, -1, 0
	for j < len(parts) {
		if i < len(pattern) {
			if pattern[i] == "**" {
				star, retry = i, j
				i++
				continue
			}
			if ok, _ := path.Match(pattern[i], parts[j]); ok {
				i++
				j++
				continue
			}
		}
		if star < 0 {
			return false
		}
		retry++
		i, j = star+1, retry
	}
	for i < len(pattern) && pattern[i] == "**" {
		i++
	}
	return i == len(pattern)
}
