package app

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"

	"github.com/egoist/mygo/i18n"

	"mte/internal/loc"
	"mte/internal/locpack"
	"mte/internal/settings"
)

const (
	openLocalesFolderAction    = "__mte_open_locales_folder__"
	exportLocaleTemplateAction = "__mte_export_locale_template__"
)

func displayLanguageOptions(reg *locpack.Registry) []string {
	out := []string{"system"}
	if reg == nil {
		return append(out, "zh-Hans", "en")
	}
	for _, m := range reg.All() {
		out = append(out, m.Tag)
	}
	return out
}

func displayLanguageLabel(reg *locpack.Registry, tag string) string {
	if tag == "system" || tag == "" {
		return loc.FollowSystem()
	}
	if reg != nil {
		return reg.LabelFor(tag)
	}
	return locpack.DefaultLabel(tag)
}

func (a *app) reloadLocpacks() *locpack.Registry {
	return a.reloadLocpacksLocal(true)
}

func (a *app) reloadLocpacksLocal(broadcast bool) *locpack.Registry {
	if a == nil {
		return nil
	}
	var pluginPacks []locpack.PluginPack
	if a.plugins != nil {
		var pErrs []error
		pluginPacks, pErrs = pluginLocpackInputs(a.plugins.registry())
		for _, err := range pErrs {
			if a.output != nil {
				a.output.log(outputChannelApp, outputLevelWarning, "locpack: "+err.Error())
			}
		}
	}
	cfgDir := a.baseStore().Dir
	reg, errs := locpack.New(cfgDir, pluginPacks)
	for _, err := range errs {
		if a.output != nil {
			a.output.log(outputChannelApp, outputLevelWarning, "locpack: "+err.Error())
		}
	}
	if cfgDir != "" || len(pluginPacks) > 0 {
		if err := reg.ApplyTo(loc.Catalog); err != nil && a.output != nil {
			a.output.log(outputChannelApp, outputLevelWarning, "locpack apply: "+err.Error())
		}
	}
	a.applyLocpackRegistry(reg, broadcast)
	if broadcast && a.manager != nil {
		a.manager.syncLocpacks(a, reg)
	}
	return reg
}

func (a *app) applyLocpackRegistry(reg *locpack.Registry, persistFallback bool) {
	if a == nil {
		return
	}
	if a.plugins != nil {
		a.plugins.mu.Lock()
		a.plugins.locpacks = reg
		a.plugins.mu.Unlock()
		a.plugins.bump()
	}
	if a.prefs != nil {
		a.prefs.locpacks = reg
		if curLang := a.pref(displayLanguage); curLang != "" && curLang != "system" && reg != nil {
			if _, ok := reg.Lookup(curLang); !ok {
				if persistFallback && a.plugins != nil && a.plugins.hasUI() {
					a.changePreference(userScope, displayLanguage, "system")
				} else {
					next := maps.Clone(a.prefs.layers[userScope].Peek())
					if next == nil {
						next = settings.Values{}
					}
					delete(next, displayLanguage)
					a.prefs.layers[userScope].Set(next)
					if a.setLocale != nil {
						a.setLocale("")
					}
				}
			}
		}
	}
}

func (a *app) openLocalesFolder() {
	dir := ""
	if a.plugins != nil && a.plugins.locpackRegistry() != nil {
		dir = a.plugins.locpackRegistry().Dir()
	} else if base := a.baseStore().Dir; base != "" {
		dir = filepath.Join(base, locpack.DirName)
	}
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o755)
	a.files.reveal(dir)
}

func (a *app) exportLocaleTemplate() {
	dir := ""
	if a.plugins != nil && a.plugins.locpackRegistry() != nil {
		dir = a.plugins.locpackRegistry().Dir()
	} else if base := a.baseStore().Dir; base != "" {
		dir = filepath.Join(base, locpack.DirName)
	}
	if dir == "" {
		return
	}
	dest := filepath.Join(dir, "template.json")
	if err := locpack.ExportTemplate(dest, "en"); err != nil {
		a.notifyError("", err.Error(), "")
		return
	}
	a.notifyInfo("", loc.DisplayLanguageTemplateExported(shortenHomePath(dest)))
	a.openFile(dest, 0, 0)
}

// openDisplayLanguagePicker mirrors openIconThemePicker: hot-scans external
// language packs on open, shows built-in and external packs with translation
// coverage, and offers quick actions to open the locales folder or export a
// starter template.
func (a *app) openDisplayLanguagePicker() {
	reg := a.reloadLocpacks()
	current := a.pref(displayLanguage)
	if current == "" {
		current = "system"
	}
	if current != "system" {
		if norm := i18n.Normalize(current); norm != "" {
			current = norm
		}
	}

	hintFor := func(id string) string {
		if id == current {
			return loc.ThemeCurrent()
		}
		return ""
	}

	items := []pickItem{{
		ID:       "system",
		Title:    loc.FollowSystem(),
		Detail:   "System",
		Keywords: "system auto follow 跟随系统 自动",
		Group:    loc.FollowSystem(),
		Hint:     hintFor("system"),
	}}

	if reg != nil {
		var builtins, externals []locpack.Meta
		for _, m := range reg.All() {
			if m.Builtin {
				builtins = append(builtins, m)
			} else {
				externals = append(externals, m)
			}
		}
		for _, m := range builtins {
			detail := m.Tag
			if m.Patched {
				detail = fmt.Sprintf("%s · %s", m.Tag, loc.DisplayLanguageCoverage(strconv.Itoa(m.Coverage)))
			}
			items = append(items, pickItem{
				ID:       m.Tag,
				Title:    m.Label,
				Detail:   detail,
				Keywords: m.Tag + " " + m.Label + " builtin 内置",
				Group:    loc.DisplayLanguageGroupBuiltin(),
				Hint:     hintFor(m.Tag),
			})
		}
		for _, m := range externals {
			detail := fmt.Sprintf("%s · %s", m.Tag, loc.DisplayLanguageCoverage(strconv.Itoa(m.Coverage)))
			if m.PluginID != "" {
				detail += " · " + m.PluginID
			}
			items = append(items, pickItem{
				ID:       m.Tag,
				Title:    m.Label,
				Detail:   detail,
				Keywords: m.Tag + " " + m.Label + " " + m.PluginID + " locale language pack 语言包",
				Group:    loc.DisplayLanguageGroupExternal(),
				Hint:     hintFor(m.Tag),
			})
		}
		if reg.Dir() != "" {
			items = append(items,
				pickItem{
					ID:       openLocalesFolderAction,
					Title:    loc.DisplayLanguageOpenFolder(),
					Detail:   loc.DisplayLanguageOpenFolderDetail(),
					Keywords: "open locales folder directory 打开 语言包 目录",
					Icon:     openIcon,
					Group:    loc.DisplayLanguageGroupExternal(),
				},
				pickItem{
					ID:       exportLocaleTemplateAction,
					Title:    loc.DisplayLanguageExportTemplate(),
					Detail:   loc.DisplayLanguageExportTemplateDetail(),
					Keywords: "export template json translate 导出 翻译 模板",
					Icon:     newFileIcon,
					Group:    loc.DisplayLanguageGroupExternal(),
				},
			)
		}
	}

	a.showPicker(&statusPicker{
		title:   loc.DisplayLanguagePickerTitle(),
		items:   items,
		initial: current,
		choose: func(id string) {
			switch id {
			case openLocalesFolderAction:
				a.openLocalesFolder()
				return
			case exportLocaleTemplateAction:
				a.exportLocaleTemplate()
				return
			}
			a.changePreference(userScope, displayLanguage, id)
		},
	})
}
