// Package plugins implements MTE's native plugin manifest parsing, validation,
// installation, global enable state management, context matching, and command
// argument template expansion.
package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mte/internal/languages"
	"mte/internal/osutil"
)

const (
	ManifestFileName = "plugin.json"
	PluginsDirName   = "plugins"
	StateFileName    = "plugins.json"

	MaxManifestBytes     = 512 << 10 // 512 KiB
	MaxAssetFileBytes    = 256 << 10 // 256 KiB (themes, languages, snippets)
	MaxLocaleFileBytes   = 4 << 20   // 4 MiB
	MaxIconArchiveBytes  = 64 << 20  // 64 MiB
	MaxInstallTotalBytes = 128 << 20 // 128 MiB
	MaxInstallFileCount  = 4096
)

var (
	pluginIDPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*(\.[a-z0-9][a-z0-9_-]*)+$`)
	commandIDPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	programNamePattern = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)
	envVarKeyPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// LocalizedText accepts either a plain JSON string or a locale-to-string map
// such as {"zh-Hans": "运行文件", "en": "Run File"}.
type LocalizedText struct {
	Plain  string
	Values map[string]string
}

// NewLocalizedText wraps a plain string.
func NewLocalizedText(s string) LocalizedText {
	return LocalizedText{Plain: s}
}

// IsEmpty reports whether no non-empty text is present.
func (t LocalizedText) IsEmpty() bool {
	if strings.TrimSpace(t.Plain) != "" {
		return false
	}
	for _, v := range t.Values {
		if strings.TrimSpace(v) != "" {
			return false
		}
	}
	return true
}

// Resolve picks the best translation for locale, falling back to base
// language, "en", "zh-Hans", and finally the first sorted key.
func (t LocalizedText) Resolve(locale string) string {
	if len(t.Values) == 0 {
		return t.Plain
	}
	loc := strings.TrimSpace(strings.ReplaceAll(locale, "_", "-"))
	if loc != "" {
		if v := lookupLocaleMap(t.Values, loc); v != "" {
			return v
		}
		lower := strings.ToLower(loc)
		if strings.HasPrefix(lower, "zh") {
			if strings.Contains(lower, "hant") || strings.Contains(lower, "tw") || strings.Contains(lower, "hk") || strings.Contains(lower, "mo") {
				if v := lookupLocaleMap(t.Values, "zh-Hant"); v != "" {
					return v
				}
			}
			if v := lookupLocaleMap(t.Values, "zh-Hans"); v != "" {
				return v
			}
			if v := lookupLocaleMap(t.Values, "zh"); v != "" {
				return v
			}
		}
		if base, _, ok := strings.Cut(loc, "-"); ok && base != "" {
			if v := lookupLocaleMap(t.Values, base); v != "" {
				return v
			}
		}
	}
	for _, fb := range []string{"en", "zh-Hans"} {
		if v := lookupLocaleMap(t.Values, fb); v != "" {
			return v
		}
	}
	keys := make([]string, 0, len(t.Values))
	for k := range t.Values {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if v := strings.TrimSpace(t.Values[k]); v != "" {
			return v
		}
	}
	return t.Plain
}

func lookupLocaleMap(m map[string]string, target string) string {
	if v := strings.TrimSpace(m[target]); v != "" {
		return v
	}
	for k, v := range m {
		if strings.EqualFold(strings.ReplaceAll(k, "_", "-"), target) && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// AllTexts returns all distinct non-empty localized variants for search aliases.
func (t LocalizedText) AllTexts() []string {
	if len(t.Values) == 0 {
		if s := strings.TrimSpace(t.Plain); s != "" {
			return []string{s}
		}
		return nil
	}
	keys := make([]string, 0, len(t.Values))
	for k := range t.Values {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []string
	for _, k := range keys {
		v := strings.TrimSpace(t.Values[k])
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (t *LocalizedText) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*t = LocalizedText{}
		return nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*t = LocalizedText{Plain: s}
		return nil
	}
	if strings.HasPrefix(trimmed, "{") {
		var m map[string]string
		if err := json.Unmarshal(data, &m); err != nil {
			return err
		}
		*t = LocalizedText{Values: m}
		return nil
	}
	return fmt.Errorf("localized text must be a string or object")
}

func (t LocalizedText) MarshalJSON() ([]byte, error) {
	if len(t.Values) > 0 {
		return json.Marshal(t.Values)
	}
	return json.Marshal(t.Plain)
}

// Manifest is the schema of plugin.json.
type Manifest struct {
	ID          string        `json:"id"`
	Name        LocalizedText `json:"name"`
	Version     string        `json:"version"`
	Description LocalizedText `json:"description,omitempty"`
	Author      string        `json:"author,omitempty"`
	MinVersion  string        `json:"minVersion,omitempty"`
	OS          []string      `json:"os,omitempty"`
	Contributes Contributes   `json:"contributes,omitempty"`
}

// Contributes declares all extension points provided by a plugin.
type Contributes struct {
	Themes          []ThemeContribution        `json:"themes,omitempty"`
	IconThemes      []IconThemeContribution    `json:"iconThemes,omitempty"`
	Languages       []LanguageContribution     `json:"languages,omitempty"`
	Localizations   []LocalizationContribution `json:"localizations,omitempty"`
	Snippets        []SnippetContribution      `json:"snippets,omitempty"`
	Keywords        map[string][]string        `json:"keywords,omitempty"`
	LanguageServers []LSPContribution          `json:"languageServers,omitempty"`
	Formatters      []FormatterContribution    `json:"formatters,omitempty"`
	Fixers          []FormatterContribution    `json:"fixers,omitempty"`
	Inputs          []InputContribution        `json:"inputs,omitempty"`
	Commands        []CommandContribution      `json:"commands,omitempty"`
	Menus           []MenuContribution         `json:"menus,omitempty"`
	Buttons         []ButtonContribution       `json:"buttons,omitempty"`
	Keybindings     map[string][]string        `json:"keybindings,omitempty"`
}

type ThemeContribution struct {
	Path  string        `json:"path"`
	ID    string        `json:"id,omitempty"`
	Label LocalizedText `json:"label,omitempty"`
}

type IconThemeContribution struct {
	ID    string        `json:"id"`
	Label LocalizedText `json:"label,omitempty"`
	Path  string        `json:"path"`
}

type LanguageContribution struct {
	Path string `json:"path,omitempty"`
	languages.UserLanguageConfig
}

type LocalizationContribution struct {
	Locale   string `json:"locale"`
	Label    string `json:"label,omitempty"`
	Fallback string `json:"fallback,omitempty"`
	Path     string `json:"path"`
}

type SnippetContribution struct {
	Path     string `json:"path,omitempty"`
	Language string `json:"language,omitempty"`
	Prefix   string `json:"prefix,omitempty"`
	Body     string `json:"body,omitempty"`
}

type ProcessOverride struct {
	Command []string          `json:"command,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Shell   *bool             `json:"shell,omitempty"`
}

type InstallWay struct {
	Via     string   `json:"via"`
	Command []string `json:"command"`
	OS      []string `json:"os,omitempty"`
}

type LSPContribution struct {
	Name        string                     `json:"name"`
	Command     []string                   `json:"command"`
	Languages   []string                   `json:"languages"`
	Section     string                     `json:"section,omitempty"`
	RootMarkers []string                   `json:"rootMarkers,omitempty"`
	LocalPaths  []string                   `json:"localPaths,omitempty"`
	Auto        *bool                      `json:"auto,omitempty"`
	Auxiliary   bool                       `json:"auxiliary,omitempty"`
	VersionArgs []string                   `json:"versionArgs,omitempty"`
	InitOptions map[string]any             `json:"initOptions,omitempty"`
	Settings    map[string]any             `json:"settings,omitempty"`
	Env         map[string]string          `json:"env,omitempty"`
	InstallWays []InstallWay               `json:"installWays,omitempty"`
	OSOverrides map[string]ProcessOverride `json:"osOverrides,omitempty"`
}

// EffectiveAuto reports whether this LSP server participates in automatic primary selection.
func (c LSPContribution) EffectiveAuto() bool {
	if c.Auto != nil {
		return *c.Auto
	}
	return !c.Auxiliary
}

// ResolvedForOS applies any osOverrides entry for goos.
func (c LSPContribution) ResolvedForOS(goos string) LSPContribution {
	out := c
	out.Command = slices.Clone(c.Command)
	out.Env = maps.Clone(c.Env)
	if ov, ok := c.OSOverrides[goos]; ok {
		if len(ov.Command) > 0 {
			out.Command = slices.Clone(ov.Command)
		}
		if len(ov.Env) > 0 {
			if out.Env == nil {
				out.Env = make(map[string]string, len(ov.Env))
			}
			maps.Copy(out.Env, ov.Env)
		}
	}
	return out
}

type FormatterContribution struct {
	Name           string                     `json:"name"`
	Command        []string                   `json:"command"`
	Languages      []string                   `json:"languages"`
	ConfigMarkers  []string                   `json:"configMarkers,omitempty"`
	PackageJSONKey string                     `json:"packageJSONKey,omitempty"`
	PyprojectMark  string                     `json:"pyprojectMark,omitempty"`
	LocalPaths     []string                   `json:"localPaths,omitempty"`
	RootMarkers    []string                   `json:"rootMarkers,omitempty"`
	Env            map[string]string          `json:"env,omitempty"`
	OSOverrides    map[string]ProcessOverride `json:"osOverrides,omitempty"`
}

// ResolvedForOS applies any osOverrides entry for goos.
func (c FormatterContribution) ResolvedForOS(goos string) FormatterContribution {
	out := c
	out.Command = slices.Clone(c.Command)
	out.Env = maps.Clone(c.Env)
	if ov, ok := c.OSOverrides[goos]; ok {
		if len(ov.Command) > 0 {
			out.Command = slices.Clone(ov.Command)
		}
		if len(ov.Env) > 0 {
			if out.Env == nil {
				out.Env = make(map[string]string, len(ov.Env))
			}
			maps.Copy(out.Env, ov.Env)
		}
	}
	return out
}

type InputOption struct {
	Value  string        `json:"value"`
	Label  LocalizedText `json:"label,omitempty"`
	Detail LocalizedText `json:"detail,omitempty"`
}

func (o *InputOption) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*o = InputOption{Value: s, Label: NewLocalizedText(s)}
		return nil
	}
	type raw InputOption
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	*o = InputOption(r)
	if o.Label.IsEmpty() {
		o.Label = NewLocalizedText(o.Value)
	}
	return nil
}

type InputContribution struct {
	Key         string        `json:"key"`
	Title       LocalizedText `json:"title"`
	Placeholder LocalizedText `json:"placeholder,omitempty"`
	Default     string        `json:"default,omitempty"`
	Options     []InputOption `json:"options,omitempty"`
}

type CommandContribution struct {
	ID          string                     `json:"id"`
	Title       LocalizedText              `json:"title"`
	Command     []string                   `json:"command"`
	Cwd         string                     `json:"cwd,omitempty"`
	Env         map[string]string          `json:"env,omitempty"`
	RunIn       string                     `json:"runIn,omitempty"` // "terminal" (default) or "background"
	Save        string                     `json:"save,omitempty"`  // "none" (default), "file", or "all"
	Shell       bool                       `json:"shell,omitempty"`
	When        *WhenCondition             `json:"when,omitempty"`
	OSOverrides map[string]ProcessOverride `json:"osOverrides,omitempty"`
}

// ResolvedForOS applies any osOverrides entry for goos.
func (c CommandContribution) ResolvedForOS(goos string) CommandContribution {
	out := c
	out.Command = slices.Clone(c.Command)
	out.Env = maps.Clone(c.Env)
	if ov, ok := c.OSOverrides[goos]; ok {
		if len(ov.Command) > 0 {
			out.Command = slices.Clone(ov.Command)
		}
		if ov.Cwd != "" {
			out.Cwd = ov.Cwd
		}
		if len(ov.Env) > 0 {
			if out.Env == nil {
				out.Env = make(map[string]string, len(ov.Env))
			}
			maps.Copy(out.Env, ov.Env)
		}
		if ov.Shell != nil {
			out.Shell = *ov.Shell
		}
	}
	if out.RunIn == "" {
		out.RunIn = "terminal"
	}
	if out.Save == "" {
		out.Save = "none"
	}
	return out
}

type MenuContribution struct {
	Command   string         `json:"command"`
	Locations []string       `json:"locations"` // "editor", "explorerFile", "explorerDir", "tab", "git"
	When      *WhenCondition `json:"when,omitempty"`
}

type ButtonContribution struct {
	Command  string         `json:"command"`
	Location string         `json:"location"` // "tabBar" or "statusBar"
	Icon     string         `json:"icon,omitempty"`
	Title    LocalizedText  `json:"title,omitempty"`
	When     *WhenCondition `json:"when,omitempty"`
}

// ProgramRequirement identifies an external executable required by a plugin
// entry, automatically extracted from languageServers/formatters/fixers/commands.
type ProgramRequirement struct {
	Program string `json:"program"`
	Shell   bool   `json:"shell,omitempty"`
}

// FullCommandID returns MTE's canonical command ID for a plugin command.
func FullCommandID(pluginID, commandID string) string {
	return "plugin." + pluginID + "." + commandID
}

// ParseManifest parses and statically validates plugin.json bytes (without
// checking files on disk).
func ParseManifest(data []byte) (Manifest, error) {
	if len(data) > MaxManifestBytes {
		return Manifest{}, fmt.Errorf("plugin.json exceeds %d byte limit", MaxManifestBytes)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse plugin.json: %w", err)
	}
	if err := ValidateManifest(&m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// ReadManifestFile reads and validates plugin.json inside pluginDir.
func ReadManifestFile(pluginDir string) (Manifest, error) {
	manifestPath, err := SafeRelPath(pluginDir, ManifestFileName)
	if err != nil {
		return Manifest{}, err
	}
	data, err := readBoundedFile(manifestPath, MaxManifestBytes)
	if err != nil {
		return Manifest{}, err
	}
	return ParseManifest(data)
}

// ValidateManifest checks manifest structure, ID format, OS values, and internal
// cross-references.
func ValidateManifest(m *Manifest) error {
	if m == nil {
		return errors.New("nil manifest")
	}
	m.ID = strings.TrimSpace(m.ID)
	if !IsValidPluginID(m.ID) {
		return fmt.Errorf("invalid plugin id %q (must match publisher.name and not start with mte.)", m.ID)
	}
	if m.Name.IsEmpty() {
		return fmt.Errorf("plugin %q: name is required", m.ID)
	}
	m.Version = strings.TrimSpace(m.Version)
	if m.Version == "" {
		return fmt.Errorf("plugin %q: version is required", m.ID)
	}
	if _, err := parseSemver(m.Version); err != nil {
		return fmt.Errorf("plugin %q: invalid version %q: %w", m.ID, m.Version, err)
	}
	if m.MinVersion = strings.TrimSpace(m.MinVersion); m.MinVersion != "" {
		if _, err := parseSemver(m.MinVersion); err != nil {
			return fmt.Errorf("plugin %q: invalid minVersion %q: %w", m.ID, m.MinVersion, err)
		}
	}
	for _, goos := range m.OS {
		if !isValidOS(goos) {
			return fmt.Errorf("plugin %q: unsupported os %q", m.ID, goos)
		}
	}

	c := &m.Contributes
	for i := range c.Themes {
		c.Themes[i].ID = strings.TrimSpace(c.Themes[i].ID)
		c.Themes[i].Path = strings.TrimSpace(c.Themes[i].Path)
		if err := validateRelSyntax(c.Themes[i].Path); err != nil {
			return fmt.Errorf("plugin %q: themes[%d].path: %w", m.ID, i, err)
		}
	}
	for i := range c.IconThemes {
		c.IconThemes[i].ID = strings.TrimSpace(c.IconThemes[i].ID)
		c.IconThemes[i].Path = strings.TrimSpace(c.IconThemes[i].Path)
		if c.IconThemes[i].ID == "" {
			return fmt.Errorf("plugin %q: iconThemes[%d].id is required", m.ID, i)
		}
		if err := validateRelSyntax(c.IconThemes[i].Path); err != nil {
			return fmt.Errorf("plugin %q: iconThemes[%d].path: %w", m.ID, i, err)
		}
	}
	for i := range c.Languages {
		c.Languages[i].Path = strings.TrimSpace(c.Languages[i].Path)
		c.Languages[i].Name = strings.TrimSpace(c.Languages[i].Name)
		if c.Languages[i].Path != "" {
			if err := validateRelSyntax(c.Languages[i].Path); err != nil {
				return fmt.Errorf("plugin %q: languages[%d].path: %w", m.ID, i, err)
			}
		} else if c.Languages[i].Name == "" {
			return fmt.Errorf("plugin %q: languages[%d] requires path or inline name", m.ID, i)
		}
	}
	for i := range c.Localizations {
		c.Localizations[i].Locale = strings.TrimSpace(c.Localizations[i].Locale)
		c.Localizations[i].Path = strings.TrimSpace(c.Localizations[i].Path)
		if c.Localizations[i].Locale == "" {
			return fmt.Errorf("plugin %q: localizations[%d].locale is required", m.ID, i)
		}
		if err := validateRelSyntax(c.Localizations[i].Path); err != nil {
			return fmt.Errorf("plugin %q: localizations[%d].path: %w", m.ID, i, err)
		}
	}
	for i := range c.Snippets {
		c.Snippets[i].Path = strings.TrimSpace(c.Snippets[i].Path)
		if c.Snippets[i].Path != "" {
			if err := validateRelSyntax(c.Snippets[i].Path); err != nil {
				return fmt.Errorf("plugin %q: snippets[%d].path: %w", m.ID, i, err)
			}
		} else if strings.TrimSpace(c.Snippets[i].Prefix) == "" || strings.TrimSpace(c.Snippets[i].Body) == "" {
			return fmt.Errorf("plugin %q: snippets[%d] requires path or inline prefix/body", m.ID, i)
		}
	}
	for i := range c.LanguageServers {
		srv := &c.LanguageServers[i]
		srv.Name = strings.TrimSpace(srv.Name)
		if err := validateContributionName(srv.Name); err != nil {
			return fmt.Errorf("plugin %q: languageServers[%d].name: %w", m.ID, i, err)
		}
		if len(srv.Command) == 0 {
			return fmt.Errorf("plugin %q: languageServers[%d].command is required", m.ID, i)
		}
		if err := ValidateProgramName(srv.Command[0]); err != nil {
			return fmt.Errorf("plugin %q: languageServers[%d].command[0]: %w", m.ID, i, err)
		}
		if len(srv.Languages) == 0 {
			return fmt.Errorf("plugin %q: languageServers[%d].languages is required", m.ID, i)
		}
		if err := validatePluginEnvMap(srv.Env); err != nil {
			return fmt.Errorf("plugin %q: languageServers[%d].env: %w", m.ID, i, err)
		}
		for j, rel := range srv.LocalPaths {
			if err := validateRelSyntax(rel); err != nil {
				return fmt.Errorf("plugin %q: languageServers[%d].localPaths[%d]: %w", m.ID, i, j, err)
			}
		}
		for j, rel := range srv.RootMarkers {
			if err := validateRelSyntax(rel); err != nil {
				return fmt.Errorf("plugin %q: languageServers[%d].rootMarkers[%d]: %w", m.ID, i, j, err)
			}
		}
		for j, way := range srv.InstallWays {
			if strings.TrimSpace(way.Via) == "" || len(way.Command) == 0 {
				return fmt.Errorf("plugin %q: languageServers[%d].installWays[%d] requires via and command", m.ID, i, j)
			}
			if err := ValidateProgramName(way.Via); err != nil {
				return fmt.Errorf("plugin %q: languageServers[%d].installWays[%d].via: %w", m.ID, i, j, err)
			}
			if err := ValidateProgramName(way.Command[0]); err != nil {
				return fmt.Errorf("plugin %q: languageServers[%d].installWays[%d].command[0]: %w", m.ID, i, j, err)
			}
			for _, goos := range way.OS {
				if !isValidOS(goos) {
					return fmt.Errorf("plugin %q: languageServers[%d].installWays[%d]: unsupported os %q", m.ID, i, j, goos)
				}
			}
		}
		for k, ov := range srv.OSOverrides {
			if !isValidOS(k) {
				return fmt.Errorf("plugin %q: languageServers[%d].osOverrides[%q]: unsupported os", m.ID, i, k)
			}
			if len(ov.Command) > 0 {
				if err := ValidateProgramName(ov.Command[0]); err != nil {
					return fmt.Errorf("plugin %q: languageServers[%d].osOverrides[%q].command[0]: %w", m.ID, i, k, err)
				}
			}
			if err := validatePluginEnvMap(ov.Env); err != nil {
				return fmt.Errorf("plugin %q: languageServers[%d].osOverrides[%q].env: %w", m.ID, i, k, err)
			}
		}
	}
	validateFormatters := func(field string, list []FormatterContribution) error {
		for i := range list {
			f := &list[i]
			f.Name = strings.TrimSpace(f.Name)
			if err := validateContributionName(f.Name); err != nil {
				return fmt.Errorf("plugin %q: %s[%d].name: %w", m.ID, field, i, err)
			}
			if len(f.Command) == 0 {
				return fmt.Errorf("plugin %q: %s[%d].command is required", m.ID, field, i)
			}
			if err := ValidateProgramName(f.Command[0]); err != nil {
				return fmt.Errorf("plugin %q: %s[%d].command[0]: %w", m.ID, field, i, err)
			}
			if len(f.Languages) == 0 {
				return fmt.Errorf("plugin %q: %s[%d].languages is required", m.ID, field, i)
			}
			if err := validatePluginEnvMap(f.Env); err != nil {
				return fmt.Errorf("plugin %q: %s[%d].env: %w", m.ID, field, i, err)
			}
			for j, rel := range f.LocalPaths {
				if err := validateRelSyntax(rel); err != nil {
					return fmt.Errorf("plugin %q: %s[%d].localPaths[%d]: %w", m.ID, field, i, j, err)
				}
			}
			for j, rel := range f.RootMarkers {
				if err := validateRelSyntax(rel); err != nil {
					return fmt.Errorf("plugin %q: %s[%d].rootMarkers[%d]: %w", m.ID, field, i, j, err)
				}
			}
			for j, rel := range f.ConfigMarkers {
				if err := validateRelSyntax(rel); err != nil {
					return fmt.Errorf("plugin %q: %s[%d].configMarkers[%d]: %w", m.ID, field, i, j, err)
				}
			}
			for k, ov := range f.OSOverrides {
				if !isValidOS(k) {
					return fmt.Errorf("plugin %q: %s[%d].osOverrides[%q]: unsupported os", m.ID, field, i, k)
				}
				if len(ov.Command) > 0 {
					if err := ValidateProgramName(ov.Command[0]); err != nil {
						return fmt.Errorf("plugin %q: %s[%d].osOverrides[%q].command[0]: %w", m.ID, field, i, k, err)
					}
				}
				if err := validatePluginEnvMap(ov.Env); err != nil {
					return fmt.Errorf("plugin %q: %s[%d].osOverrides[%q].env: %w", m.ID, field, i, k, err)
				}
			}
		}
		return nil
	}
	if err := validateFormatters("formatters", c.Formatters); err != nil {
		return err
	}
	if err := validateFormatters("fixers", c.Fixers); err != nil {
		return err
	}

	inputKeys := make(map[string]bool, len(c.Inputs))
	for i := range c.Inputs {
		key := strings.TrimSpace(c.Inputs[i].Key)
		if key == "" || !commandIDPattern.MatchString(key) {
			return fmt.Errorf("plugin %q: inputs[%d].key %q is invalid", m.ID, i, c.Inputs[i].Key)
		}
		if inputKeys[key] {
			return fmt.Errorf("plugin %q: duplicate input key %q", m.ID, key)
		}
		c.Inputs[i].Key = key
		inputKeys[key] = true
	}

	cmdIDs := make(map[string]bool, len(c.Commands))
	for i := range c.Commands {
		cmd := &c.Commands[i]
		id := strings.TrimSpace(cmd.ID)
		if !commandIDPattern.MatchString(id) {
			return fmt.Errorf("plugin %q: commands[%d].id %q is invalid", m.ID, i, cmd.ID)
		}
		if cmdIDs[id] {
			return fmt.Errorf("plugin %q: duplicate command id %q", m.ID, id)
		}
		cmd.ID = id
		if cmd.Title.IsEmpty() {
			return fmt.Errorf("plugin %q: commands[%d].title is required", m.ID, i)
		}
		if len(cmd.Command) == 0 {
			return fmt.Errorf("plugin %q: commands[%d].command is required", m.ID, i)
		}
		if err := ValidateProgramName(cmd.Command[0]); err != nil {
			return fmt.Errorf("plugin %q: commands[%d].command[0]: %w", m.ID, i, err)
		}
		if err := validatePluginEnvMap(cmd.Env); err != nil {
			return fmt.Errorf("plugin %q: commands[%d].env: %w", m.ID, i, err)
		}
		switch cmd.RunIn {
		case "", "terminal", "background":
		default:
			return fmt.Errorf("plugin %q: commands[%d].runIn %q must be terminal or background", m.ID, i, cmd.RunIn)
		}
		switch cmd.Save {
		case "", "none", "file", "all":
		default:
			return fmt.Errorf("plugin %q: commands[%d].save %q must be none, file, or all", m.ID, i, cmd.Save)
		}
		for k, ov := range cmd.OSOverrides {
			if !isValidOS(k) {
				return fmt.Errorf("plugin %q: commands[%d].osOverrides[%q]: unsupported os", m.ID, i, k)
			}
			if len(ov.Command) > 0 {
				if err := ValidateProgramName(ov.Command[0]); err != nil {
					return fmt.Errorf("plugin %q: commands[%d].osOverrides[%q].command[0]: %w", m.ID, i, k, err)
				}
			}
			if err := validatePluginEnvMap(ov.Env); err != nil {
				return fmt.Errorf("plugin %q: commands[%d].osOverrides[%q].env: %w", m.ID, i, k, err)
			}
			for _, inpKey := range ExtractInputKeys(ov.Command, ov.Cwd, ov.Env) {
				if !inputKeys[inpKey] {
					return fmt.Errorf("plugin %q: commands[%d].osOverrides[%q] references undeclared input %q", m.ID, i, k, inpKey)
				}
			}
		}
		for _, k := range ExtractInputKeys(cmd.Command, cmd.Cwd, cmd.Env) {
			if !inputKeys[k] {
				return fmt.Errorf("plugin %q: commands[%d] references undeclared input %q", m.ID, i, k)
			}
		}
		if err := validateWhenCondition(cmd.When); err != nil {
			return fmt.Errorf("plugin %q: commands[%d].when: %w", m.ID, i, err)
		}
		cmdIDs[id] = true
	}

	for i := range c.Menus {
		menu := &c.Menus[i]
		menu.Command = strings.TrimSpace(menu.Command)
		if !cmdIDs[menu.Command] {
			return fmt.Errorf("plugin %q: menus[%d] references unknown command %q", m.ID, i, menu.Command)
		}
		if len(menu.Locations) == 0 {
			return fmt.Errorf("plugin %q: menus[%d].locations is required", m.ID, i)
		}
		for _, locName := range menu.Locations {
			switch locName {
			case "editor", "explorerFile", "explorerDir", "tab", "git":
			default:
				return fmt.Errorf("plugin %q: menus[%d] has unsupported location %q", m.ID, i, locName)
			}
		}
		if err := validateWhenCondition(menu.When); err != nil {
			return fmt.Errorf("plugin %q: menus[%d].when: %w", m.ID, i, err)
		}
	}

	for i := range c.Buttons {
		btn := &c.Buttons[i]
		btn.Command = strings.TrimSpace(btn.Command)
		btn.Icon = strings.TrimSpace(btn.Icon)
		if !cmdIDs[btn.Command] {
			return fmt.Errorf("plugin %q: buttons[%d] references unknown command %q", m.ID, i, btn.Command)
		}
		switch btn.Location {
		case "tabBar", "statusBar":
		default:
			return fmt.Errorf("plugin %q: buttons[%d] has unsupported location %q", m.ID, i, btn.Location)
		}
		if strings.HasSuffix(strings.ToLower(btn.Icon), ".svg") {
			if err := validateRelSyntax(btn.Icon); err != nil {
				return fmt.Errorf("plugin %q: buttons[%d].icon: %w", m.ID, i, err)
			}
		}
		if err := validateWhenCondition(btn.When); err != nil {
			return fmt.Errorf("plugin %q: buttons[%d].when: %w", m.ID, i, err)
		}
	}

	for cmdID := range c.Keybindings {
		if !cmdIDs[cmdID] {
			return fmt.Errorf("plugin %q: keybindings references unknown command %q", m.ID, cmdID)
		}
	}
	return nil
}

// IsValidPluginID checks publisher.name format and rejects reserved mte.* IDs.
func IsValidPluginID(id string) bool {
	if !pluginIDPattern.MatchString(id) {
		return false
	}
	return !strings.HasPrefix(id, "mte.")
}

// ValidateProgramName ensures command[0] is a static bare executable name:
// no template placeholders ({...}), no path separators, no Windows drive
// prefixes (:), no whitespace/shell metacharacters, no relative traversal,
// and no home-tilde expansion.
func ValidateProgramName(prog string) error {
	if prog == "" || prog != strings.TrimSpace(prog) {
		return fmt.Errorf("executable %q must not be empty or have surrounding whitespace", prog)
	}
	if strings.ContainsRune(prog, '\x00') || strings.ContainsAny(prog, "\r\n") {
		return errors.New("executable name contains control characters")
	}
	if strings.ContainsAny(prog, "{}") {
		return fmt.Errorf("executable %q must not contain template placeholders", prog)
	}
	if strings.ContainsAny(prog, "/\\:") || strings.HasPrefix(prog, "~") || strings.HasPrefix(prog, "-") || prog == "." || prog == ".." {
		return fmt.Errorf("executable %q must be a bare program name without path separators", prog)
	}
	if !programNamePattern.MatchString(prog) {
		return fmt.Errorf("executable %q contains disallowed characters", prog)
	}
	return nil
}

func validateWhenCondition(w *WhenCondition) error {
	if w == nil {
		return nil
	}
	for _, goos := range w.OS {
		if !isValidOS(goos) {
			return fmt.Errorf("unsupported os %q", goos)
		}
	}
	for i, rel := range w.ProjectFiles {
		if err := validateRelSyntax(rel); err != nil {
			return fmt.Errorf("projectFiles[%d]: %w", i, err)
		}
	}
	return nil
}

func validateContributionName(name string) error {
	n := strings.TrimSpace(name)
	if n == "" {
		return errors.New("name is required")
	}
	if strings.ContainsRune(n, '\x00') || strings.ContainsAny(n, "\r\n") {
		return errors.New("name contains control characters")
	}
	if strings.ContainsAny(n, "/\\") || n == "." || n == ".." {
		return fmt.Errorf("name %q must not contain path separators", n)
	}
	return nil
}

// IsBlockedPluginEnvVar reports whether key is invalid (e.g. contains "=",
// NUL, whitespace, or non-identifier characters) or is a loader, PATH, or
// runtime execution-hijacking environment variable that plugins must not override.
func IsBlockedPluginEnvVar(key string) bool {
	if !envVarKeyPattern.MatchString(key) {
		return true
	}
	upper := strings.ToUpper(key)
	for _, prefix := range []string{
		"LD_", "DYLD_", "BASH_FUNC_",
		"NPM_CONFIG_", "CARGO_TARGET_", "LUA_INIT",
		"CORECLR_", "COR_PROFILER", "DOTNET_STARTUP",
	} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	switch upper {
	case "PATH", "PATHEXT", "IFS", "ENV", "BASH_ENV", "PROMPT_COMMAND",
		"SHELLOPTS", "PS4", "CDPATH", "GLOBIGNORE", "ZDOTDIR", "FPATH", "SHELL",
		"HOME", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA",
		"USERPROFILE", "HOMEDRIVE", "HOMEPATH", "PSMODULEPATH",
		"EDITOR", "VISUAL", "PAGER", "LESSOPEN", "LESSCLOSE",
		"NODE_OPTIONS", "NODE_PATH",
		"PYTHONSTARTUP", "PYTHONPATH", "PYTHONHOME", "PYTHONUSERBASE",
		"RUBYOPT", "RUBYLIB", "PERL5OPT", "PERL5LIB", "PERLLIB", "PERL5DB",
		"PHPRC", "PHP_INI_SCAN_DIR",
		"JAVA_TOOL_OPTIONS", "_JAVA_OPTIONS", "JDK_JAVA_OPTIONS", "JAVA_OPTS",
		"LUA_PATH", "LUA_CPATH", "GCONV_PATH",
		"RUSTC_WRAPPER", "CARGO_BUILD_RUSTC_WRAPPER", "RUSTFLAGS", "CARGO_HOME",
		"GIT_SSH", "GIT_SSH_COMMAND", "GIT_EXEC_PATH", "GIT_TEMPLATE_DIR",
		"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM",
		"GIT_EXTERNAL_DIFF", "GIT_EDITOR", "GIT_SEQUENCE_EDITOR", "GIT_PAGER", "GIT_PROXY_COMMAND",
		"GIT_ASKPASS", "SSH_ASKPASS",
		"GOENV", "GOFLAGS", "GOTOOLCHAIN", "GOROOT", "GOPATH", "GOBIN", "CGO_CFLAGS", "CGO_LDFLAGS",
		"CC", "CXX", "COMSPEC", "SYSTEMROOT", "WINDIR", "OPENSSL_CONF":
		return true
	}
	return false
}

// SanitizePluginEnv returns a copy of env with blocked loader/hijack variables removed.
func SanitizePluginEnv(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for k, v := range env {
		if IsBlockedPluginEnvVar(k) {
			continue
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func validatePluginEnvMap(env map[string]string) error {
	for k := range env {
		if IsBlockedPluginEnvVar(k) {
			return fmt.Errorf("environment variable %q is restricted for security", k)
		}
	}
	return nil
}

func isValidOS(goos string) bool {
	switch goos {
	case "darwin", "linux", "windows":
		return true
	default:
		return false
	}
}

// SupportsOS reports whether the manifest supports goos.
func (m Manifest) SupportsOS(goos string) bool {
	if len(m.OS) == 0 || goos == "" {
		return true
	}
	return slices.Contains(m.OS, goos)
}

// RequiredPrograms extracts all external executables declared by the plugin for
// the given goos, deduplicated and sorted.
func (m Manifest) RequiredPrograms(goos string) []ProgramRequirement {
	seen := make(map[ProgramRequirement]bool)
	add := func(prog string, shell bool) {
		prog = strings.TrimSpace(prog)
		if prog == "" {
			return
		}
		req := ProgramRequirement{Program: prog, Shell: shell}
		seen[req] = true
	}
	for _, s := range m.Contributes.LanguageServers {
		res := s.ResolvedForOS(goos)
		if len(res.Command) > 0 {
			add(res.Command[0], false)
		}
		for _, way := range res.InstallWays {
			if len(way.OS) > 0 && goos != "" && !slices.Contains(way.OS, goos) {
				continue
			}
			if len(way.Command) > 0 {
				add(way.Command[0], false)
			}
		}
	}
	for _, f := range m.Contributes.Formatters {
		res := f.ResolvedForOS(goos)
		if len(res.Command) > 0 {
			add(res.Command[0], false)
		}
	}
	for _, f := range m.Contributes.Fixers {
		res := f.ResolvedForOS(goos)
		if len(res.Command) > 0 {
			add(res.Command[0], false)
		}
	}
	for _, cmd := range m.Contributes.Commands {
		res := cmd.ResolvedForOS(goos)
		if len(res.Command) > 0 {
			add(res.Command[0], res.Shell)
		}
	}
	out := make([]ProgramRequirement, 0, len(seen))
	for req := range seen {
		out = append(out, req)
	}
	slices.SortFunc(out, func(a, b ProgramRequirement) int {
		if c := strings.Compare(a.Program, b.Program); c != 0 {
			return c
		}
		if a.Shell == b.Shell {
			return 0
		}
		if a.Shell {
			return 1
		}
		return -1
	})
	return out
}

// SafeRelPath resolves rel inside rootDir and guarantees it cannot escape
// rootDir via absolute paths, ".." traversal, or symlinks.
func SafeRelPath(rootDir, rel string) (string, error) {
	if err := validateRelSyntax(rel); err != nil {
		return "", err
	}
	rootAbs, err := filepath.Abs(rootDir)
	if err != nil {
		return "", err
	}
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(rootReal, filepath.FromSlash(rel))
	if !isWithinDir(joined, rootReal) {
		return "", fmt.Errorf("path %q escapes plugin root", rel)
	}
	targetReal, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", err
	}
	if !isWithinDir(targetReal, rootReal) {
		return "", fmt.Errorf("symlink %q escapes plugin root", rel)
	}
	return targetReal, nil
}

func validateRelSyntax(rel string) error {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return errors.New("path must not be empty")
	}
	if strings.ContainsRune(rel, '\x00') {
		return errors.New("path contains NUL byte")
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") {
		return fmt.Errorf("absolute path %q is not allowed", rel)
	}
	// Reject Windows drive-letter paths (e.g. C:\foo or C:foo) on all platforms.
	if len(rel) >= 2 && rel[1] == ':' && ((rel[0] >= 'a' && rel[0] <= 'z') || (rel[0] >= 'A' && rel[0] <= 'Z')) {
		return fmt.Errorf("drive-qualified path %q is not allowed", rel)
	}
	norm := strings.ReplaceAll(rel, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return fmt.Errorf("path traversal %q is not allowed", rel)
		}
	}
	return nil
}

func isWithinDir(target, root string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func readBoundedFile(path string, limit int64) ([]byte, error) {
	return osutil.ReadRegularFileLimited(path, limit)
}

// CheckMinVersion reports whether appVersion satisfies minVersion.
// Empty appVersion or empty minVersion is always compatible.
func CheckMinVersion(appVersion, minVersion string) bool {
	appVersion = strings.TrimSpace(appVersion)
	minVersion = strings.TrimSpace(minVersion)
	if appVersion == "" || minVersion == "" {
		return true
	}
	av, err := parseSemver(appVersion)
	if err != nil {
		return true
	}
	mv, err := parseSemver(minVersion)
	if err != nil {
		return false
	}
	for i := 0; i < 3; i++ {
		if av[i] != mv[i] {
			return av[i] > mv[i]
		}
	}
	return true
}

func parseSemver(v string) ([3]int, error) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return [3]int{}, fmt.Errorf("expected major.minor.patch")
	}
	var nums [3]int
	for i, p := range parts {
		if p == "" {
			return [3]int{}, fmt.Errorf("empty version component")
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return [3]int{}, fmt.Errorf("invalid version number %q", p)
		}
		nums[i] = n
	}
	return nums, nil
}
