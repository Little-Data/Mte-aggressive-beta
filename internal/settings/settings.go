// Package settings stores user preferences in the app config directory and
// per-workspace preferences in <workspace>/.mte/settings.json.
package settings

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"

	"mte/internal/loc"
	"mte/internal/osutil"
	"mte/internal/pathutil"
)

type Values map[string]string

const FilesExclude = "files.exclude"
const SearchExclude = "search.exclude"
const SearchUseIgnoreFiles = "search.useIgnoreFiles"
const SearchUseGlobalIgnoreFiles = "search.useGlobalIgnoreFiles"
const SearchSmartCase = "search.smartCase"
const SearchCollapseResults = "search.collapseResults"
const SearchMaxResults = "search.maxResults"
const HistoryExclude = "workbench.localHistory.exclude"
const Snippets = "editor.snippets"
const ColorCustomizations = "workbench.colorCustomizations"
const TokenColorCustomizations = "editor.tokenColorCustomizations"

// knownBoolSettings lists built-in boolean preference keys that accept native
// JSON boolean literals (true/false) in addition to legacy quoted strings.
var knownBoolSettings = map[string]bool{
	"window.showSidebar":                      true,
	"window.restoreWindows":                   true,
	"workbench.liquidGlass":                   true,
	"hexeditor.showDecodedText":               true,
	"hexeditor.renderControlCharacters":       true,
	"hexeditor.showInspector":                 true,
	"editor.wordWrap":                         true,
	"diffEditor.hideUnchangedRegions.enabled": true,
	"editor.minimap.enabled":                  true,
	"editor.wordBasedSuggestions":             true,
	"editor.suggest.showKeywords":             true,
	"editor.suggest.showSnippets":             true,
	"explorer.confirmDelete":                  true,
	"explorer.autoReveal":                     true,
	"workbench.localHistory.enabled":          true,
	"workbench.editor.enablePreview":          true,
	"breadcrumbs.enabled":                     true,
	"outline.enabled":                         true,
	"outline.followCursor":                    true,
	"outline.filterOnType":                    true,
	SearchUseIgnoreFiles:                      true,
	SearchUseGlobalIgnoreFiles:                true,
	SearchSmartCase:                           true,
	"search.history.enabled":                  true,
	"terminal.integrated.enableFileLinks":     true,
	"scm.diffDecorations":                     true,
	"git.blame.enabled":                       true,
	"git.useIntegratedAskPass":                true,
	"git.autofetch":                           true,
	"git.autorefresh":                         true,
	"git.confirmSync":                         true,
	"merge-conflict.codeLens.enabled":         true,
	"git.mergeEditor":                         true,
	"lsp.enabled":                             true,
	"lsp.autoStart":                           true,
	"editor.hover.enabled":                    true,
	"editor.inlayHints.enabled":               true,
	"editor.findSameName":                     true,
	FormatOnSave:                              true,
	FormatFixOnSave:                           true,
	"security.workspace.trust.enabled":        true,
	"update.automaticChecks":                  true,
	"update.automaticDownloads":               true,
}

// knownIntSettings lists built-in numeric preference keys that accept native
// JSON integer literals in addition to legacy quoted strings.
var knownIntSettings = map[string]bool{
	"editor.fontSize":                       true,
	"editor.tabSize":                        true,
	"files.autoSaveDelay":                   true,
	"workbench.localHistory.maxFileSize":    true,
	"workbench.localHistory.maxFileEntries": true,
	"workbench.localHistory.mergeWindow":    true,
	"git.autofetchPeriod":                   true,
	"workbench.liquidGlass.tintOpacity":     true,
	"workbench.liquidGlass.cornerRadius":    true,
	"workbench.liquidGlass.paneGap":         true,
	"workbench.liquidGlass.overlayClarity":  true,
	"hexeditor.columnWidth":                 true,
	"hexeditor.bytesPerGroup":               true,
	SearchMaxResults:                        true,
}

// IsBoolSetting reports whether key accepts boolean values.
func IsBoolSetting(key string) bool { return knownBoolSettings[key] }

// IsIntSetting reports whether key accepts integer values.
func IsIntSetting(key string) bool { return knownIntSettings[key] }

// Preference layers use comparable strings, including JSON for structured
// values. A false pattern disables an inherited exclusion.
func ParseExclusions(value string) (map[string]bool, error) {
	var raw map[string]any
	if err := json.Unmarshal([]byte(value), &raw); err != nil || raw == nil {
		return nil, errors.New(loc.ExcludeInvalidObject())
	}
	rules := make(map[string]bool, len(raw))
	for pattern, v := range raw {
		enabled, ok := v.(bool)
		if !ok {
			return nil, errors.New(loc.ExcludeInvalidObject())
		}
		rules[pattern] = enabled
	}
	return rules, nil
}

type Store struct {
	Dir       string
	ProfileID string
}

const maxBytes = 64 << 10

var errTooLarge = loc.Error(loc.SettingsTooLarge)

func Default() (Store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return Store{}, err
	}
	// The app name keeps this fork's user data apart from the original's.
	return Store{Dir: filepath.Join(dir, mygo.App.Name())}, nil
}

// WorkspaceDirName is the project-local directory holding workspace settings.
const WorkspaceDirName = ".mte"

// Path returns the user file for an empty root and <root>/.mte/settings.json
// for a workspace root.
func (s Store) Path(root string) string {
	if s.Dir == "" {
		return ""
	}
	if root == "" {
		return filepath.Join(s.ProfileDir(), "settings.json")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	return filepath.Join(pathutil.Spelling(abs), WorkspaceDirName, "settings.json")
}

func (s Store) workspaceHashName(root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x.json", sha256.Sum256([]byte(pathutil.Spelling(abs))))
}

// TODO(remove-legacy-workspace-settings): Temporary read-only compatibility
// fallback for workspace settings previously stored under <s.Dir>/workspaces/.
// All new reads/writes target <workspace>/.mte/settings.json; remove this
// helper and its call sites in Load/Save in a future release.
func (s Store) legacyWorkspacePath(abs string) string {
	if s.Dir == "" || abs == "" {
		return ""
	}
	name := fmt.Sprintf("%x.json", sha256.Sum256([]byte(abs)))
	return filepath.Join(s.Dir, "workspaces", name)
}

func (s Store) legacyWorkspacePaths(root string) []string {
	if s.Dir == "" || root == "" {
		return nil
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil
	}
	spelled := pathutil.Spelling(abs)
	paths := []string{s.legacyWorkspacePath(spelled)}
	if abs != spelled {
		paths = append(paths, s.legacyWorkspacePath(abs))
	}
	return paths
}

func (s Store) Load(root string) (Values, error) {
	path := s.Path(root)
	data, err := readData(path)
	// TODO(remove-legacy-workspace-settings): Temporary fallback to legacy
	// <s.Dir>/workspaces/<hash>.json when <workspace>/.mte/settings.json does
	// not exist yet. Remove once legacy migration window closes.
	if os.IsNotExist(err) && root != "" {
		for _, legacy := range s.legacyWorkspacePaths(root) {
			data, err = readData(legacy)
			if !os.IsNotExist(err) {
				break
			}
		}
	}
	if os.IsNotExist(err) {
		return Values{}, nil
	}
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%s%w", loc.SettingsMalformed(), err)
	}
	if raw == nil || !utf8.Valid(data) {
		return nil, errors.New(loc.SettingsObject())
	}
	return parseSettingsValues(raw), nil
}

func parseSettingsValues(raw map[string]json.RawMessage) Values {
	values := make(Values, len(raw))
	for key, data := range raw {
		if key == Snippets {
			values[key] = string(data)
			continue
		}
		if key == ColorCustomizations || key == TokenColorCustomizations {
			var obj map[string]any
			if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
				continue
			}
			canonical, _ := json.Marshal(obj)
			values[key] = string(canonical)
			continue
		}
		if key == LSPServers {
			servers, err := ParseLSPServers(string(data))
			if err != nil {
				continue
			}
			if encoded := FormatLSPServers(servers); encoded != "" {
				values[key] = encoded
			}
			continue
		}
		if key == FormatOnSaveExclude {
			excludes, err := ParseFormatOnSaveExclude(string(data))
			if err != nil {
				continue
			}
			if encoded := FormatFormatOnSaveExclude(excludes); encoded != "" {
				values[key] = encoded
			}
			continue
		}
		if key == FormatCommands {
			cmds, err := ParseFormatCommands(string(data))
			if err != nil {
				continue
			}
			if encoded := FormatFormatCommands(cmds); encoded != "" {
				values[key] = encoded
			}
			continue
		}
		if knownBoolSettings[key] {
			var b bool
			if err := json.Unmarshal(data, &b); err == nil {
				values[key] = strconv.FormatBool(b)
				continue
			}
		}
		if knownIntSettings[key] {
			if key == SearchMaxResults && strings.TrimSpace(string(data)) == "null" {
				values[key] = "0"
				continue
			}
			var n int
			if err := json.Unmarshal(data, &n); err == nil {
				values[key] = strconv.Itoa(n)
				continue
			}
		}
		if key == FilesExclude || key == SearchExclude || key == HistoryExclude {
			rules, err := ParseExclusions(string(data))
			if err != nil {
				continue
			}
			canonical, _ := json.Marshal(rules)
			values[key] = string(canonical)
			continue
		}
		if key == EditorAssociations {
			rules, err := ParseEditorAssociations(string(data))
			if err != nil {
				continue
			}
			if encoded := FormatEditorAssociations(rules); encoded != "" {
				values[key] = encoded
			}
			continue
		}
		// Ignore entries whose JSON value is not a string (e.g. null, numbers,
		// or legacy nested objects) so they fall back to defaults and get
		// overwritten cleanly on the next save.
		var value *string
		if err := json.Unmarshal(data, &value); err != nil || value == nil {
			continue
		}
		values[key] = *value
	}
	return values
}

func readData(path string) ([]byte, error) {
	if path == "" {
		return nil, os.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, errTooLarge
	}
	return data, nil
}

func (s Store) Save(root string, values Values) error {
	path := s.Path(root)
	if path == "" {
		return os.ErrInvalid
	}
	if len(values) == 0 {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			// TODO(remove-legacy-workspace-settings): Remove legacy file cleanup
			// together with legacyWorkspacePaths fallback in Load.
			if root != "" {
				for _, legacy := range s.legacyWorkspacePaths(root) {
					_ = os.Remove(legacy)
				}
			}
			return nil
		} else if err != nil {
			return err
		}
		values = Values{}
	}
	object, err := encodeSettingsObject(values)
	if err != nil {
		return err
	}
	dirMode, fileMode := os.FileMode(0o700), os.FileMode(0o600)
	if root != "" {
		dirMode, fileMode = 0o755, 0o644
	}
	return writeJSONWithMode(path, object, dirMode, fileMode)
}

func encodeSettingsObject(values Values) (map[string]any, error) {
	object := make(map[string]any, len(values))
	for k, v := range values {
		switch k {
		case FilesExclude, SearchExclude, HistoryExclude:
			rules, err := ParseExclusions(v)
			if err != nil {
				return nil, err
			}
			object[k] = rules
		case EditorAssociations:
			rules, err := ParseEditorAssociations(v)
			if err != nil {
				return nil, err
			}
			if len(rules) > 0 {
				object[k] = rules
			}
		case Snippets, ColorCustomizations, TokenColorCustomizations:
			object[k] = json.RawMessage(v)
		case LSPServers:
			servers, err := ParseLSPServers(v)
			if err != nil {
				return nil, err
			}
			if len(servers) > 0 {
				object[k] = servers
			}
		case FormatOnSaveExclude:
			excludes, err := ParseFormatOnSaveExclude(v)
			if err != nil {
				return nil, err
			}
			if len(excludes) > 0 {
				object[k] = excludes
			}
		case FormatCommands:
			cmds, err := ParseFormatCommands(v)
			if err != nil {
				return nil, err
			}
			if len(cmds) > 0 {
				object[k] = cmds
			}
		default:
			object[k] = v
		}
	}
	return object, nil
}

func writeJSON(path string, value any) error {
	return writeJSONWithMode(path, value, 0o700, 0o600)
}

func writeJSONWithMode(path string, value any, dirMode, fileMode os.FileMode) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > maxBytes {
		return errTooLarge
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	// CreateTemp uses 0600. Keep the replacement on the same filesystem.
	tmp, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil && fileMode != 0o600 {
		_ = tmp.Chmod(fileMode)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return osutil.ReplaceFile(tmp.Name(), path)
}
