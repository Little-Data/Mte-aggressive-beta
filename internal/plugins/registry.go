package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"mte/internal/osutil"
)

// stateMu serializes read-modify-write operations on <configDir>/plugins.json
// across SetEnabled, LinkDevDir, and Uninstall so concurrent calls never clobber
// each other's updates.
var stateMu sync.Mutex

// State is persisted globally in <configDir>/plugins.json.
type State struct {
	Disabled []string `json:"disabled,omitempty"`
	DevDirs  []string `json:"devDirs,omitempty"`
}

// Clone returns a deep copy of s.
func (s State) Clone() State {
	return State{
		Disabled: slices.Clone(s.Disabled),
		DevDirs:  slices.Clone(s.DevDirs),
	}
}

// LoadState reads <configDir>/plugins.json. A missing file returns an empty State.
func LoadState(configDir string) (State, error) {
	if strings.TrimSpace(configDir) == "" {
		return State{}, nil
	}
	path := filepath.Join(configDir, StateFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{}, nil
		}
		return State{}, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return State{}, nil
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, fmt.Errorf("parse %s: %w", StateFileName, err)
	}
	return st, nil
}

// SaveState writes <configDir>/plugins.json atomically.
func SaveState(configDir string, st State) error {
	if strings.TrimSpace(configDir) == "" {
		return nil
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := filepath.Join(configDir, StateFileName)
	tmpFile, err := os.CreateTemp(configDir, ".plugins-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	if err := tmpFile.Chmod(0o600); err != nil {
		tmpFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if _, err := tmpFile.Write(data); err != nil {
		tmpFile.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := osutil.ReplaceFile(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// Plugin represents a discovered plugin (installed or dev-linked).
type Plugin struct {
	Manifest           Manifest
	Dir                string
	IsDev              bool
	Enabled            bool
	IncompatibleReason string
	LoadError          error
	Warnings           []string
	RequiredPrograms   []ProgramRequirement
}

// ID returns the plugin's ID, falling back to its directory basename when
// loading plugin.json failed.
func (p *Plugin) ID() string {
	if p == nil {
		return ""
	}
	if p.Manifest.ID != "" {
		return p.Manifest.ID
	}
	return filepath.Base(p.Dir)
}

// Active reports whether the plugin is enabled, compatible, and loaded without error.
func (p *Plugin) Active() bool {
	return p != nil && p.Enabled && p.LoadError == nil && p.IncompatibleReason == ""
}

// Registry manages discovered plugins and their global enable state.
type Registry struct {
	mu         sync.RWMutex
	configDir  string
	appVersion string
	goos       string
	state      State
	plugins    []*Plugin
	byID       map[string]*Plugin
	loadErrs   []error
}

// Load discovers all plugins in <configDir>/plugins/ and state.DevDirs.
func Load(configDir, appVersion, goos string) (*Registry, []error) {
	if goos == "" {
		goos = runtime.GOOS
	}
	r := &Registry{
		configDir:  strings.TrimSpace(configDir),
		appVersion: strings.TrimSpace(appVersion),
		goos:       goos,
		byID:       make(map[string]*Plugin),
	}
	r.Reload()
	return r, r.Errors()
}

// ConfigDir returns the base configuration directory.
func (r *Registry) ConfigDir() string {
	if r == nil {
		return ""
	}
	return r.configDir
}

// PluginsDir returns <configDir>/plugins, or "" when configDir is empty.
func (r *Registry) PluginsDir() string {
	if r == nil || r.configDir == "" {
		return ""
	}
	return filepath.Join(r.configDir, PluginsDirName)
}

// Reload rescans plugins.json, <configDir>/plugins/, and linked dev directories.
func (r *Registry) Reload() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	r.plugins = nil
	r.byID = make(map[string]*Plugin)
	r.loadErrs = nil

	if r.configDir == "" {
		return
	}

	st, err := LoadState(r.configDir)
	if err != nil {
		r.loadErrs = append(r.loadErrs, err)
	}
	r.state = st

	disabledSet := make(map[string]bool, len(st.Disabled))
	for _, id := range st.Disabled {
		disabledSet[id] = true
	}

	// 1. Scan installed plugins in <configDir>/plugins/.
	pluginsDir := filepath.Join(r.configDir, PluginsDirName)
	if entries, err := os.ReadDir(pluginsDir); err == nil {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			names = append(names, e.Name())
		}
		slices.Sort(names)
		for _, name := range names {
			full := filepath.Join(pluginsDir, name)
			info, statErr := os.Stat(full)
			if statErr != nil || !info.IsDir() {
				continue
			}
			p := r.loadPluginDir(full, false, disabledSet)
			r.addPluginLocked(p)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		r.loadErrs = append(r.loadErrs, fmt.Errorf("plugins dir: %w", err))
	}

	// 2. Scan linked dev directories (dev overrides installed plugin with same ID).
	for _, dir := range st.DevDirs {
		clean := filepath.Clean(strings.TrimSpace(dir))
		if clean == "" {
			continue
		}
		p := r.loadPluginDir(clean, true, disabledSet)
		r.addPluginLocked(p)
	}

	slices.SortFunc(r.plugins, func(a, b *Plugin) int {
		return strings.Compare(a.ID(), b.ID())
	})
}

func (r *Registry) addPluginLocked(p *Plugin) {
	if p == nil {
		return
	}
	id := p.ID()
	if existing, ok := r.byID[id]; ok {
		// Dev plugin overrides installed plugin with the same ID.
		if p.IsDev && !existing.IsDev {
			for i, cur := range r.plugins {
				if cur == existing {
					r.plugins[i] = p
					break
				}
			}
			r.byID[id] = p
			return
		}
		r.loadErrs = append(r.loadErrs, fmt.Errorf("duplicate plugin id %q in %s", id, p.Dir))
		return
	}
	r.byID[id] = p
	r.plugins = append(r.plugins, p)
}

func (r *Registry) loadPluginDir(dir string, isDev bool, disabledSet map[string]bool) *Plugin {
	p := &Plugin{
		Dir:   dir,
		IsDev: isDev,
	}
	report := ValidateDir(dir)
	if report.Err != nil {
		p.LoadError = report.Err
		p.Manifest = report.Manifest
		p.Enabled = !disabledSet[p.ID()]
		r.loadErrs = append(r.loadErrs, fmt.Errorf("%s: %w", filepath.Base(dir), report.Err))
		return p
	}
	p.Manifest = report.Manifest
	p.Warnings = report.Warnings
	p.Enabled = !disabledSet[p.Manifest.ID]
	if !p.Manifest.SupportsOS(r.goos) {
		p.IncompatibleReason = fmt.Sprintf("unsupported platform %s", r.goos)
	} else if !CheckMinVersion(r.appVersion, p.Manifest.MinVersion) {
		p.IncompatibleReason = fmt.Sprintf("requires MTE(pre beta) %s or newer", p.Manifest.MinVersion)
	}
	p.RequiredPrograms = p.Manifest.RequiredPrograms(r.goos)
	return p
}

// Errors returns non-fatal errors encountered during Load/Reload.
func (r *Registry) Errors() []error {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.loadErrs)
}

// Plugins returns all discovered plugins (including disabled or errored ones).
func (r *Registry) Plugins() []*Plugin {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.plugins)
}

// EnabledPlugins returns only active (enabled, compatible, valid) plugins.
func (r *Registry) EnabledPlugins() []*Plugin {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*Plugin
	for _, p := range r.plugins {
		if p.Active() {
			out = append(out, p)
		}
	}
	return out
}

// Get returns the plugin with the given ID, or nil.
func (r *Registry) Get(id string) *Plugin {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.byID[id]
}

// SetEnabled enables or disables a plugin and persists plugins.json.
// It re-reads plugins.json under stateMu so concurrent LinkDevDir/Uninstall
// changes on disk are preserved rather than overwritten by stale in-memory state.
func (r *Registry) SetEnabled(id string, enabled bool) error {
	if r == nil {
		return nil
	}
	stateMu.Lock()
	defer stateMu.Unlock()

	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.byID[id]
	if p == nil {
		return fmt.Errorf("plugin %q not found", id)
	}
	st, err := LoadState(r.configDir)
	if err != nil {
		return err
	}
	idx := slices.Index(st.Disabled, id)
	if enabled && idx >= 0 {
		st.Disabled = slices.Delete(st.Disabled, idx, idx+1)
	} else if !enabled && idx < 0 {
		st.Disabled = append(st.Disabled, id)
		slices.Sort(st.Disabled)
	}
	if err := SaveState(r.configDir, st); err != nil {
		return err
	}
	r.state = st
	updated := *p
	updated.Enabled = enabled
	r.byID[id] = &updated
	for i, cur := range r.plugins {
		if cur == p {
			r.plugins[i] = &updated
			break
		}
	}
	return nil
}

// StateSnapshot returns a copy of the persisted global state.
func (r *Registry) StateSnapshot() State {
	if r == nil {
		return State{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.state.Clone()
}

// Clone returns an independent shallow copy of the registry with its own mutex,
// plugin slices, and ID map so sibling windows never share mutable registry state.
func (r *Registry) Clone() *Registry {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	cp := &Registry{
		configDir:  r.configDir,
		appVersion: r.appVersion,
		goos:       r.goos,
		state:      r.state.Clone(),
		plugins:    slices.Clone(r.plugins),
		byID:       make(map[string]*Plugin, len(r.byID)),
		loadErrs:   slices.Clone(r.loadErrs),
	}
	for k, v := range r.byID {
		cp.byID[k] = v
	}
	return cp
}
