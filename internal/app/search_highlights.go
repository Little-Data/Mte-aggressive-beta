package app

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mte/internal/workspace"
)

const (
	maxSearchHighlightsPerFile  = 2000
	maxLiveSearchHighlightBytes = 256 << 10
)

// searchHighlightState is an immutable snapshot of active sidebar search
// results used to decorate matching ranges in open text editors.
type searchHighlightState struct {
	root     string
	query    string
	options  workspace.SearchOptions
	files    map[string][]workspace.ContentMatch
	versions map[string]uint64
	focused  workspace.ContentMatch
}

func (f *searchControls) setHighlights(st *searchHighlightState) {
	if f == nil || f.highlights == nil {
		return
	}
	f.highlights.Set(st)
}

func (f *searchControls) clearHighlights() {
	f.setHighlights(nil)
}

func (f *searchControls) focusHighlight(m workspace.ContentMatch) {
	if f == nil || f.highlights == nil || m.Line == 0 || m.Path == "" {
		return
	}
	cur := f.highlights.Peek()
	if cur == nil || cur.focused == m {
		return
	}
	next := *cur
	next.focused = m
	f.highlights.Set(&next)
}

func (a *app) watchSearchHighlights(d *document) {
	if a == nil || d == nil || d.edit == nil || a.searchOptions.highlights == nil {
		return
	}
	type key struct {
		state   *searchHighlightState
		version uint64
		palette *themePalette
	}
	ui.Watch(func() key {
		return key{
			state:   a.searchOptions.highlights.Get(),
			version: d.edit.Version(),
			palette: a.currentPalette(),
		}
	}, func(k, _ key) {
		a.applyDocSearchHighlights(d, k.state, k.palette)
	})
}

func (a *app) applyDocSearchHighlights(d *document, st *searchHighlightState, p *themePalette) {
	if d == nil || d.edit == nil {
		return
	}
	if st == nil || d.isUntitled() || st.query == "" || st.root == "" || a.root.Peek() != st.root {
		d.setSearchHighlights(nil, nil)
		return
	}
	rel := a.relative(d.path)
	hits, ok := st.files[rel]
	if !ok || len(hits) == 0 {
		d.setSearchHighlights(nil, nil)
		return
	}
	buf := d.edit.Buffer
	curVer := buf.Version()
	trackedVer, tracked := st.versions[rel]
	matches := hits
	if (tracked && curVer != trackedVer) || (!tracked && (d.dirty() || curVer != 0)) {
		if buf.Len() > maxLiveSearchHighlightBytes {
			d.setSearchHighlights(nil, nil)
			return
		}
		live, err := workspace.MatchBuffer(buf.String(), st.query, st.options, maxSearchHighlightsPerFile)
		if err != nil || len(live) == 0 {
			d.setSearchHighlights(nil, nil)
			return
		}
		matches = live
	}
	if p == nil {
		p = a.palette()
	}
	activeColor := p.searchMatchBG
	otherColor := p.searchMatchOtherBG
	lineCount := buf.LineCount()
	bgs := make([]editor.TextBackground, 0, min(len(matches), maxSearchHighlightsPerFile))
	marks := make([]editor.ScrollMark, 0, min(len(matches), maxSearchHighlightsPerFile))
	focused := st.focused
	hasFocused := focused.Line > 0 && focused.Path == rel
	lastMarkLine := -1
	for _, m := range matches {
		lineIdx := m.Line - 1
		col := m.Column - 1
		if lineIdx < 0 || lineIdx >= lineCount || col < 0 || m.Length <= 0 {
			continue
		}
		if col+m.Length > len(buf.Line(lineIdx)) {
			continue
		}
		start := buf.Offset(editor.Pos{Line: lineIdx, Col: col})
		end := start + m.Length
		isFocused := hasFocused && m.Line == focused.Line && m.Column == focused.Column && m.Length == focused.Length
		color := otherColor
		if isFocused {
			color = activeColor
		}
		if len(bgs) < maxSearchHighlightsPerFile {
			bgs = append(bgs, editor.TextBackground{Start: start, End: end, Color: color})
		} else if isFocused {
			bgs[len(bgs)-1] = editor.TextBackground{Start: start, End: end, Color: color}
		}
		if lineIdx != lastMarkLine {
			if len(marks) < maxSearchHighlightsPerFile {
				marks = append(marks, editor.ScrollMark{Start: lineIdx, End: lineIdx + 1, Color: color})
				lastMarkLine = lineIdx
			} else if isFocused {
				marks[len(marks)-1] = editor.ScrollMark{Start: lineIdx, End: lineIdx + 1, Color: color}
				lastMarkLine = lineIdx
			}
		} else if isFocused && len(marks) > 0 {
			marks[len(marks)-1].Color = activeColor
		}
	}
	d.setSearchHighlights(bgs, marks)
}
