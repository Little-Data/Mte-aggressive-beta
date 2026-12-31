package settings

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"mte/internal/loc"
	"mte/internal/osutil"
	"mte/internal/pathutil"
)

const (
	// DefaultProfileID represents MTE's built-in default profile stored directly
	// at the root of the user config directory.
	DefaultProfileID = ""

	// ProfileBundleVersion is the current portable profile bundle format version.
	ProfileBundleVersion = 1

	// ProfileFileExtension is the default filename suffix for exported profiles.
	ProfileFileExtension = ".mte-profile.json"

	maxProfileBundleBytes = 256 << 10 // 256 KiB
	maxProfileIDLen       = 48
	maxProfileNameLen     = 80
)

// ProfileMeta describes a named user profile stored under <Dir>/profiles/<ID>.
type ProfileMeta struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ProfilesConfig persists the named profile registry, the global active
// profile (for empty / unbound windows), and per-workspace profile bindings.
type ProfilesConfig struct {
	Version    int               `json:"version"`
	Active     string            `json:"active,omitempty"`
	Profiles   []ProfileMeta     `json:"profiles,omitempty"`
	Workspaces map[string]string `json:"workspaces,omitempty"`
}

// ProfileBundle is the portable JSON format used for exporting and importing a
// profile's user settings, custom keybindings, and workbench layout.
// Security policies (workspace trust, LSP approval, format approval), history,
// search history, and session caches are intentionally excluded.
type ProfileBundle struct {
	Version     int              `json:"version"`
	Name        string           `json:"name,omitempty"`
	Settings    map[string]any   `json:"settings,omitempty"`
	Keybindings Keybindings      `json:"keybindings,omitempty"`
	Layout      *WorkbenchLayout `json:"layout,omitempty"`
}

// ProfileImportMode controls whether importing into an existing profile merges
// with or overwrites its current configuration.
type ProfileImportMode int

const (
	ProfileImportMerge ProfileImportMode = iota
	ProfileImportOverwrite
)

// ProfileImportResult summarizes what was applied by an import operation.
type ProfileImportResult struct {
	BundleName       string
	SettingsCount    int
	KeybindingsCount int
	LayoutImported   bool
}

// IsValidProfileID reports whether id is a valid non-empty profile directory ID.
func IsValidProfileID(id string) bool {
	if id == "" || len(id) > maxProfileIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLower && !isDigit {
			return false
		}
		if !isLower && !isDigit && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// Base returns a copy of s targeting the root config directory (Default profile).
func (s Store) Base() Store {
	return Store{Dir: s.Dir}
}

// ForProfile returns a Store scoped to profileID. An empty or invalid ID falls
// back to the Default profile.
func (s Store) ForProfile(profileID string) Store {
	if !IsValidProfileID(profileID) {
		return Store{Dir: s.Dir}
	}
	return Store{Dir: s.Dir, ProfileID: profileID}
}

// ProfileDir returns the directory holding profile-scoped configuration files
// (settings.json, keybindings.json, workbench_layout.json).
func (s Store) ProfileDir() string {
	if s.Dir == "" {
		return ""
	}
	if !IsValidProfileID(s.ProfileID) {
		return s.Dir
	}
	return filepath.Join(s.Dir, "profiles", s.ProfileID)
}

func (s Store) profilesConfigPath() string {
	if s.Dir == "" {
		return ""
	}
	return filepath.Join(s.Dir, "profiles.json")
}

// Clone returns a deep copy of ProfilesConfig.
func (c ProfilesConfig) Clone() ProfilesConfig {
	out := ProfilesConfig{
		Version:  c.Version,
		Active:   c.Active,
		Profiles: append([]ProfileMeta(nil), c.Profiles...),
	}
	if len(c.Workspaces) > 0 {
		out.Workspaces = maps.Clone(c.Workspaces)
	}
	return out
}

// Find returns the metadata for a named profile ID, or false if not found.
func (c ProfilesConfig) Find(id string) (ProfileMeta, bool) {
	for _, p := range c.Profiles {
		if p.ID == id {
			return p, true
		}
	}
	return ProfileMeta{}, false
}

// Has reports whether id is DefaultProfileID or an existing named profile.
func (c ProfilesConfig) Has(id string) bool {
	if id == DefaultProfileID {
		return true
	}
	_, ok := c.Find(id)
	return ok
}

// DisplayName returns the localized name of DefaultProfileID or the named
// profile's stored name.
func (c ProfilesConfig) DisplayName(id string) string {
	if id == DefaultProfileID {
		return loc.ProfileDefault()
	}
	if meta, ok := c.Find(id); ok {
		return meta.Name
	}
	return loc.ProfileDefault()
}

func canonicalWorkspaceKey(root string) string {
	if strings.TrimSpace(root) == "" {
		return ""
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return filepath.Clean(root)
	}
	return pathutil.Spelling(abs)
}

func (c ProfilesConfig) workspaceBinding(root string) (string, bool) {
	key := canonicalWorkspaceKey(root)
	if key == "" || len(c.Workspaces) == 0 {
		return "", false
	}
	if id, ok := c.Workspaces[key]; ok {
		return id, true
	}
	for k, id := range c.Workspaces {
		if pathutil.Same(k, key) {
			return id, true
		}
	}
	return "", false
}

// ResolveWorkspace returns the effective profile ID for workspaceRoot (which
// may be empty for a window without an open folder).
func (c ProfilesConfig) ResolveWorkspace(workspaceRoot string) string {
	if workspaceRoot != "" {
		if id, ok := c.workspaceBinding(workspaceRoot); ok && c.Has(id) {
			return id
		}
	}
	if c.Has(c.Active) {
		return c.Active
	}
	return DefaultProfileID
}

func normalizeProfilesConfig(cfg ProfilesConfig) ProfilesConfig {
	out := ProfilesConfig{Version: 1}
	seenID := make(map[string]bool, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		name := normalizeProfileName(p.Name)
		if !IsValidProfileID(p.ID) || name == "" || seenID[p.ID] {
			continue
		}
		seenID[p.ID] = true
		out.Profiles = append(out.Profiles, ProfileMeta{ID: p.ID, Name: name})
	}
	if cfg.Active != DefaultProfileID && seenID[cfg.Active] {
		out.Active = cfg.Active
	}
	if len(cfg.Workspaces) > 0 {
		ws := make(map[string]string, len(cfg.Workspaces))
		for k, id := range cfg.Workspaces {
			if strings.TrimSpace(k) == "" {
				continue
			}
			if id != DefaultProfileID && !seenID[id] {
				continue
			}
			ws[k] = id
		}
		if len(ws) > 0 {
			out.Workspaces = ws
		}
	}
	return out
}

func normalizeProfileName(name string) string {
	name = strings.TrimSpace(name)
	if len([]rune(name)) > maxProfileNameLen {
		name = string([]rune(name)[:maxProfileNameLen])
	}
	return strings.TrimSpace(name)
}

func isReservedDefaultName(name string) bool {
	if strings.EqualFold(name, "Default") || strings.EqualFold(name, "默认") {
		return true
	}
	return strings.EqualFold(name, loc.ProfileDefault())
}

func validateProfileName(cfg ProfilesConfig, name, ignoreID string) (string, error) {
	name = normalizeProfileName(name)
	if name == "" {
		return "", errors.New(loc.ProfileNameRequired())
	}
	if isReservedDefaultName(name) {
		return "", errors.New(loc.ProfileNameDuplicate(name))
	}
	for _, p := range cfg.Profiles {
		if p.ID != ignoreID && strings.EqualFold(p.Name, name) {
			return "", errors.New(loc.ProfileNameDuplicate(name))
		}
	}
	return name, nil
}

func generateProfileID(name string, existing map[string]bool) string {
	var slug strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			slug.WriteRune(r)
			lastDash = false
		} else if !lastDash && slug.Len() > 0 && (unicode.IsSpace(r) || r == '-' || r == '_') {
			slug.WriteByte('-')
			lastDash = true
		}
		if slug.Len() >= 24 {
			break
		}
	}
	prefix := strings.Trim(slug.String(), "-")
	if prefix == "" {
		prefix = "profile"
	}
	for range 16 {
		var buf [4]byte
		_, _ = rand.Read(buf[:])
		candidate := prefix + "-" + hex.EncodeToString(buf[:])
		if IsValidProfileID(candidate) && !existing[candidate] {
			return candidate
		}
	}
	// Deterministic fallback should crypto/rand somehow collide.
	for i := 1; ; i++ {
		candidate := fmt.Sprintf("%s-%d", prefix, i)
		if IsValidProfileID(candidate) && !existing[candidate] {
			return candidate
		}
	}
}

// LoadProfiles reads <Dir>/profiles.json. Missing files return an empty config
// with only the implicit Default profile.
func (s Store) LoadProfiles() (ProfilesConfig, error) {
	path := s.profilesConfigPath()
	if path == "" {
		return ProfilesConfig{Version: 1}, nil
	}
	data, err := readData(path)
	if os.IsNotExist(err) {
		return ProfilesConfig{Version: 1}, nil
	}
	if err != nil {
		return ProfilesConfig{Version: 1}, err
	}
	var cfg ProfilesConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return ProfilesConfig{Version: 1}, err
	}
	return normalizeProfilesConfig(cfg), nil
}

// SaveProfiles atomically writes <Dir>/profiles.json.
func (s Store) SaveProfiles(cfg ProfilesConfig) error {
	path := s.profilesConfigPath()
	if path == "" {
		return os.ErrInvalid
	}
	return writeJSON(path, normalizeProfilesConfig(cfg))
}

// ResolveProfile loads profiles.json and returns the effective profile ID for
// workspaceRoot together with the loaded ProfilesConfig.
func (s Store) ResolveProfile(workspaceRoot string) (string, ProfilesConfig, error) {
	cfg, err := s.LoadProfiles()
	if err != nil {
		return DefaultProfileID, cfg, err
	}
	return cfg.ResolveWorkspace(workspaceRoot), cfg, nil
}

// CreateProfile registers a new named profile and optionally copies settings,
// keybindings, and layout from copyFromID.
func (s Store) CreateProfile(name string, copyContents bool, copyFromID string) (ProfileMeta, ProfilesConfig, error) {
	if s.Dir == "" {
		return ProfileMeta{}, ProfilesConfig{}, os.ErrInvalid
	}
	cfg, err := s.LoadProfiles()
	if err != nil {
		return ProfileMeta{}, cfg, err
	}
	name, err = validateProfileName(cfg, name, "")
	if err != nil {
		return ProfileMeta{}, cfg, err
	}
	if copyContents && !cfg.Has(copyFromID) {
		return ProfileMeta{}, cfg, errors.New(loc.ProfileNotFound())
	}
	existing := make(map[string]bool, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		existing[p.ID] = true
	}
	meta := ProfileMeta{
		ID:   generateProfileID(name, existing),
		Name: name,
	}
	target := s.ForProfile(meta.ID)
	if err := os.MkdirAll(target.ProfileDir(), 0o700); err != nil {
		return ProfileMeta{}, cfg, err
	}
	if copyContents {
		src := s.ForProfile(copyFromID)
		for _, file := range []string{"settings.json", "keybindings.json", "workbench_layout.json"} {
			data, readErr := readData(filepath.Join(src.ProfileDir(), file))
			if os.IsNotExist(readErr) {
				continue
			}
			if readErr != nil {
				_ = os.RemoveAll(target.ProfileDir())
				return ProfileMeta{}, cfg, readErr
			}
			if writeErr := writeRawFile(filepath.Join(target.ProfileDir(), file), data); writeErr != nil {
				_ = os.RemoveAll(target.ProfileDir())
				return ProfileMeta{}, cfg, writeErr
			}
		}
	}
	cfg.Profiles = append(cfg.Profiles, meta)
	if err := s.SaveProfiles(cfg); err != nil {
		_ = os.RemoveAll(target.ProfileDir())
		return ProfileMeta{}, cfg, err
	}
	return meta, normalizeProfilesConfig(cfg), nil
}

// RenameProfile changes the display name of an existing named profile.
func (s Store) RenameProfile(id, newName string) (ProfileMeta, ProfilesConfig, error) {
	if s.Dir == "" {
		return ProfileMeta{}, ProfilesConfig{}, os.ErrInvalid
	}
	if id == DefaultProfileID {
		return ProfileMeta{}, ProfilesConfig{}, errors.New(loc.ProfileCannotModifyDefault())
	}
	cfg, err := s.LoadProfiles()
	if err != nil {
		return ProfileMeta{}, cfg, err
	}
	idx := -1
	for i, p := range cfg.Profiles {
		if p.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ProfileMeta{}, cfg, errors.New(loc.ProfileNotFound())
	}
	name, err := validateProfileName(cfg, newName, id)
	if err != nil {
		return ProfileMeta{}, cfg, err
	}
	cfg.Profiles[idx].Name = name
	if err := s.SaveProfiles(cfg); err != nil {
		return ProfileMeta{}, cfg, err
	}
	return cfg.Profiles[idx], normalizeProfilesConfig(cfg), nil
}

// DeleteProfile deletes a named profile, removes its directory, and resets any
// workspace bindings or global active selection pointing to it.
func (s Store) DeleteProfile(id string) (ProfilesConfig, error) {
	if s.Dir == "" {
		return ProfilesConfig{}, os.ErrInvalid
	}
	if id == DefaultProfileID {
		return ProfilesConfig{}, errors.New(loc.ProfileCannotModifyDefault())
	}
	cfg, err := s.LoadProfiles()
	if err != nil {
		return cfg, err
	}
	idx := -1
	for i, p := range cfg.Profiles {
		if p.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return cfg, errors.New(loc.ProfileNotFound())
	}
	cfg.Profiles = append(cfg.Profiles[:idx], cfg.Profiles[idx+1:]...)
	if cfg.Active == id {
		cfg.Active = DefaultProfileID
	}
	for k, v := range cfg.Workspaces {
		if v == id {
			delete(cfg.Workspaces, k)
		}
	}
	if err := s.SaveProfiles(cfg); err != nil {
		return cfg, err
	}
	if dir := s.ForProfile(id).ProfileDir(); dir != "" && dir != s.Dir {
		_ = os.RemoveAll(dir)
	}
	return normalizeProfilesConfig(cfg), nil
}

// SetActiveProfile updates the profile association for workspaceRoot, or the
// global default active profile when workspaceRoot is empty.
func (s Store) SetActiveProfile(id, workspaceRoot string) (ProfilesConfig, error) {
	if s.Dir == "" {
		return ProfilesConfig{}, os.ErrInvalid
	}
	cfg, err := s.LoadProfiles()
	if err != nil {
		return cfg, err
	}
	if !cfg.Has(id) {
		return cfg, errors.New(loc.ProfileNotFound())
	}
	if key := canonicalWorkspaceKey(workspaceRoot); key != "" {
		if cfg.Workspaces == nil {
			cfg.Workspaces = map[string]string{}
		}
		for existing := range cfg.Workspaces {
			if pathutil.Same(existing, key) && existing != key {
				delete(cfg.Workspaces, existing)
			}
		}
		if id == DefaultProfileID && cfg.Active == DefaultProfileID {
			delete(cfg.Workspaces, key)
		} else {
			cfg.Workspaces[key] = id
		}
	} else {
		cfg.Active = id
	}
	if err := s.SaveProfiles(cfg); err != nil {
		return cfg, err
	}
	return normalizeProfilesConfig(cfg), nil
}

// ExportProfile serializes profileID's user settings, keybindings, and
// workbench layout into a portable JSON bundle. Security/trust policies and
// local history/sessions are never included.
func (s Store) ExportProfile(profileID, displayName string) ([]byte, error) {
	if s.Dir == "" {
		return nil, os.ErrInvalid
	}
	target := s.ForProfile(profileID)
	vals, err := target.Load("")
	if err != nil {
		return nil, err
	}
	keys, err := target.LoadKeybindings()
	if err != nil {
		return nil, err
	}
	layout, err := target.LoadWorkbenchLayout()
	if err != nil {
		return nil, err
	}
	bundle := ProfileBundle{
		Version: ProfileBundleVersion,
		Name:    normalizeProfileName(displayName),
	}
	if len(vals) > 0 {
		obj, err := encodeSettingsObject(vals)
		if err != nil {
			return nil, err
		}
		if len(obj) > 0 {
			bundle.Settings = obj
		}
	}
	if len(keys) > 0 {
		bundle.Keybindings = keys
	}
	if layout != nil {
		bundle.Layout = layout
	}
	data, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	if len(data) > maxProfileBundleBytes {
		return nil, errors.New(loc.ProfileTooLarge())
	}
	return data, nil
}

// ParseProfileBundle validates and decodes either an exported .mte-profile.json
// bundle or a raw settings.json object into a normalized ProfileBundle and
// validated settings Values.
func ParseProfileBundle(data []byte) (*ProfileBundle, Values, error) {
	if len(data) > maxProfileBundleBytes {
		return nil, nil, errors.New(loc.ProfileTooLarge())
	}
	if !utf8.Valid(data) {
		return nil, nil, errors.New(loc.ProfileInvalidFile(loc.SettingsObject()))
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, nil, errors.New(loc.ProfileInvalidFile(err.Error()))
	}
	if top == nil {
		return nil, nil, errors.New(loc.ProfileInvalidFile(loc.SettingsObject()))
	}

	// Determine whether this is a ProfileBundle or a raw settings.json object.
	_, hasVersion := top["version"]
	_, hasSettings := top["settings"]
	_, hasKeybindings := top["keybindings"]
	_, hasLayout := top["layout"]
	isBundle := hasVersion || hasSettings || hasKeybindings || hasLayout

	if !isBundle {
		vals := parseSettingsValues(top)
		return &ProfileBundle{Version: ProfileBundleVersion}, vals, nil
	}

	version := ProfileBundleVersion
	if rawVer, ok := top["version"]; ok {
		var v int
		if err := json.Unmarshal(rawVer, &v); err != nil || v < 1 {
			return nil, nil, errors.New(loc.ProfileInvalidFile("version"))
		}
		if v > ProfileBundleVersion {
			return nil, nil, errors.New(loc.ProfileUnsupportedVersion(strconv.Itoa(v)))
		}
		version = v
	}

	bundle := &ProfileBundle{Version: version}
	if rawName, ok := top["name"]; ok {
		var name string
		if err := json.Unmarshal(rawName, &name); err != nil {
			return nil, nil, errors.New(loc.ProfileInvalidFile("name"))
		}
		bundle.Name = normalizeProfileName(name)
	}

	vals := Values{}
	if rawSettings, ok := top["settings"]; ok && strings.TrimSpace(string(rawSettings)) != "null" {
		var settingsMap map[string]json.RawMessage
		if err := json.Unmarshal(rawSettings, &settingsMap); err != nil || settingsMap == nil {
			return nil, nil, errors.New(loc.ProfileInvalidFile("settings"))
		}
		vals = parseSettingsValues(settingsMap)
		if encoded, err := encodeSettingsObject(vals); err == nil && len(encoded) > 0 {
			bundle.Settings = encoded
		}
	}

	if rawKeys, ok := top["keybindings"]; ok && strings.TrimSpace(string(rawKeys)) != "null" {
		var keys Keybindings
		if err := json.Unmarshal(rawKeys, &keys); err != nil || keys == nil {
			return nil, nil, errors.New(loc.ProfileInvalidFile("keybindings"))
		}
		for id, list := range keys {
			if strings.TrimSpace(id) == "" || list == nil {
				return nil, nil, errors.New(loc.ProfileInvalidFile("keybindings"))
			}
		}
		bundle.Keybindings = keys
	}

	if rawLayout, ok := top["layout"]; ok && strings.TrimSpace(string(rawLayout)) != "null" {
		var layout WorkbenchLayout
		if err := json.Unmarshal(rawLayout, &layout); err != nil {
			return nil, nil, errors.New(loc.ProfileInvalidFile("layout"))
		}
		bundle.Layout = &layout
	}

	return bundle, vals, nil
}

// ImportProfile applies a portable profile bundle (or raw settings.json) to
// profileID using either Merge or Overwrite semantics.
func (s Store) ImportProfile(profileID string, data []byte, mode ProfileImportMode) (ProfileImportResult, error) {
	if s.Dir == "" {
		return ProfileImportResult{}, os.ErrInvalid
	}
	cfg, err := s.LoadProfiles()
	if err != nil {
		return ProfileImportResult{}, err
	}
	if !cfg.Has(profileID) {
		return ProfileImportResult{}, errors.New(loc.ProfileNotFound())
	}
	bundle, importedVals, err := ParseProfileBundle(data)
	if err != nil {
		return ProfileImportResult{}, err
	}
	target := s.ForProfile(profileID)
	res := ProfileImportResult{
		BundleName:       bundle.Name,
		SettingsCount:    len(importedVals),
		KeybindingsCount: len(bundle.Keybindings),
		LayoutImported:   bundle.Layout != nil,
	}

	switch mode {
	case ProfileImportMerge:
		existingVals, err := target.Load("")
		if err != nil {
			return ProfileImportResult{}, err
		}
		mergedVals := mergeSettingsValues(existingVals, importedVals)
		if len(importedVals) > 0 {
			if err := target.Save("", mergedVals); err != nil {
				return ProfileImportResult{}, err
			}
		}
		if len(bundle.Keybindings) > 0 {
			existingKeys, err := target.LoadKeybindings()
			if err != nil {
				return ProfileImportResult{}, err
			}
			mergedKeys := maps.Clone(existingKeys)
			if mergedKeys == nil {
				mergedKeys = Keybindings{}
			}
			for id, bindings := range bundle.Keybindings {
				mergedKeys[id] = append([]string(nil), bindings...)
			}
			if err := target.SaveKeybindings(mergedKeys); err != nil {
				return ProfileImportResult{}, err
			}
		}
		if bundle.Layout != nil {
			if err := target.SaveWorkbenchLayout(*bundle.Layout); err != nil {
				return ProfileImportResult{}, err
			}
		}

	case ProfileImportOverwrite:
		if err := target.Save("", importedVals); err != nil {
			return ProfileImportResult{}, err
		}
		keys := bundle.Keybindings
		if keys == nil {
			keys = Keybindings{}
		}
		if err := target.SaveKeybindings(keys); err != nil {
			return ProfileImportResult{}, err
		}
		if bundle.Layout != nil {
			if err := target.SaveWorkbenchLayout(*bundle.Layout); err != nil {
				return ProfileImportResult{}, err
			}
		} else if layoutPath := target.layoutPath(); layoutPath != "" {
			if err := os.Remove(layoutPath); err != nil && !os.IsNotExist(err) {
				return ProfileImportResult{}, err
			}
		}
	}

	return res, nil
}

// ImportProfileAsNew creates a new profile named name and imports data into it.
func (s Store) ImportProfileAsNew(name string, data []byte) (ProfileMeta, ProfilesConfig, ProfileImportResult, error) {
	if s.Dir == "" {
		return ProfileMeta{}, ProfilesConfig{}, ProfileImportResult{}, os.ErrInvalid
	}
	if _, _, err := ParseProfileBundle(data); err != nil {
		return ProfileMeta{}, ProfilesConfig{}, ProfileImportResult{}, err
	}
	meta, cfg, err := s.CreateProfile(name, false, DefaultProfileID)
	if err != nil {
		return ProfileMeta{}, cfg, ProfileImportResult{}, err
	}
	res, err := s.ImportProfile(meta.ID, data, ProfileImportOverwrite)
	if err != nil {
		_, _ = s.DeleteProfile(meta.ID)
		return ProfileMeta{}, cfg, ProfileImportResult{}, err
	}
	return meta, cfg, res, nil
}

func mergeSettingsValues(existing, incoming Values) Values {
	out := maps.Clone(existing)
	if out == nil {
		out = Values{}
	}
	for k, v := range incoming {
		if k == FilesExclude || k == SearchExclude || k == HistoryExclude {
			if prev, ok := out[k]; ok {
				if merged, ok := mergeExclusionJSON(prev, v); ok {
					out[k] = merged
					continue
				}
			}
		}
		out[k] = v
	}
	return out
}

func mergeExclusionJSON(base, override string) (string, bool) {
	baseRules, err1 := ParseExclusions(base)
	overRules, err2 := ParseExclusions(override)
	if err1 != nil || err2 != nil {
		return "", false
	}
	for pat, enabled := range overRules {
		baseRules[pat] = enabled
	}
	raw, err := json.Marshal(baseRules)
	if err != nil {
		return "", false
	}
	return string(raw), true
}

func writeRawFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Write through a temporary file so concurrent instances never observe a
	// partially written configuration file (atomic replace, last write wins).
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := osutil.ReplaceFile(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}
