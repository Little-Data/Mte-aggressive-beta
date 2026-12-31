package app

import (
	"encoding/json"
	"path/filepath"
	"slices"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"mte/internal/pathutil"
	"mte/internal/textfile"
)

// tabDragMaxModified caps the unsaved text a dragged tab carries: a
// payload the OS drag loop would strain under drops the modification,
// and the target opens the file as it is on disk.
const tabDragMaxModified = 8 << 20

// tabDragPayload is a tab serialized for another instance of the
// application. Plain file tabs carry one; special tabs (diffs, panels,
// untitled) send an empty path, which the target ignores.
type tabDragPayload struct {
	V        int    `json:"v"`
	Path     string `json:"path,omitempty"`
	Dirty    bool   `json:"dirty,omitempty"`
	Modified string `json:"modified,omitempty"`
	Encoding string `json:"encoding,omitempty"`
	Ending   string `json:"ending,omitempty"`
	Pin      bool   `json:"pin,omitempty"`
}

// tabDragData is what a tab offers while it drags: the typed document
// rides along for drop handlers in this process, and the bytes cross to
// another instance through the system drag.
func (a *app) tabDragData(d *document) transfer.Data {
	p := tabDragPayload{V: 1}
	if d.path != "" && d.diff == nil && !d.isUntitled() && d.panelView == "" &&
		!d.workspaceTrust && d.multiDiff == nil && !d.forcedBinary {
		p.Path = d.path
		if d.edit != nil && d.modified() {
			if text := d.edit.Buffer.String(); len(text) <= tabDragMaxModified {
				p.Dirty = true
				p.Modified = text
				p.Encoding = string(d.encoding.Peek())
				p.Ending = d.ending.Peek()
			}
		}
		if d.pinned.Peek() {
			p.Pin = true
		}
	}
	b, err := json.Marshal(p)
	if err != nil {
		b = []byte(`{"v":1}`)
	}
	return transfer.New(transfer.NewItem(transfer.Bytes(mteTabDragFormat, b)))
}

// attachTabImportTarget makes the element take tabs dragged from another
// instance, opening the dropped file in group. Drops from this process
// land on the typed document handlers instead, which run first.
func (a *app) attachTabImportTarget(el ui.Element, group func() *editorGroup) ui.Element {
	over := ui.NewSignal(false)
	el.OnDataDragOver(func(offer transfer.Offer, in bool) {
		_, offered := offer.Preferred(mteTabDragFormat)
		over.Set(in && offered)
	})
	el.OnDataDrop(transfer.DropOptions{
		Formats:    []transfer.Format{mteTabDragFormat},
		Operations: transfer.Copy | transfer.Move,
		// The painted cue below stands in for the system badge.
		HideSystemBadge: true,
	}, func(drop transfer.Drop) {
		over.Set(false)
		b, err := drop.Data.Read(mteTabDragFormat)
		if err != nil {
			return
		}
		var p tabDragPayload
		if json.Unmarshal(b, &p) != nil || p.V != 1 || p.Path == "" {
			return
		}
		a.importDroppedTab(p, group())
	})
	ui.Effect(func() {
		over.Get()
		el.Repaint()
	})
	el.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if over.Peek() {
			p.Fill(r, blue.Alpha(0.16), 0)
		}
	})
	return el
}

// importDroppedTab opens the file of a tab another instance dropped: one
// already open here keeps this instance's state and is only activated,
// while a closed one loads with the unsaved text it carried, so the tab
// shows the unsaved dot and saving writes it here.
func (a *app) importDroppedTab(p tabDragPayload, dest *editorGroup) {
	path := filepath.Clean(p.Path)
	if dest == nil || !a.tabs.containsGroup(dest) {
		dest = a.tabs.active.Peek()
	}
	place := func(d *document) {
		if d == nil {
			return
		}
		if !a.tabs.containsGroup(dest) {
			dest = a.tabs.active.Peek()
		}
		if dest == nil {
			return
		}
		a.selectGroup(dest)
		if existing := dest.viewOf(d); existing != nil {
			existing.preview.Set(false)
			a.activate(dest, slices.Index(dest.tabs.Peek(), existing), 0, 0)
		} else {
			a.addTab(d, 0, 0, false, nil)
		}
	}
	for _, d := range a.tabs.Peek() {
		if d.diff != nil || d.isUntitled() || !pathutil.Same(d.path, path) {
			continue
		}
		// A file already open here keeps this instance's edits: the
		// drop activates its view rather than replacing the buffer.
		if dest.viewOf(d) != nil {
			place(d)
		} else {
			place(a.copyView(d))
		}
		return
	}
	if dest == nil {
		a.openPath(path)
		return
	}
	loaded := func(d *document) {
		if d == nil {
			return
		}
		if p.Dirty && p.Modified != "" && d.edit != nil {
			if p.Encoding != "" {
				for _, e := range textfile.Encodings {
					if string(e) == p.Encoding {
						d.encoding.Set(e)
						break
					}
				}
			}
			d.ending.Set(p.Ending)
			if d.edit.Buffer.String() != p.Modified {
				d.edit.Buffer.EditWithLineEndings(editor.Edit{End: d.edit.Buffer.Len(), Text: p.Modified})
			}
			d.refreshBuffer()
		}
		if p.Pin {
			d.pinned.Set(true)
		}
		place(d)
	}
	targetID := a.resolveEditorForPath(path)
	a.readDocument(path, fileOpen{editorID: targetID, loaded: loaded}, "", nil)
}
