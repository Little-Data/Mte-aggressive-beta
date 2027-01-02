package plugins

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"

	"mte/internal/icontheme"
	"mte/internal/languages"
	"mte/internal/locpack"
	"mte/internal/osutil"
	"mte/internal/pathutil"
	"mte/internal/theme"
)

// ValidationReport holds the result of validating a plugin directory on disk.
type ValidationReport struct {
	Manifest Manifest
	Warnings []string
	Err      error
}

// ValidateDir verifies plugin.json and all referenced asset paths and sizes
// inside dir. Used both at load time and by `mte plugin check <dir>`.
func ValidateDir(dir string) ValidationReport {
	var rep ValidationReport
	info, err := os.Stat(dir)
	if err != nil {
		rep.Err = err
		return rep
	}
	if !info.IsDir() {
		rep.Err = fmt.Errorf("%s is not a directory", dir)
		return rep
	}
	m, err := ReadManifestFile(dir)
	if err != nil {
		rep.Err = err
		return rep
	}
	rep.Manifest = m

	// Validate referenced theme files.
	for i, th := range m.Contributes.Themes {
		full, err := SafeRelPath(dir, th.Path)
		if err != nil {
			rep.Err = fmt.Errorf("themes[%d]: %w", i, err)
			return rep
		}
		data, err := readBoundedFile(full, MaxAssetFileBytes)
		if err != nil {
			rep.Err = fmt.Errorf("themes[%d]: %w", i, err)
			return rep
		}
		if _, err := theme.ParseFile(data); err != nil {
			rep.Err = fmt.Errorf("themes[%d] (%s): %w", i, th.Path, err)
			return rep
		}
	}

	// Validate referenced icon theme files/directories/archives.
	for i, ic := range m.Contributes.IconThemes {
		if icontheme.IsReservedBuiltinID(strings.TrimSpace(ic.ID)) {
			rep.Err = fmt.Errorf("iconThemes[%d]: cannot override built-in icon theme ID %q", i, ic.ID)
			return rep
		}
		full, err := SafeRelPath(dir, ic.Path)
		if err != nil {
			rep.Err = fmt.Errorf("iconThemes[%d]: %w", i, err)
			return rep
		}
		st, err := os.Stat(full)
		if err != nil {
			rep.Err = fmt.Errorf("iconThemes[%d]: %w", i, err)
			return rep
		}
		if !st.IsDir() {
			if !st.Mode().IsRegular() {
				rep.Err = fmt.Errorf("iconThemes[%d]: %s is not a regular file", i, ic.Path)
				return rep
			}
			if st.Size() > MaxIconArchiveBytes {
				rep.Err = fmt.Errorf("iconThemes[%d]: %s exceeds %d byte limit", i, ic.Path, MaxIconArchiveBytes)
				return rep
			}
		}
		ext := strings.ToLower(filepath.Ext(full))
		if !st.IsDir() && ext != ".zip" && ext != ".vsix" {
			data, err := readBoundedFile(full, MaxLocaleFileBytes)
			if err != nil {
				rep.Err = fmt.Errorf("iconThemes[%d]: %w", i, err)
				return rep
			}
			if _, err := icontheme.ParseFile(data); err != nil {
				rep.Err = fmt.Errorf("iconThemes[%d] (%s): %w", i, ic.Path, err)
				return rep
			}
		} else {
			tmpReg, _ := icontheme.New("", nil)
			if err := tmpReg.RegisterExternal(icontheme.Meta{ID: ic.ID, Label: ic.Label.Resolve("en")}, full, ""); err != nil {
				rep.Err = fmt.Errorf("iconThemes[%d] (%s): %w", i, ic.Path, err)
				return rep
			}
		}
	}

	// Validate referenced language files.
	for i, lang := range m.Contributes.Languages {
		if strings.TrimSpace(lang.Path) == "" {
			continue
		}
		full, err := SafeRelPath(dir, lang.Path)
		if err != nil {
			rep.Err = fmt.Errorf("languages[%d]: %w", i, err)
			return rep
		}
		data, err := readBoundedFile(full, MaxAssetFileBytes)
		if err != nil {
			rep.Err = fmt.Errorf("languages[%d]: %w", i, err)
			return rep
		}
		if _, err := ParseLanguageFile(data); err != nil {
			rep.Err = fmt.Errorf("languages[%d] (%s): %w", i, lang.Path, err)
			return rep
		}
	}

	// Validate referenced localization files (BCP 47 tag, no overriding built-in
	// zh-Hans/en, valid JSON, and ICU MessageFormat syntax).
	for i, locItem := range m.Contributes.Localizations {
		norm := i18n.Normalize(locItem.Locale)
		if norm == "" || i18n.IsPseudo(norm) {
			rep.Err = fmt.Errorf("localizations[%d]: invalid BCP 47 locale tag %q", i, locItem.Locale)
			return rep
		}
		if locpack.IsBuiltinLocaleFamily(norm) {
			rep.Err = fmt.Errorf("localizations[%d]: plugins cannot override built-in locale family %q", i, norm)
			return rep
		}
		full, err := SafeRelPath(dir, locItem.Path)
		if err != nil {
			rep.Err = fmt.Errorf("localizations[%d]: %w", i, err)
			return rep
		}
		data, err := readBoundedFile(full, MaxLocaleFileBytes)
		if err != nil {
			rep.Err = fmt.Errorf("localizations[%d]: %w", i, err)
			return rep
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(data, &obj); err != nil {
			rep.Err = fmt.Errorf("localizations[%d] (%s): invalid JSON: %w", i, locItem.Path, err)
			return rep
		}
		for k, rawVal := range obj {
			if strings.HasPrefix(k, "@") {
				continue
			}
			var val string
			if err := json.Unmarshal(rawVal, &val); err != nil {
				continue
			}
			if _, err := i18n.ParseMessage(val); err != nil {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("localizations[%d] (%s) key %q: invalid ICU message: %v", i, locItem.Path, k, err))
			}
		}
	}

	// Validate referenced snippet files.
	for i, sn := range m.Contributes.Snippets {
		if strings.TrimSpace(sn.Path) == "" {
			continue
		}
		full, err := SafeRelPath(dir, sn.Path)
		if err != nil {
			rep.Err = fmt.Errorf("snippets[%d]: %w", i, err)
			return rep
		}
		data, err := readBoundedFile(full, MaxAssetFileBytes)
		if err != nil {
			rep.Err = fmt.Errorf("snippets[%d]: %w", i, err)
			return rep
		}
		if _, err := ParseSnippetFile(data); err != nil {
			rep.Err = fmt.Errorf("snippets[%d] (%s): %w", i, sn.Path, err)
			return rep
		}
	}

	// Validate button custom SVG icon paths.
	for i, btn := range m.Contributes.Buttons {
		if strings.HasSuffix(strings.ToLower(strings.TrimSpace(btn.Icon)), ".svg") {
			full, err := SafeRelPath(dir, btn.Icon)
			if err != nil {
				rep.Err = fmt.Errorf("buttons[%d].icon: %w", i, err)
				return rep
			}
			if _, err := readBoundedFile(full, MaxAssetFileBytes); err != nil {
				rep.Err = fmt.Errorf("buttons[%d].icon: %w", i, err)
				return rep
			}
		}
	}

	return rep
}

// SnippetEntry mirrors MTE's snippetTemplate JSON format.
type SnippetEntry struct {
	Language string `json:"language"`
	Prefix   string `json:"prefix"`
	Body     string `json:"body"`
}

// ParseSnippetFile parses a JSON array (or single object) of snippet entries.
func ParseSnippetFile(data []byte) ([]SnippetEntry, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []SnippetEntry
		if err := json.Unmarshal(data, &list); err != nil {
			return nil, err
		}
		return list, nil
	}
	var single SnippetEntry
	if err := json.Unmarshal(data, &single); err != nil {
		return nil, err
	}
	if strings.TrimSpace(single.Prefix) == "" {
		return nil, errors.New("snippet missing prefix")
	}
	return []SnippetEntry{single}, nil
}

// ParseLanguageFile parses a single UserLanguageConfig, an array, or {"languages":[...]}.
func ParseLanguageFile(data []byte) ([]languages.UserLanguageConfig, error) {
	return languages.ParseUserLanguageData(data)
}

// InstallFromDir validates srcDir and copies it into <configDir>/plugins/<id>.
func InstallFromDir(configDir, srcDir string) (Manifest, string, error) {
	if strings.TrimSpace(configDir) == "" {
		return Manifest{}, "", errors.New("config directory is empty")
	}
	rep := ValidateDir(srcDir)
	if rep.Err != nil {
		return Manifest{}, "", rep.Err
	}
	pluginsRoot := filepath.Join(configDir, PluginsDirName)
	if err := os.MkdirAll(pluginsRoot, 0o700); err != nil {
		return Manifest{}, "", err
	}
	staging, err := os.MkdirTemp(pluginsRoot, ".install-*")
	if err != nil {
		return Manifest{}, "", err
	}
	defer os.RemoveAll(staging)

	if err := copyDirSafe(srcDir, staging); err != nil {
		return Manifest{}, "", err
	}
	rep2 := ValidateDir(staging)
	if rep2.Err != nil {
		return Manifest{}, "", rep2.Err
	}

	dest := filepath.Join(pluginsRoot, rep2.Manifest.ID)
	if err := replaceDirAtomic(staging, dest); err != nil {
		return Manifest{}, "", err
	}
	return rep2.Manifest, dest, nil
}

// InstallFromZip safely extracts zipPath (preventing Zip Slip, symlinks, and zip
// bombs), validates plugin.json and assets, and installs into <configDir>/plugins/<id>.
func InstallFromZip(configDir, zipPath string) (Manifest, string, error) {
	if strings.TrimSpace(configDir) == "" {
		return Manifest{}, "", errors.New("config directory is empty")
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return Manifest{}, "", fmt.Errorf("open zip: %w", err)
	}
	defer zr.Close()

	pluginsRoot := filepath.Join(configDir, PluginsDirName)
	if err := os.MkdirAll(pluginsRoot, 0o700); err != nil {
		return Manifest{}, "", err
	}
	staging, err := os.MkdirTemp(pluginsRoot, ".zip-*")
	if err != nil {
		return Manifest{}, "", err
	}
	defer os.RemoveAll(staging)

	// Guard against crafted zips with huge numbers of skipped entries (e.g. __MACOSX/).
	if len(zr.File) > MaxInstallFileCount*4 {
		return Manifest{}, "", fmt.Errorf("zip archive exceeds %d total entry limit", MaxInstallFileCount*4)
	}

	// Detect optional single top-level wrapper directory containing plugin.json.
	prefix := detectZipRootPrefix(zr.File)

	var (
		totalBytes int64
		fileCount  int
	)
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return Manifest{}, "", fmt.Errorf("zip archive contains disallowed symlink %q", f.Name)
		}
		normName := strings.ReplaceAll(f.Name, "\\", "/")
		rel := strings.TrimPrefix(normName, "./")
		rel = strings.TrimPrefix(rel, prefix)
		rel = strings.TrimPrefix(rel, "./")
		if rel == "" || rel == "." || strings.HasPrefix(rel, "__MACOSX/") || rel == "__MACOSX" {
			continue
		}
		if err := validateRelSyntax(strings.TrimSuffix(rel, "/")); err != nil {
			return Manifest{}, "", fmt.Errorf("unsafe zip entry %q: %w", f.Name, err)
		}
		target := filepath.Join(staging, filepath.FromSlash(rel))
		if !isWithinDir(target, staging) {
			return Manifest{}, "", fmt.Errorf("zip slip detected for %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			fileCount++
			if fileCount > MaxInstallFileCount {
				return Manifest{}, "", fmt.Errorf("zip archive exceeds %d entry limit", MaxInstallFileCount)
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return Manifest{}, "", err
			}
			continue
		}
		fileCount++
		if fileCount > MaxInstallFileCount {
			return Manifest{}, "", fmt.Errorf("zip archive exceeds %d file limit", MaxInstallFileCount)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return Manifest{}, "", err
		}
		rc, err := f.Open()
		if err != nil {
			return Manifest{}, "", err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return Manifest{}, "", err
		}
		remaining := MaxInstallTotalBytes - totalBytes
		n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
		closeErr := out.Close()
		rc.Close()
		if copyErr != nil {
			return Manifest{}, "", copyErr
		}
		if closeErr != nil {
			return Manifest{}, "", closeErr
		}
		totalBytes += n
		if totalBytes > MaxInstallTotalBytes {
			return Manifest{}, "", fmt.Errorf("zip archive exceeds %d byte uncompressed limit", MaxInstallTotalBytes)
		}
	}

	rep := ValidateDir(staging)
	if rep.Err != nil {
		return Manifest{}, "", rep.Err
	}
	dest := filepath.Join(pluginsRoot, rep.Manifest.ID)
	if err := replaceDirAtomic(staging, dest); err != nil {
		return Manifest{}, "", err
	}
	return rep.Manifest, dest, nil
}

func detectZipRootPrefix(files []*zip.File) string {
	for _, f := range files {
		name := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "./")
		if name == ManifestFileName {
			return ""
		}
	}
	var candidate string
	for _, f := range files {
		name := strings.TrimPrefix(strings.ReplaceAll(f.Name, "\\", "/"), "./")
		if strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		parts := strings.Split(name, "/")
		if len(parts) == 2 && parts[1] == ManifestFileName && parts[0] != "" && parts[0] != ".." {
			if candidate == "" {
				candidate = parts[0] + "/"
			} else if candidate != parts[0]+"/" {
				return ""
			}
		}
	}
	return candidate
}

// LinkDevDir validates dir and registers it in <configDir>/plugins.json without copying.
func LinkDevDir(configDir, dir string) (Manifest, error) {
	if strings.TrimSpace(configDir) == "" {
		return Manifest{}, errors.New("config directory is empty")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return Manifest{}, err
	}
	absDir = pathutil.Spelling(absDir)
	rep := ValidateDir(absDir)
	if rep.Err != nil {
		return Manifest{}, rep.Err
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st, err := LoadState(configDir)
	if err != nil {
		return Manifest{}, err
	}
	if !slices.ContainsFunc(st.DevDirs, func(existing string) bool { return pathutil.Same(existing, absDir) }) {
		st.DevDirs = append(st.DevDirs, absDir)
		slices.Sort(st.DevDirs)
	}
	if err := SaveState(configDir, st); err != nil {
		return Manifest{}, err
	}
	return rep.Manifest, nil
}

// Uninstall removes an installed plugin directory or unlinks a dev plugin directory,
// cleaning up disabled state for id when no remaining copy of id exists.
func Uninstall(configDir, id string) error {
	if strings.TrimSpace(configDir) == "" {
		return errors.New("config directory is empty")
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st, err := LoadState(configDir)
	if err != nil {
		return err
	}
	// Remove any dev dir whose manifest ID matches id.
	keptDev := make([]string, 0, len(st.DevDirs))
	unlinkedDev := false
	for _, dir := range st.DevDirs {
		m, err := ReadManifestFile(dir)
		if (err == nil && m.ID == id) || (err != nil && filepath.Base(dir) == id) {
			unlinkedDev = true
			continue
		}
		keptDev = append(keptDev, dir)
	}
	st.DevDirs = keptDev

	pluginsRoot := filepath.Clean(filepath.Join(configDir, PluginsDirName))
	installedDirForID := func(targetID string) string {
		cleanID := strings.TrimSpace(targetID)
		if cleanID != "" && cleanID != "." && cleanID != ".." && !strings.ContainsAny(cleanID, "/\\") {
			direct := filepath.Clean(filepath.Join(pluginsRoot, cleanID))
			if direct != pluginsRoot && filepath.Dir(direct) == pluginsRoot {
				if info, statErr := os.Stat(direct); statErr == nil && info.IsDir() {
					return direct
				}
			}
		}
		// Also support manually placed directories whose folder name differs from manifest.ID.
		entries, readErr := os.ReadDir(pluginsRoot)
		if readErr != nil {
			return ""
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			full := filepath.Clean(filepath.Join(pluginsRoot, e.Name()))
			if full == pluginsRoot || filepath.Dir(full) != pluginsRoot {
				continue
			}
			if m, mErr := ReadManifestFile(full); mErr == nil && m.ID == targetID {
				return full
			}
		}
		return ""
	}

	if !unlinkedDev {
		cleanID := strings.TrimSpace(id)
		if cleanID == "" || cleanID == "." || cleanID == ".." || strings.ContainsAny(cleanID, "/\\") {
			return fmt.Errorf("invalid plugin id %q", id)
		}
		if !IsValidPluginID(cleanID) {
			if err := validateRelSyntax(cleanID); err != nil {
				return fmt.Errorf("invalid plugin id %q", id)
			}
		}
		target := installedDirForID(cleanID)
		if target == "" {
			target = filepath.Clean(filepath.Join(pluginsRoot, cleanID))
		}
		if target == pluginsRoot || filepath.Dir(target) != pluginsRoot {
			return fmt.Errorf("refusing to remove path outside plugins directory for %q", id)
		}
		if err := os.RemoveAll(target); err != nil {
			return err
		}
		st.Disabled = slices.DeleteFunc(st.Disabled, func(x string) bool { return x == id })
	} else if installedDirForID(id) == "" {
		// Only clear disabled state when no installed fallback copy remains.
		st.Disabled = slices.DeleteFunc(st.Disabled, func(x string) bool { return x == id })
	}
	return SaveState(configDir, st)
}

func copyDirSafe(srcDir, dstDir string) error {
	srcAbs, err := filepath.Abs(srcDir)
	if err != nil {
		return err
	}
	srcReal, err := filepath.EvalSymlinks(srcAbs)
	if err != nil {
		return err
	}
	var (
		totalBytes int64
		fileCount  int
	)
	return filepath.WalkDir(srcReal, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcReal, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		// Skip .git metadata when copying local plugin folders.
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.Type()&os.ModeSymlink != 0 {
			realTarget, err := filepath.EvalSymlinks(p)
			if err != nil || !isWithinDir(realTarget, srcReal) {
				return fmt.Errorf("symlink %q escapes plugin directory", rel)
			}
			return fmt.Errorf("symlink %q is not allowed in plugin package", rel)
		}
		dst := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		fileCount++
		if fileCount > MaxInstallFileCount {
			return fmt.Errorf("plugin exceeds %d file limit", MaxInstallFileCount)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if totalBytes+info.Size() > MaxInstallTotalBytes {
			return fmt.Errorf("plugin exceeds %d byte size limit", MaxInstallTotalBytes)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		n, err := io.Copy(out, io.LimitReader(in, MaxInstallTotalBytes-totalBytes+1))
		closeErr := out.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		totalBytes += n
		if totalBytes > MaxInstallTotalBytes {
			return fmt.Errorf("plugin exceeds %d byte size limit", MaxInstallTotalBytes)
		}
		return nil
	})
}

func replaceDirAtomic(staging, dest string) error {
	parent := filepath.Dir(dest)
	backupHolder, err := os.MkdirTemp(parent, ".bak-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(backupHolder)
	backup := filepath.Join(backupHolder, "old")
	hadDest := false
	if _, err := os.Stat(dest); err == nil {
		if err := osutil.ReplaceFile(dest, backup); err != nil {
			return err
		}
		hadDest = true
	}
	if err := osutil.ReplaceFile(staging, dest); err != nil {
		if hadDest {
			_ = osutil.ReplaceFile(backup, dest)
		}
		return err
	}
	return nil
}
