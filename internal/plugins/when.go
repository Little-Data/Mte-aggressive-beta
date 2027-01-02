package plugins

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// WhenCondition declaratively guards plugin commands, menus, and buttons.
type WhenCondition struct {
	Languages    []string `json:"languages,omitempty"`
	Extensions   []string `json:"extensions,omitempty"`
	FileNames    []string `json:"fileNames,omitempty"`
	ProjectFiles []string `json:"projectFiles,omitempty"`
	OS           []string `json:"os,omitempty"`
	HasSelection *bool    `json:"hasSelection,omitempty"`
	IsGitRepo    *bool    `json:"isGitRepo,omitempty"`
}

// EvalContext describes the active workbench/editor/target state for WhenCondition.
type EvalContext struct {
	Language          string // Display name, e.g. "Go"
	LanguageID        string // LSP/canonical lowercase ID, e.g. "go"
	FilePath          string
	WorkspaceRoot     string
	OS                string
	HasSelection      bool
	IsGitRepo         bool
	ProjectFileExists func(root, rel string) bool
}

// Matches evaluates cond against ctx. A nil condition always matches.
func (cond *WhenCondition) Matches(ctx EvalContext) bool {
	if cond == nil {
		return true
	}
	if len(cond.OS) > 0 {
		if ctx.OS == "" || !slices.Contains(cond.OS, ctx.OS) {
			return false
		}
	}
	if cond.HasSelection != nil && *cond.HasSelection != ctx.HasSelection {
		return false
	}
	if cond.IsGitRepo != nil && *cond.IsGitRepo != ctx.IsGitRepo {
		return false
	}
	if len(cond.Languages) > 0 {
		matched := false
		for _, lang := range cond.Languages {
			if (ctx.Language != "" && strings.EqualFold(lang, ctx.Language)) ||
				(ctx.LanguageID != "" && strings.EqualFold(lang, ctx.LanguageID)) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(cond.Extensions) > 0 {
		ext := strings.ToLower(filepath.Ext(ctx.FilePath))
		matched := false
		if ext != "" {
			for _, want := range cond.Extensions {
				w := strings.ToLower(strings.TrimSpace(want))
				if w != "" && !strings.HasPrefix(w, ".") {
					w = "." + w
				}
				if ext == w {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}
	if len(cond.FileNames) > 0 {
		base := filepath.Base(ctx.FilePath)
		matched := false
		if ctx.FilePath != "" && base != "" && base != "." {
			for _, want := range cond.FileNames {
				if strings.EqualFold(base, strings.TrimSpace(want)) {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}
	if len(cond.ProjectFiles) > 0 {
		if ctx.WorkspaceRoot == "" {
			return false
		}
		check := ctx.ProjectFileExists
		if check == nil {
			check = defaultProjectFileExists
		}
		matched := false
		for _, marker := range cond.ProjectFiles {
			if check(ctx.WorkspaceRoot, marker) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func defaultProjectFileExists(root, rel string) bool {
	if root == "" || strings.TrimSpace(rel) == "" {
		return false
	}
	if err := validateRelSyntax(rel); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil
}

// ProjectFileCache caches workspace marker file checks with a short TTL so UI
// renders evaluating `when.projectFiles` do not hit disk repeatedly.
type ProjectFileCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	entries map[projectFileKey]projectFileEntry
}

type projectFileKey struct {
	root string
	rel  string
}

type projectFileEntry struct {
	exists  bool
	checked time.Time
}

// NewProjectFileCache constructs a cache with the given TTL (defaults to 3s).
func NewProjectFileCache(ttl time.Duration) *ProjectFileCache {
	if ttl <= 0 {
		ttl = 3 * time.Second
	}
	return &ProjectFileCache{
		ttl:     ttl,
		now:     time.Now,
		entries: make(map[projectFileKey]projectFileEntry),
	}
}

// Exists reports whether rel exists under root, using the cached result when fresh.
func (c *ProjectFileCache) Exists(root, rel string) bool {
	if c == nil {
		return defaultProjectFileExists(root, rel)
	}
	if root == "" || strings.TrimSpace(rel) == "" {
		return false
	}
	if err := validateRelSyntax(rel); err != nil {
		return false
	}
	key := projectFileKey{root: filepath.Clean(root), rel: filepath.ToSlash(strings.TrimSpace(rel))}
	now := c.now()
	c.mu.Lock()
	if ent, ok := c.entries[key]; ok && now.Sub(ent.checked) < c.ttl {
		c.mu.Unlock()
		return ent.exists
	}
	c.mu.Unlock()

	_, err := os.Stat(filepath.Join(key.root, filepath.FromSlash(key.rel)))
	exists := err == nil

	const maxProjectCacheEntries = 512
	c.mu.Lock()
	if len(c.entries) >= maxProjectCacheEntries {
		clear(c.entries)
	}
	c.entries[key] = projectFileEntry{exists: exists, checked: now}
	c.mu.Unlock()
	return exists
}

// Invalidate clears all cached marker entries.
func (c *ProjectFileCache) Invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	clear(c.entries)
	c.mu.Unlock()
}
