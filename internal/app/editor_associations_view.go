package app

import (
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mte/internal/loc"
	"mte/internal/settings"
)

func orderedAssociationPatterns(rules map[string]string) []string {
	patterns := make([]string, 0, len(rules))
	for pattern, id := range rules {
		if pattern != "" && id != "" {
			patterns = append(patterns, pattern)
		}
	}
	slices.Sort(patterns)
	return patterns
}

func (a *app) editorAssociationsEditor(scope int) {
	reg := a.editorRegistry()
	specs := reg.allFileEditors()
	options := make([]string, 0, len(specs))
	for _, spec := range specs {
		options = append(options, string(spec.ID))
	}
	// nil shows the list; pointer to "" adds a new association; pointer to a pattern edits its pattern.
	editing := ui.NewSignal[*string](nil)

	type assocState struct {
		userRaw string
		wsRaw   string
		editing string
		adding  bool
	}
	state := func() assocState {
		st := assocState{
			userRaw: a.prefs.layers[userScope].Get()[editorAssociations],
		}
		if scope == workspaceScope {
			st.wsRaw = a.prefs.layers[workspaceScope].Get()[editorAssociations]
		}
		if cur := editing.Get(); cur != nil {
			if *cur == "" {
				st.adding = true
			} else {
				st.editing = *cur
			}
		}
		return st
	}

	ui.DynamicOn(state, func(st assocState) {
		rules := a.prefs.editorAssociationsMap(scope)
		patterns := orderedAssociationPatterns(rules)
		cancel := func() { editing.Set(nil) }
		ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(2)).Children(func() {
			if len(patterns) == 0 && !st.adding {
				ui.Text(loc.EditorAssociationEmpty()).Style(s.FontSize(12), s.TextColor(pickMuted), s.Padding(2, 0, 4, 0))
			}
			for _, pattern := range patterns {
				p := pattern
				if st.editing == p {
					a.editorAssociationInput(scope, p, editorID(rules[p]), rules, options, cancel)
					continue
				}
				id := editorID(rules[p])
				selected := ui.NewSignal(string(id))
				ui.Row().Group().Style(fixedRow, s.Width(s.Fill), s.Height(30), s.PaddingX(6), s.Gap(8),
					a.themeStyle(tpHoverFocusBG)).Children(func() {
					label := ui.Text(p).Style(single, s.Width(180), s.NoShrink(true), s.Font("monospace"), s.FontSize(13)).Tooltip(p)
					if !settings.ValidEditorAssociationPattern(p) {
						label.Style(s.TextColor(red)).Tooltip(loc.EditorAssociationInvalid())
					}
					ui.SelectNamed(selected, options, func(opt string) string {
						return reg.labelFor(editorID(opt))
					}).Label(loc.EditorAssociationEditor()+" "+p).Style(s.Width(200), s.NoShrink(true), s.Height(26), s.Radius(4),
						s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
						OnChange(func() {
							a.setEditorAssociation(scope, p, p, editorID(selected.Peek()))
						})
					ui.Box().Style(flex)
					iconButton(exclusionEditIcon, loc.EditorAssociationEdit(p), func() { editing.Set(&p) }).Style(exclusionTool)
					iconButton(closeIcon, loc.EditorAssociationRemove(p), func() { a.setEditorAssociation(scope, p, "", "") }).Style(exclusionTool)
				})
			}
			if !st.adding && st.editing == "" {
				ui.Row().Style(fixedRow, s.PaddingTop(4)).Children(func() {
					ui.PrimaryButton(loc.EditorAssociationAdd()).Style(s.Height(26), s.Radius(3), s.PaddingX(10)).
						OnClick(func() { editing.Set(new(string)) })
				})
			} else if st.adding {
				a.editorAssociationInput(scope, "", editorText, rules, options, cancel)
			}
		})
	})
}

func (a *app) editorAssociationInput(scope int, previous string, currentEditor editorID, rules map[string]string, options []string, cancel func()) {
	reg := a.editorRegistry()
	if currentEditor == "" || !slices.Contains(options, string(currentEditor)) {
		currentEditor = editorText
	}
	text := ui.NewSignal(previous)
	chosen := ui.NewSignal(string(currentEditor))
	problem := ui.NewSignal("")

	apply := func() {
		next := strings.TrimSpace(text.Peek())
		nextID := editorID(chosen.Peek())
		switch {
		case next == "" || !settings.ValidEditorAssociationPattern(next):
			problem.Set(loc.EditorAssociationInvalid())
		case next != previous && rules[next] != "":
			problem.Set(loc.EditorAssociationDuplicate())
		case next == previous && editorID(rules[previous]) == nextID:
			cancel()
		default:
			a.setEditorAssociation(scope, previous, next, nextID)
			cancel()
		}
	}

	ui.Row().Style(fixedRow, s.Width(s.Fill), s.Height(32), s.PaddingX(6), s.Gap(6)).OnShortcut(0, ui.KeyEscape, cancel).Children(func() {
		in := ui.TextInputBase(text).Placeholder(loc.EditorAssociationPatternPlaceholder()).OnSubmit(apply).OnChange(func() { problem.Set("") })
		in.Label(loc.EditorAssociationPattern()).Error(problem).FocusRing(false).Style(a.themeStyle(tpPickInput), s.Width(180), s.Height(26), s.NoShrink(true), s.Radius(2), s.Font("monospace"),
			s.When(func() bool { return problem.Get() != "" }, s.BorderColor(red)))
		in.SetTextSelection(0, utf8.RuneCountInString(previous)).Focus()

		ui.SelectNamed(chosen, options, func(opt string) string {
			return reg.labelFor(editorID(opt))
		}).Label(loc.EditorAssociationEditor()).Style(s.Width(200), s.NoShrink(true), s.Height(26), s.Radius(4),
			s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
		ui.Box().Style(flex)

		ui.PrimaryButton(loc.ExcludeApply()).Style(s.Height(26), s.PaddingX(10), s.Radius(3)).OnClick(apply)
		ui.Button(loc.Cancel()).Style(s.Height(26), s.PaddingX(10), s.Radius(3)).OnClick(cancel)
	})
	ui.Show(func() bool { return problem.Get() != "" }, func() {
		ui.Text(problem).Role(ui.RoleAlert).Style(small, s.TextColor(red), s.PaddingLeft(6))
	})
}
