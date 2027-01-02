package plugins

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mte/internal/languages"
	"mte/internal/theme"
)

// PluginIconTheme describes a VS Code icon theme contributed by an active plugin.
type PluginIconTheme struct {
	PluginID    string
	ID          string
	Label       string
	DirOrFile   string // Plugin root directory or archive path
	JSONRelPath string // Forward-slash path relative to DirOrFile (for directories)
	IsArchive   bool
}

// PluginLocalization describes a localization pack contributed by an active plugin.
type PluginLocalization struct {
	PluginID string
	Locale   string
	Label    string
	Fallback string
	FilePath string
}

// CollectThemes loads color theme files from all active plugins in registry order.
func (r *Registry) CollectThemes(locale string) ([]theme.File, []error) {
	if r == nil {
		return nil, nil
	}
	var (
		out  []theme.File
		errs []error
	)
	for _, p := range r.EnabledPlugins() {
		for _, tc := range p.Manifest.Contributes.Themes {
			full, err := SafeRelPath(p.Dir, tc.Path)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s theme %s: %w", p.Manifest.ID, tc.Path, err))
				continue
			}
			data, err := readBoundedFile(full, MaxAssetFileBytes)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s theme %s: %w", p.Manifest.ID, tc.Path, err))
				continue
			}
			f, err := theme.ParseFile(data)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s theme %s: %w", p.Manifest.ID, tc.Path, err))
				continue
			}
			if strings.TrimSpace(tc.ID) != "" {
				f.ID = strings.TrimSpace(tc.ID)
			}
			if strings.TrimSpace(f.ID) == "" {
				f.ID = strings.TrimSuffix(filepath.Base(full), filepath.Ext(full))
			}
			if !tc.Label.IsEmpty() {
				if lbl := tc.Label.Resolve(locale); lbl != "" {
					f.Name = lbl
				}
			}
			if strings.TrimSpace(f.Name) == "" {
				f.Name = f.ID
			}
			if f.Type == "" {
				f.Type = theme.TypeDark
			}
			out = append(out, f)
		}
	}
	return out, errs
}

// CollectIconThemes gathers icon theme entries from all active plugins.
func (r *Registry) CollectIconThemes(locale string) ([]PluginIconTheme, []error) {
	if r == nil {
		return nil, nil
	}
	var (
		out  []PluginIconTheme
		errs []error
	)
	for _, p := range r.EnabledPlugins() {
		for _, ic := range p.Manifest.Contributes.IconThemes {
			full, err := SafeRelPath(p.Dir, ic.Path)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s iconTheme %s: %w", p.Manifest.ID, ic.ID, err))
				continue
			}
			info, err := os.Stat(full)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s iconTheme %s: %w", p.Manifest.ID, ic.ID, err))
				continue
			}
			label := ic.Label.Resolve(locale)
			if strings.TrimSpace(label) == "" {
				label = ic.ID
			}
			ext := strings.ToLower(filepath.Ext(full))
			switch {
			case info.IsDir():
				out = append(out, PluginIconTheme{
					PluginID:  p.Manifest.ID,
					ID:        ic.ID,
					Label:     label,
					DirOrFile: full,
				})
			case ext == ".zip" || ext == ".vsix":
				out = append(out, PluginIconTheme{
					PluginID:  p.Manifest.ID,
					ID:        ic.ID,
					Label:     label,
					DirOrFile: full,
					IsArchive: true,
				})
			default:
				// Single icon-theme JSON file inside the plugin directory: use its
				// containing directory as fs.FS root (or plugin dir with rel path).
				rootReal, err := filepath.EvalSymlinks(p.Dir)
				if err != nil {
					rootReal = p.Dir
				}
				rel, err := filepath.Rel(rootReal, full)
				if err != nil {
					errs = append(errs, fmt.Errorf("plugin %s iconTheme %s: %w", p.Manifest.ID, ic.ID, err))
					continue
				}
				out = append(out, PluginIconTheme{
					PluginID:    p.Manifest.ID,
					ID:          ic.ID,
					Label:       label,
					DirOrFile:   rootReal,
					JSONRelPath: filepath.ToSlash(rel),
				})
			}
		}
	}
	return out, errs
}

// CollectLanguages loads language definitions from all active plugins.
func (r *Registry) CollectLanguages() ([]languages.UserLanguageConfig, []error) {
	if r == nil {
		return nil, nil
	}
	var (
		out  []languages.UserLanguageConfig
		errs []error
	)
	for _, p := range r.EnabledPlugins() {
		for _, lc := range p.Manifest.Contributes.Languages {
			if strings.TrimSpace(lc.Path) == "" {
				if !lc.Disabled && strings.TrimSpace(lc.Name) != "" {
					out = append(out, lc.UserLanguageConfig)
				}
				continue
			}
			full, err := SafeRelPath(p.Dir, lc.Path)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s language %s: %w", p.Manifest.ID, lc.Path, err))
				continue
			}
			data, err := readBoundedFile(full, MaxAssetFileBytes)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s language %s: %w", p.Manifest.ID, lc.Path, err))
				continue
			}
			cfgs, err := ParseLanguageFile(data)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s language %s: %w", p.Manifest.ID, lc.Path, err))
				continue
			}
			for _, c := range cfgs {
				if !c.Disabled {
					out = append(out, c)
				}
			}
		}
	}
	return out, errs
}

// CollectSnippets loads snippet entries from all active plugins.
func (r *Registry) CollectSnippets() ([]SnippetEntry, []error) {
	if r == nil {
		return nil, nil
	}
	var (
		out  []SnippetEntry
		errs []error
	)
	for _, p := range r.EnabledPlugins() {
		for _, sc := range p.Manifest.Contributes.Snippets {
			if strings.TrimSpace(sc.Path) == "" {
				if strings.TrimSpace(sc.Prefix) != "" && strings.TrimSpace(sc.Body) != "" {
					out = append(out, SnippetEntry{
						Language: sc.Language,
						Prefix:   sc.Prefix,
						Body:     sc.Body,
					})
				}
				continue
			}
			full, err := SafeRelPath(p.Dir, sc.Path)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s snippet %s: %w", p.Manifest.ID, sc.Path, err))
				continue
			}
			data, err := readBoundedFile(full, MaxAssetFileBytes)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s snippet %s: %w", p.Manifest.ID, sc.Path, err))
				continue
			}
			entries, err := ParseSnippetFile(data)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s snippet %s: %w", p.Manifest.ID, sc.Path, err))
				continue
			}
			out = append(out, entries...)
		}
	}
	return out, errs
}

// CollectKeywords merges completion keyword contributions from all active plugins.
func (r *Registry) CollectKeywords() map[string][]string {
	if r == nil {
		return nil
	}
	var out map[string][]string
	for _, p := range r.EnabledPlugins() {
		for lang, words := range p.Manifest.Contributes.Keywords {
			if len(words) == 0 {
				continue
			}
			if out == nil {
				out = make(map[string][]string)
			}
			out[lang] = append(out[lang], words...)
		}
	}
	return out
}

// CollectLocalizations gathers localization files contributed by all active plugins.
func (r *Registry) CollectLocalizations() ([]PluginLocalization, []error) {
	if r == nil {
		return nil, nil
	}
	var (
		out  []PluginLocalization
		errs []error
	)
	for _, p := range r.EnabledPlugins() {
		for _, lc := range p.Manifest.Contributes.Localizations {
			full, err := SafeRelPath(p.Dir, lc.Path)
			if err != nil {
				errs = append(errs, fmt.Errorf("plugin %s localization %s: %w", p.Manifest.ID, lc.Locale, err))
				continue
			}
			out = append(out, PluginLocalization{
				PluginID: p.Manifest.ID,
				Locale:   lc.Locale,
				Label:    lc.Label,
				Fallback: lc.Fallback,
				FilePath: full,
			})
		}
	}
	return out, errs
}
