// Package locpack discovers, validates, merges, and dynamically mounts external
// UI localization packs from both <configDir>/locales/ and enabled MTE plugins
// onto MyGo's thread-safe i18n.Catalog.
package locpack

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing/fstest"

	"github.com/egoist/mygo/i18n"
	"golang.org/x/text/language"

	"mte/internal/loc"
	"mte/internal/osutil"
)

const (
	DirName                     = "locales"
	SourceLocale                = "zh-Hans"
	MaxFileBytes                = 4 << 20  // 4 MiB per locale JSON
	MaxArchiveBytes             = 16 << 20 // 16 MiB compressed zip archive
	MaxArchiveUncompressedBytes = 32 << 20 // 32 MiB cumulative uncompressed cap
	MaxArchiveFiles             = 128      // Maximum JSON entries per locale zip
)

// SourceKind identifies where a localization came from.
type SourceKind string

const (
	SourceBuiltin SourceKind = "builtin"
	SourcePlugin  SourceKind = "plugin"
	SourceUser    SourceKind = "user"
)

// PluginPack describes a localization file contributed by an active plugin.
type PluginPack struct {
	PluginID string
	Locale   string
	Label    string
	Fallback string
	FilePath string
}

// Meta describes a discoverable display language in MTE.
type Meta struct {
	Tag        string
	Label      string
	Fallback   string
	Builtin    bool
	Patched    bool
	Source     SourceKind
	SourcePath string
	PluginID   string
	Translated int
	Total      int
	Coverage   int // 0..100 percentage of source keys translated
}

type rawPack struct {
	tag        string
	label      string
	fallback   string
	source     SourceKind
	sourcePath string
	pluginID   string
	messages   map[string]string
}

// Registry holds built-in, plugin-contributed, and user-installed UI languages.
type Registry struct {
	mu        sync.RWMutex
	configDir string
	order     []string
	metas     map[string]Meta
	merged    map[string]map[string]string // normalized tag -> merged JSON map
	errs      []error
}

var (
	builtinOnce sync.Once
	builtinMaps map[string]map[string]string // "zh-Hans" / "en" -> raw string entries
	builtinRaw  map[string][]byte            // "zh-Hans" / "en" -> raw embedded JSON bytes
	sourceKeys  map[string]bool
)

func loadBuiltins() {
	builtinOnce.Do(func() {
		builtinMaps = make(map[string]map[string]string)
		builtinRaw = make(map[string][]byte)
		sourceKeys = make(map[string]bool)
		fsys := loc.BuiltinFS()
		for _, tag := range []string{"zh-Hans", "en"} {
			data, err := fs.ReadFile(fsys, tag+".json")
			if err != nil {
				continue
			}
			builtinRaw[tag] = data
			m, _ := parseLocaleMessages(data)
			builtinMaps[tag] = m
		}
		for k := range builtinMaps[SourceLocale] {
			if !strings.HasPrefix(k, "@") && !strings.HasPrefix(k, "mygo.") {
				sourceKeys[k] = true
			}
		}
	})
}

var (
	mountedMu   sync.Mutex
	mountedData = make(map[*i18n.Catalog]map[string]string) // cat -> tag -> deterministic JSON
	catalogGens = make(map[*i18n.Catalog]uint64)
)

// CatalogGeneration returns a monotonic counter that increments only when
// locpack actually mutates cat via ApplyTo or Reset. Callers can compare it
// across view rebuilds to distinguish catalog updates from window closes.
func CatalogGeneration(cat *i18n.Catalog) uint64 {
	if cat == nil {
		return 0
	}
	mountedMu.Lock()
	defer mountedMu.Unlock()
	return catalogGens[cat]
}

// IsBuiltinLocaleFamily reports whether tag belongs to MTE's built-in English
// or Simplified Chinese language families using CLDR/BCP 47 likely-subtags
// resolution (blocking "en*", "zh", "zh-Hans*", "zh-CN", "zh-SG", "zh-US",
// "zh-MY", "zh-001", "cmn", "cmn-Hans", etc., while allowing Traditional
// Chinese tags such as "zh-Hant", "zh-TW", "zh-HK", "zh-MO", and other
// languages).
// IsBuiltinLocaleFamily reports whether tag belongs to one of MTE's built-in
// locale families (English or Simplified Chinese) so plugins cannot spoof or
// shadow built-in security/UI copy via regional, script, or extension subtags
// (e.g. en-US, zh-CN, zh-US, cmn-Hans, zh-u-*). Traditional Chinese packs
// (zh-Hant, zh-TW, zh-HK, zh-MO) and all other languages remain allowed.
func IsBuiltinLocaleFamily(tag string) bool {
	norm := i18n.Normalize(tag)
	if norm == "" {
		return false
	}
	parsed, err := language.Parse(norm)
	if err != nil {
		return false
	}
	base, script, region := parsed.Raw()
	switch base.String() {
	case "en":
		return true
	case "zh", "cmn":
		if script.String() == "Hant" {
			return false
		}
		if script.String() == "Zzzz" {
			switch region.String() {
			case "TW", "HK", "MO":
				return false
			}
		}
		return true
	}
	return false
}

// New scans <configDir>/locales/ and pluginPacks, validates and merges them,
// and returns a Registry ready to mount onto loc.Catalog.
func New(configDir string, pluginPacks []PluginPack) (*Registry, []error) {
	loadBuiltins()
	r := &Registry{
		configDir: strings.TrimSpace(configDir),
		metas:     make(map[string]Meta),
		merged:    make(map[string]map[string]string),
	}

	total := len(sourceKeys)
	r.addBuiltinMeta("zh-Hans", "简体中文", total)
	r.addBuiltinMeta("en", "English", total)

	packs := make(map[string]*rawPack)

	// 1. Plugin-contributed localizations.
	// Security boundary: plugins cannot override built-in zh-Hans or en catalogs
	// (preventing tier-1 unapproved plugins from spoofing security dialogs);
	// patching built-in languages is reserved for the user's own <configDir>/locales/.
	for _, pp := range pluginPacks {
		rp, warns, err := loadPackFile(pp.FilePath, pp.Locale, pp.Label, pp.Fallback, SourcePlugin, pp.PluginID)
		r.errs = append(r.errs, warns...)
		if err != nil {
			r.errs = append(r.errs, err)
			continue
		}
		if IsBuiltinLocaleFamily(rp.tag) {
			r.errs = append(r.errs, fmt.Errorf("plugin %s: overriding built-in locale family %q is not allowed", pp.PluginID, rp.tag))
			continue
		}
		packs[rp.tag] = rp
	}

	// 2. Loose user localizations in <configDir>/locales/ (overrides plugin packs).
	if r.configDir != "" {
		userPacks, userErrs := scanLocalesDir(filepath.Join(r.configDir, DirName))
		r.errs = append(r.errs, userErrs...)
		for _, rp := range userPacks {
			packs[rp.tag] = rp
		}
	}

	// Sort tags deterministically.
	extTags := make([]string, 0, len(packs))
	for tag := range packs {
		extTags = append(extTags, tag)
	}
	slices.Sort(extTags)

	resolvedCache := make(map[string]map[string]string, len(packs))
	var resolveBase func(tag string, visiting map[string]bool) map[string]string
	resolveBase = func(tag string, visiting map[string]bool) map[string]string {
		if cached, ok := resolvedCache[tag]; ok {
			return cached
		}
		if visiting[tag] {
			return builtinMaps["en"]
		}
		visiting[tag] = true
		defer delete(visiting, tag)

		rp, hasPack := packs[tag]
		if !hasPack {
			if bm, ok := builtinMaps[tag]; ok {
				return bm
			}
			return builtinMaps["en"]
		}
		merged := make(map[string]string)
		isBuiltin := tag == SourceLocale || tag == "en"
		if isBuiltin {
			maps.Copy(merged, builtinMaps[tag])
		} else {
			fb := i18n.Normalize(rp.fallback)
			if fb == "" {
				fb = "en"
			}
			maps.Copy(merged, resolveBase(fb, visiting))
		}
		maps.Copy(merged, rp.messages)
		resolvedCache[tag] = merged
		return merged
	}

	for _, tag := range extTags {
		rp := packs[tag]
		fb := i18n.Normalize(rp.fallback)
		if fb == "" && tag != SourceLocale && tag != "en" {
			fb = "en"
		}

		isBuiltin := tag == SourceLocale || tag == "en"
		merged := maps.Clone(resolveBase(tag, make(map[string]bool)))
		r.merged[tag] = merged

		translated := countTranslated(rp.messages)
		if isBuiltin {
			translated = countTranslated(merged)
		}
		cov := 100
		if total > 0 {
			cov = min(100, (translated*100)/total)
		}
		label := strings.TrimSpace(rp.label)
		if label == "" {
			if isBuiltin {
				label = r.metas[tag].Label
			} else {
				label = DefaultLabel(tag)
			}
		}
		if _, exists := r.metas[tag]; !exists {
			r.order = append(r.order, tag)
		}
		r.metas[tag] = Meta{
			Tag:        tag,
			Label:      label,
			Fallback:   fb,
			Builtin:    isBuiltin,
			Patched:    isBuiltin,
			Source:     rp.source,
			SourcePath: rp.sourcePath,
			PluginID:   rp.pluginID,
			Translated: translated,
			Total:      total,
			Coverage:   cov,
		}
	}

	return r, slices.Clone(r.errs)
}

func (r *Registry) addBuiltinMeta(tag, label string, total int) {
	translated := countTranslated(builtinMaps[tag])
	cov := 100
	if total > 0 {
		cov = min(100, (translated*100)/total)
	}
	r.order = append(r.order, tag)
	r.metas[tag] = Meta{
		Tag:        tag,
		Label:      label,
		Builtin:    true,
		Source:     SourceBuiltin,
		Translated: translated,
		Total:      total,
		Coverage:   cov,
	}
}

func countTranslated(msgs map[string]string) int {
	if len(sourceKeys) == 0 {
		return len(msgs)
	}
	n := 0
	for k := range sourceKeys {
		if v, ok := msgs[k]; ok && strings.TrimSpace(v) != "" {
			n++
		}
	}
	return n
}

// DefaultLabel returns the native autonym for a BCP 47 tag, falling back to tag.
func DefaultLabel(tag string) string {
	switch tag {
	case "zh-Hans":
		return "简体中文"
	case "zh-Hant":
		return "繁體中文"
	case "en":
		return "English"
	}
	if auto := strings.TrimSpace(i18n.Autonym(tag)); auto != "" {
		return auto
	}
	return tag
}

// Dir returns <configDir>/locales or "" if no configDir is set.
func (r *Registry) Dir() string {
	if r == nil || r.configDir == "" {
		return ""
	}
	return filepath.Join(r.configDir, DirName)
}

// All returns metadata for every available language (built-in first, then external sorted).
func (r *Registry) All() []Meta {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Meta, 0, len(r.order))
	for _, tag := range r.order {
		out = append(out, r.metas[tag])
	}
	return out
}

// Tags returns all supported locale tags in display order.
func (r *Registry) Tags() []string {
	if r == nil {
		return []string{"zh-Hans", "en"}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.order)
}

// Lookup finds language metadata by exact or normalized BCP 47 tag.
func (r *Registry) Lookup(tag string) (Meta, bool) {
	if r == nil {
		return Meta{}, false
	}
	norm := i18n.Normalize(tag)
	r.mu.RLock()
	defer r.mu.RUnlock()
	if m, ok := r.metas[tag]; ok {
		return m, true
	}
	if norm != "" {
		if m, ok := r.metas[norm]; ok {
			return m, true
		}
	}
	return Meta{}, false
}

// LabelFor returns a human-readable display name for tag.
func (r *Registry) LabelFor(tag string) string {
	if m, ok := r.Lookup(tag); ok && m.Label != "" {
		return m.Label
	}
	return DefaultLabel(tag)
}

// ApplyTo mounts all external and patched localization packs onto cat,
// restoring built-in languages if a previous patch was removed and removing
// any previously mounted external tags that are no longer present.
// When the effective catalog payload is identical to what is already mounted,
// ApplyTo is a no-op so it does not trigger unnecessary UI view rebuilds.
func (r *Registry) ApplyTo(cat *i18n.Catalog) error {
	if cat == nil {
		return nil
	}
	loadBuiltins()

	mountedMu.Lock()
	defer mountedMu.Unlock()

	prev := mountedData[cat]
	if prev == nil {
		prev = make(map[string]string)
	}

	next := make(map[string]string)
	mapFS := make(fstest.MapFS)

	if r != nil {
		r.mu.RLock()
		for tag, msgs := range r.merged {
			data, err := json.Marshal(msgs)
			if err != nil {
				r.mu.RUnlock()
				return err
			}
			encoded := string(data)
			next[tag] = encoded
			if prev[tag] != encoded {
				mapFS[tag+".json"] = &fstest.MapFile{Data: data}
			}
		}
		r.mu.RUnlock()
	}

	// Restore any previously patched built-in languages back to embedded bytes.
	for _, bTag := range []string{SourceLocale, "en"} {
		if _, wasPatched := prev[bTag]; wasPatched {
			if _, stillPatched := next[bTag]; !stillPatched {
				if raw, ok := builtinRaw[bTag]; ok {
					mapFS[bTag+".json"] = &fstest.MapFile{Data: raw}
				}
			}
		}
	}

	var toRemove []string
	for tag := range prev {
		if _, exists := next[tag]; !exists && tag != SourceLocale && tag != "en" {
			toRemove = append(toRemove, tag)
		}
	}

	if len(mapFS) == 0 && len(toRemove) == 0 {
		return nil
	}

	catalogGens[cat]++
	if len(mapFS) > 0 {
		if err := cat.Set(mapFS); err != nil {
			catalogGens[cat]--
			return err
		}
	}
	if len(toRemove) > 0 {
		slices.Sort(toRemove)
		if err := cat.Remove(toRemove...); err != nil {
			if len(mapFS) == 0 {
				catalogGens[cat]--
			}
			return err
		}
	}
	mountedData[cat] = next
	return nil
}

// Reset restores cat to its pristine built-in state (zh-Hans and en only).
// Primarily used for clean test isolation.
func Reset(cat *i18n.Catalog) error {
	if cat == nil {
		return nil
	}
	loadBuiltins()

	mountedMu.Lock()
	defer mountedMu.Unlock()

	prev := mountedData[cat]
	if len(prev) == 0 {
		return nil
	}
	var toRemove []string
	for tag := range prev {
		if tag != SourceLocale && tag != "en" {
			toRemove = append(toRemove, tag)
		}
	}
	mapFS := make(fstest.MapFS)
	for _, bTag := range []string{SourceLocale, "en"} {
		if _, wasPatched := prev[bTag]; wasPatched {
			if raw, ok := builtinRaw[bTag]; ok {
				mapFS[bTag+".json"] = &fstest.MapFile{Data: raw}
			}
		}
	}
	if len(mapFS) > 0 || len(toRemove) > 0 {
		catalogGens[cat]++
	}
	if len(mapFS) > 0 {
		if err := cat.Set(mapFS); err != nil {
			return err
		}
	}
	if len(toRemove) > 0 {
		slices.Sort(toRemove)
		if err := cat.Remove(toRemove...); err != nil {
			return err
		}
	}
	delete(mountedData, cat)
	return nil
}

// ExportTemplate writes a starter JSON localization template based on baseLocale
// ("en" or "zh-Hans") to destPath.
func ExportTemplate(destPath, baseLocale string) error {
	loadBuiltins()
	if baseLocale != SourceLocale {
		baseLocale = "en"
	}
	raw, ok := builtinRaw[baseLocale]
	if !ok {
		return fmt.Errorf("built-in locale %q unavailable", baseLocale)
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(destPath, raw, 0o644)
}

func scanLocalesDir(dir string) ([]*rawPack, []error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, []error{fmt.Errorf("locales: %w", err)}
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		names = append(names, e.Name())
	}
	slices.Sort(names)

	var (
		out  []*rawPack
		errs []error
	)
	for _, name := range names {
		full := filepath.Join(dir, name)
		info, err := os.Stat(full)
		if err != nil {
			errs = append(errs, fmt.Errorf("locales/%s: %w", name, err))
			continue
		}
		if info.IsDir() {
			subPacks, subErrs := scanLooseSubdir(full)
			out = append(out, subPacks...)
			errs = append(errs, subErrs...)
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		switch ext {
		case ".json":
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			if strings.EqualFold(stem, "template") {
				continue
			}
			rp, warns, err := loadPackFile(full, stem, "", "", SourceUser, "")
			errs = append(errs, warns...)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			out = append(out, rp)
		case ".zip":
			zPacks, zErrs := scanLocaleZip(full)
			out = append(out, zPacks...)
			errs = append(errs, zErrs...)
		}
	}
	return out, errs
}

func scanLooseSubdir(dir string) ([]*rawPack, []error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, []error{fmt.Errorf("%s: %w", filepath.Base(dir), err)}
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".json") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	var (
		out  []*rawPack
		errs []error
	)
	for _, name := range names {
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		if strings.EqualFold(stem, "manifest") || strings.EqualFold(stem, "package") || strings.EqualFold(stem, "template") {
			continue
		}
		rp, warns, err := loadPackFile(filepath.Join(dir, name), stem, "", "", SourceUser, "")
		errs = append(errs, warns...)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, rp)
	}
	return out, errs
}

func scanLocaleZip(zipPath string) ([]*rawPack, []error) {
	info, err := os.Stat(zipPath)
	if err != nil {
		return nil, []error{err}
	}
	if info.Size() > MaxArchiveBytes {
		return nil, []error{fmt.Errorf("%s: exceeds %d byte limit", filepath.Base(zipPath), MaxArchiveBytes)}
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, []error{fmt.Errorf("%s: %w", filepath.Base(zipPath), err)}
	}
	defer zr.Close()

	var (
		out        []*rawPack
		errs       []error
		totalBytes int64
		fileCount  int
	)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		clean := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "..") || strings.HasPrefix(clean, "__MACOSX/") {
			continue
		}
		if !strings.EqualFold(path.Ext(clean), ".json") {
			continue
		}
		base := path.Base(clean)
		stem := strings.TrimSuffix(base, path.Ext(base))
		if strings.EqualFold(stem, "manifest") || strings.EqualFold(stem, "package") || strings.EqualFold(stem, "template") {
			continue
		}
		fileCount++
		if fileCount > MaxArchiveFiles {
			errs = append(errs, fmt.Errorf("%s: exceeds %d JSON file limit", filepath.Base(zipPath), MaxArchiveFiles))
			break
		}
		rc, err := f.Open()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s (%s): %w", filepath.Base(zipPath), clean, err))
			continue
		}
		remaining := MaxArchiveUncompressedBytes - totalBytes
		entryLimit := int64(MaxFileBytes)
		if remaining < entryLimit {
			entryLimit = remaining
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, entryLimit+1))
		rc.Close()
		if readErr != nil {
			errs = append(errs, fmt.Errorf("%s (%s): %w", filepath.Base(zipPath), clean, readErr))
			continue
		}
		totalBytes += int64(len(data))
		if totalBytes > MaxArchiveUncompressedBytes {
			errs = append(errs, fmt.Errorf("%s: exceeds %d byte uncompressed limit", filepath.Base(zipPath), MaxArchiveUncompressedBytes))
			break
		}
		if int64(len(data)) > MaxFileBytes {
			errs = append(errs, fmt.Errorf("%s (%s): exceeds %d byte limit", filepath.Base(zipPath), clean, MaxFileBytes))
			continue
		}
		rp, warns, err := parsePackBytes(data, zipPath, stem, "", "", SourceUser, "")
		errs = append(errs, warns...)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, rp)
	}
	return out, errs
}

func loadPackFile(filePath, tagHint, labelHint, fallbackHint string, source SourceKind, pluginID string) (*rawPack, []error, error) {
	data, err := osutil.ReadRegularFileLimited(filePath, MaxFileBytes)
	if err != nil {
		return nil, nil, err
	}
	return parsePackBytes(data, filePath, tagHint, labelHint, fallbackHint, source, pluginID)
}

func parsePackBytes(data []byte, sourcePath, tagHint, labelHint, fallbackHint string, source SourceKind, pluginID string) (*rawPack, []error, error) {
	var rawObj map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawObj); err != nil {
		return nil, nil, fmt.Errorf("%s: invalid JSON: %w", filepath.Base(sourcePath), err)
	}
	metaString := func(key string) string {
		raw, ok := rawObj[key]
		if !ok {
			return ""
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return strings.TrimSpace(s)
		}
		return ""
	}
	tag := tagHint
	if t := metaString("@@locale"); t != "" && (source == SourceUser || tag == "") {
		tag = t
	}
	norm := i18n.Normalize(tag)
	if norm == "" || i18n.IsPseudo(norm) {
		return nil, nil, fmt.Errorf("%s: invalid BCP 47 locale tag %q", filepath.Base(sourcePath), tag)
	}
	label := strings.TrimSpace(labelHint)
	if label == "" {
		label = metaString("@@label")
	}
	fallback := strings.TrimSpace(fallbackHint)
	if fallback == "" {
		fallback = metaString("@@fallback")
	}

	msgs := make(map[string]string, len(rawObj))
	var warns []error
	for k, rawVal := range rawObj {
		if strings.HasPrefix(k, "@") {
			continue
		}
		var val string
		if err := json.Unmarshal(rawVal, &val); err != nil {
			continue
		}
		if strings.TrimSpace(val) == "" {
			continue
		}
		if _, err := i18n.ParseMessage(val); err != nil {
			warns = append(warns, fmt.Errorf("%s [%s]: invalid ICU message for key %q: %w", filepath.Base(sourcePath), norm, k, err))
			continue
		}
		msgs[k] = val
	}
	return &rawPack{
		tag:        norm,
		label:      label,
		fallback:   fallback,
		source:     source,
		sourcePath: sourcePath,
		pluginID:   pluginID,
		messages:   msgs,
	}, warns, nil
}

func parseLocaleMessages(data []byte) (map[string]string, error) {
	var rawObj map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawObj); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rawObj))
	for k, rawVal := range rawObj {
		if strings.HasPrefix(k, "@") {
			continue
		}
		var s string
		if json.Unmarshal(rawVal, &s) == nil {
			out[k] = s
		}
	}
	return out, nil
}
