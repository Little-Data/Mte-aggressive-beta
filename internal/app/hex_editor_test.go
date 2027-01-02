package app

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"mte/internal/hexdoc"
	"mte/internal/loc"
)

func openInHex(t *testing.T, a *app, tt *ui.Tester, filename string) *document {
	t.Helper()
	until(t, tt, func() bool { return tt.HasExactText(filename) })
	explorerMenu(t, tt, filename)
	chooseExplorerItem(t, tt, loc.FilesOpenWith())
	until(t, tt, func() bool { return tt.HasText(loc.EditorHexName()) })
	click(t, tt, loc.EditorHexName())
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorHex })
	return a.current()
}

func TestHexEditorSwitchFromTextAndBinaryNotice(t *testing.T) {
	root := t.TempDir()
	write(t, root, "notes.md", "# Hello Hex\n")
	binPath := filepath.Join(root, "sample.bin")
	binData := []byte{0x00, 0x01, 0x02, 0x7F, 'H', 'e', 'l', 'l', 'o', 0xFF, 0xFE, 0xDE, 0xAD, 0xBE, 0xEF, 0x00}
	if err := os.WriteFile(binPath, binData, 0o644); err != nil {
		t.Fatal(err)
	}

	a, tt := testApp(t, root)
	until(t, tt, func() bool { return tt.HasExactText("notes.md") && tt.HasExactText("sample.bin") })

	// 1. Markdown opens in text editor by default, and can switch to Hex Editor via Reopen Editor With.
	click(t, tt, "notes.md")
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorText })

	a.pickEditorForTab(a.current())
	until(t, tt, func() bool { return tt.HasText(loc.EditorHexName()) })
	click(t, tt, loc.EditorHexName())
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorHex })
	if got := a.current().hexModel.size(); got != int64(len("# Hello Hex\n")) {
		t.Fatalf("hex size = %d, want %d", got, len("# Hello Hex\n"))
	}

	// Switch back to Text Editor cleanly via Reopen Editor With picker.
	a.pickEditorForTab(a.current())
	until(t, tt, func() bool { return tt.HasExactText(loc.TextEditor()) })
	click(t, tt, loc.TextEditor())
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorText })

	// 2. Binary file shows binary notice with direct "Open with Hex Editor" button.
	click(t, tt, "sample.bin")
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorBinaryNotice })
	if !tt.HasExactText(loc.EditorOpenWithHex()) {
		t.Fatalf("expected %q button on binary notice pane", loc.EditorOpenWithHex())
	}
	click(t, tt, loc.EditorOpenWithHex())
	until(t, tt, func() bool { return a.current() != nil && a.current().peekKind() == editorHex })

	if got := a.current().hexModel.size(); got != int64(len(binData)) {
		t.Fatalf("binary hex size = %d, want %d", got, len(binData))
	}
	if !tt.HasExactText(loc.HexInspectorTitle()) {
		t.Fatal("expected Data Inspector panel to be visible")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestHexEditorSelectedButtonsHighlight(t *testing.T) {
	root := t.TempDir()
	binPath := filepath.Join(root, "sample.bin")
	if err := os.WriteFile(binPath, []byte{0x00, 0x01, 0x02, 0x03}, 0o644); err != nil {
		t.Fatal(err)
	}
	a, tt := testApp(t, root)
	d := openInHex(t, a, tt, "sample.bin")
	c := d.hex.ctx

	sample := func(img interface{ RGBAAt(int, int) color.RGBA }, b ui.Rect) color.RGBA {
		return img.RGBAAt(int(b.X+3), int(b.Y+b.H/2))
	}
	for _, theme := range []string{"light", "dark"} {
		c.Post(func() { a.changePreference(userScope, colorTheme, theme) })
		tt.Frame()
		on, ok := tt.AccessByRole(ui.RoleButton, loc.HexInspectorToggle())
		if !ok || !on.Checked {
			t.Fatalf("%s: data inspector toggle not checked: %+v", theme, on)
		}
		selected := sample(tt.Image(), on.Bounds)
		click(t, tt, loc.HexInspectorToggle())
		tt.Frame()
		off, ok := tt.AccessByRole(ui.RoleButton, loc.HexInspectorToggle())
		if !ok || off.Checked {
			t.Fatalf("%s: data inspector toggle stayed checked: %+v", theme, off)
		}
		plain := sample(tt.Image(), off.Bounds)
		diff := 0
		for _, d := range []int{
			int(selected.R) - int(plain.R),
			int(selected.G) - int(plain.G),
			int(selected.B) - int(plain.B),
		} {
			if d < 0 {
				d = -d
			}
			diff = max(diff, d)
		}
		if diff < 30 {
			p := a.theme.sig.Peek()
			t.Fatalf("%s: selected button highlight too close to unselected: %v vs %v bounds=%v/%v sel=%v/%v uiSel=%v/%v", theme, selected, plain, on.Bounds, off.Bounds, p.light.Selection, p.dark.Selection, p.lightUI.Selection, p.darkUI.Selection)
		}
		click(t, tt, loc.HexInspectorToggle())
		tt.Frame()
	}
}

func TestHexEditorEditUndoRedoSaveAndCloseGuard(t *testing.T) {
	root := t.TempDir()
	binPath := filepath.Join(root, "edit.bin")
	initial := []byte{0x10, 0x20, 0x30, 0x40, 'A', 'B', 'C', 'D'}
	if err := os.WriteFile(binPath, initial, 0o644); err != nil {
		t.Fatal(err)
	}

	a, tt := testApp(t, root)
	d := openInHex(t, a, tt, "edit.bin")
	st := d.hex
	st.focus()
	tt.Frame()

	// Overwrite first two bytes in Hex pane: 0xDE, 0xAD.
	tt.Type("dead")
	tt.Frame()
	if !d.modified() {
		t.Fatal("expected hex document to be modified after hex input")
	}
	got, err := d.hexModel.doc.Slice(0, 8)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0xDE, 0xAD, 0x30, 0x40, 'A', 'B', 'C', 'D'}
	if !bytes.Equal(got, want) {
		t.Fatalf("after hex overwrite = %X, want %X", got, want)
	}

	// Switch to ASCII pane (Tab), advance to byte 4 ('A'), overwrite with "XY".
	tt.Key(0, ui.KeyTab)
	if st.pane != hexPaneASCII {
		t.Fatalf("expected ASCII pane after Tab, got %v", st.pane)
	}
	st.moveCursor(4, false)
	tt.Type("XY")
	tt.Frame()
	got, _ = d.hexModel.doc.Slice(0, 8)
	want = []byte{0xDE, 0xAD, 0x30, 0x40, 'X', 'Y', 'C', 'D'}
	if !bytes.Equal(got, want) {
		t.Fatalf("after ASCII overwrite = %X, want %X", got, want)
	}

	// Toggle Insert mode and insert one byte at offset 0.
	tt.Key(0, ui.KeyTab) // back to Hex
	st.moveCursor(0, false)
	tt.Key(0, ui.KeyInsert)
	if !st.insertMode.Peek() {
		t.Fatal("expected Insert key to enable insert mode")
	}
	tt.Type("ff")
	tt.Frame()
	if d.hexModel.size() != 9 {
		t.Fatalf("after insert size = %d, want 9", d.hexModel.size())
	}

	// Single Cmd+Z atomically undoes the entire two-nibble inserted byte.
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if d.hexModel.size() != 8 {
		t.Fatalf("after 1 undo size = %d, want 8", d.hexModel.size())
	}
	// Single Cmd+Shift+Z restores the entire inserted byte.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	tt.Frame()
	if d.hexModel.size() != 9 {
		t.Fatalf("after 1 redo size = %d, want 9", d.hexModel.size())
	}
	got, _ = d.hexModel.doc.Slice(0, 9)
	if got[0] != 0xFF || got[1] != 0xDE {
		t.Fatalf("unexpected bytes after redo: %X", got)
	}

	// Attempting to close a dirty hex tab must trigger the unsaved guard dialog.
	tt.Key(ui.Cmd, ui.KeyW)
	until(t, tt, func() bool { return a.confirm.Peek() })
	tt.Key(0, ui.KeyEscape)
	until(t, tt, func() bool { return !a.confirm.Peek() })

	// Save via Cmd+S persists changes atomically to disk and clears dirty state.
	tt.Key(ui.Cmd, ui.KeyS)
	until(t, tt, func() bool { return !d.modified() && !d.isSaving() })

	diskBytes, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	wantSaved := []byte{0xFF, 0xDE, 0xAD, 0x30, 0x40, 'X', 'Y', 'C', 'D'}
	if !bytes.Equal(diskBytes, wantSaved) {
		t.Fatalf("saved disk bytes = %X, want %X", diskBytes, wantSaved)
	}

	// Closing a clean tab closes cleanly and releases the backing file handle.
	tt.Key(ui.Cmd, ui.KeyW)
	until(t, tt, func() bool { return a.current() == nil })

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestHexEditorSearchGoToOffsetAndClipboard(t *testing.T) {
	root := t.TempDir()
	binPath := filepath.Join(root, "search.bin")
	payload := make([]byte, 256)
	copy(payload[0x10:], []byte{0xDE, 0xAD, 0xBE, 0xEF})
	copy(payload[0x40:], []byte("MAGIC_TOKEN"))
	copy(payload[0x90:], []byte{0xDE, 0xAD, 0xBE, 0xEF})
	copy(payload[0xC0:], []byte("magic_token"))
	if err := os.WriteFile(binPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	a, tt := testApp(t, root)
	d := openInHex(t, a, tt, "search.bin")
	st := d.hex
	st.focus()
	tt.Frame()

	// 1. Hex byte search via Cmd+F.
	tt.Key(ui.Cmd, ui.KeyF)
	until(t, tt, func() bool { return st.findOpen.Peek() })
	st.findQuery.Set("DE AD BE EF")
	until(t, tt, func() bool { return !st.findSearching.Peek() && len(st.findMatches) == 2 })
	if st.findMatches[0].start != 0x10 || st.findMatches[1].start != 0x90 {
		t.Fatalf("hex matches = %+v, want offsets 0x10 and 0x90", st.findMatches)
	}
	if st.anchor != 0x10 || st.cursor != 0x13 {
		t.Fatalf("expected jump to first match 0x10..0x13, got 0x%X..0x%X", st.anchor, st.cursor)
	}

	st.nextMatch()
	if st.anchor != 0x90 || st.cursor != 0x93 {
		t.Fatalf("expected nextMatch jump to 0x90..0x93, got 0x%X..0x%X", st.anchor, st.cursor)
	}

	// 2. Text search (case-insensitive vs case-sensitive).
	st.findModeHex.Set(false)
	st.findCase.Set(false)
	st.findQuery.Set("MAGIC_TOKEN")
	until(t, tt, func() bool { return !st.findSearching.Peek() && len(st.findMatches) == 2 })
	st.findCase.Set(true)
	until(t, tt, func() bool {
		return !st.findSearching.Peek() && len(st.findMatches) == 1 && st.findMatches[0].start == 0x40
	})

	st.closeFind()
	tt.Frame()

	// 3. Go to Offset (hex and percentage) via Cmd+G.
	tt.Key(ui.Cmd, ui.KeyG)
	until(t, tt, func() bool { return st.gotoOpen.Peek() })
	st.gotoDraft.Set("0x40")
	st.submitGoToOffset()
	tt.Frame()
	if st.cursor != 0x40 {
		t.Fatalf("after GoTo 0x40 cursor = 0x%X, want 0x40", st.cursor)
	}

	st.openGoToOffset()
	st.gotoDraft.Set("50%")
	st.submitGoToOffset()
	tt.Frame()
	if st.cursor < 120 || st.cursor > 135 {
		t.Fatalf("after GoTo 50%% cursor = %d, want around 128", st.cursor)
	}

	// 4. Copy & paste hex bytes.
	st.selectRange(0x10, 0x13)
	st.pane = hexPaneHex
	st.focus()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyC)
	st.moveCursor(0x00, false)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	got, _ := d.hexModel.doc.Slice(0, 4)
	if !bytes.Equal(got, []byte{0xDE, 0xAD, 0xBE, 0xEF}) {
		t.Fatalf("after copy+paste bytes = %X, want DEADBEEF", got)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned signal writes during render: %v", ow)
	}
}

func TestHexEditorLargeFilePagedMemoryAndSplitShare(t *testing.T) {
	root := t.TempDir()
	largePath := filepath.Join(root, "large.bin")

	// Create a 20 MiB file using sparse seek + magic marker near the end.
	const fileSize = 20 << 20
	const magicOff = fileSize - 32
	f, err := os.Create(largePath)
	if err != nil {
		t.Fatal(err)
	}
	var head [8]byte
	binary.LittleEndian.PutUint32(head[:4], 0x11223344)
	if _, err := f.Write(head[:]); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Truncate(fileSize); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte{0xCA, 0xFE, 0xBA, 0xBE}, magicOff); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	a, tt := testApp(t, root)
	d := openInHex(t, a, tt, "large.bin")
	st := d.hex
	if d.hexModel.size() != fileSize {
		t.Fatalf("large file size = %d, want %d", d.hexModel.size(), fileSize)
	}

	// Verify LRU cache only loaded a tiny fraction of the 20 MiB file.
	stats := d.hexModel.doc.Store().Stats()
	if stats.PagesCached > 8 {
		t.Fatalf("expected bounded paged LRU on open, got %d pages cached", stats.PagesCached)
	}

	// Streaming search locates the magic bytes at ~20 MiB without polluting LRU.
	st.openFind()
	st.findQuery.Set("CA FE BA BE")
	until(t, tt, func() bool { return !st.findSearching.Peek() && len(st.findMatches) == 1 })
	if st.findMatches[0].start != magicOff {
		t.Fatalf("large file match offset = %d, want %d", st.findMatches[0].start, magicOff)
	}
	statsAfterSearch := d.hexModel.doc.Store().Stats()
	if statsAfterSearch.PagesCached > 16 {
		t.Fatalf("streaming search polluted LRU: %d pages cached", statsAfterSearch.PagesCached)
	}

	// Split editor shares the same hexModel and keeps it alive until all views close.
	a.splitEditorTo(a.tabs.active.Peek(), dropRight)
	tt.Frame()
	views := a.tabs.viewsOf(d)
	if len(views) != 2 {
		t.Fatalf("expected 2 split views of hex file, got %d", len(views))
	}
	if views[0].hexModel != views[1].hexModel {
		t.Fatal("expected split hex views to share one hexModel")
	}

	a.closeTab(views[1])
	tt.Frame()
	if views[0].hexModel.doc == nil {
		t.Fatal("closing one split view prematurely closed shared hexModel")
	}
	a.closeTab(views[0])
	until(t, tt, func() bool { return a.current() == nil })

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestHexEditorVSCodeParityReplaceWildcardInspectorEditAndSettings(t *testing.T) {
	root := t.TempDir()
	binPath := filepath.Join(root, "parity.bin")
	payload := make([]byte, 64)
	copy(payload[0x00:], []byte{0xDE, 0x11, 0xBE, 0xEF})
	copy(payload[0x10:], []byte{0xDE, 0x22, 0xBE, 0xEF})
	copy(payload[0x20:], []byte{0x01, 0x00, 0x00, 0x00})
	if err := os.WriteFile(binPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	a, tt := testApp(t, root)
	d := openInHex(t, a, tt, "parity.bin")
	st := d.hex
	st.focus()
	tt.Frame()

	// 1. Wildcard hex search (DE ?? BE EF) + Replace One + Replace All.
	tt.Key(ui.Cmd, ui.KeyH)
	until(t, tt, func() bool { return st.findOpen.Peek() && st.findReplacing.Peek() })
	st.findQuery.Set("DE ?? BE EF")
	until(t, tt, func() bool { return !st.findSearching.Peek() && len(st.findMatches) == 2 })

	st.findReplacement.Set("90 90 90 90")
	if !st.replaceOne() {
		t.Fatal("expected replaceOne to succeed")
	}
	got0, _ := d.hexModel.doc.Slice(0, 4)
	if !bytes.Equal(got0, []byte{0x90, 0x90, 0x90, 0x90}) {
		t.Fatalf("after replaceOne offset 0 = %X, want 90909090", got0)
	}
	until(t, tt, func() bool { return !st.findSearching.Peek() && len(st.findMatches) == 1 })
	if n := st.replaceAll(); n != 1 {
		t.Fatalf("replaceAll count = %d, want 1", n)
	}
	got10, _ := d.hexModel.doc.Slice(0x10, 4)
	if !bytes.Equal(got10, []byte{0x90, 0x90, 0x90, 0x90}) {
		t.Fatalf("after replaceAll offset 0x10 = %X, want 90909090", got10)
	}
	st.closeFind()
	tt.Frame()

	// 2. Data Inspector bidirectional edit (uint32 LE & BE).
	st.moveCursor(0x20, false)
	st.bigEndian.Set(true)
	st.startInspectorEdit(hexdoc.FieldUint32, "")
	st.inspectEditDraft.Set("0x12345678")
	if !st.commitInspectorEdit() {
		t.Fatalf("commitInspectorEdit failed: %q", st.inspectEditError.Peek())
	}
	got20, _ := d.hexModel.doc.Slice(0x20, 4)
	if !bytes.Equal(got20, []byte{0x12, 0x34, 0x56, 0x78}) {
		t.Fatalf("after Inspector uint32 BE edit = %X, want 12345678", got20)
	}

	// 3. Fill Selection custom byte (0xAA).
	st.selectRange(0x30, 0x33)
	st.openFillSelection()
	st.fillDraft.Set("AA")
	st.submitFillSelection()
	got30, _ := d.hexModel.doc.Slice(0x30, 4)
	if !bytes.Equal(got30, []byte{0xAA, 0xAA, 0xAA, 0xAA}) {
		t.Fatalf("after Fill Selection AA = %X, want AAAAAAAA", got30)
	}

	// 4. Reactive hexeditor.* settings (columnWidth, bytesPerGroup, showDecodedText, colorScheme).
	a.changePreference(userScope, hexColumnWidth, "8")
	a.changePreference(userScope, hexBytesPerGroup, "4")
	a.changePreference(userScope, hexShowDecodedText, "false")
	a.changePreference(userScope, hexColorSchemePref, "rainbow")
	tt.Frame()
	if st.bpr() != 8 || st.bpg() != 4 || st.showDecodedText.Peek() || st.colorScheme.Peek() != hexdoc.ColorSchemeRainbow {
		t.Fatalf("settings not applied: bpr=%d bpg=%d decoded=%v scheme=%v",
			st.bpr(), st.bpg(), st.showDecodedText.Peek(), st.colorScheme.Peek())
	}

	// Cycle color scheme through gradient and none; toggle offset decimal radix.
	st.cycleColorScheme()
	st.toggleOffsetRadix()
	tt.Frame()
	if st.colorScheme.Peek() != hexdoc.ColorSchemeGradient || !st.offsetDecimal.Peek() {
		t.Fatalf("expected gradient scheme and decimal offset, got scheme=%v dec=%v",
			st.colorScheme.Peek(), st.offsetDecimal.Peek())
	}

	// 5. Select Between Offsets + Unsaved spans tracking + Non-Zero Byte navigation + copyType/encoding prefs.
	st.openSelectBetween()
	st.selectDraft.Set("0x20 +4")
	st.submitSelectBetween()
	if s0, e0, ok := st.selectionRange(); !ok || s0 != 0x20 || e0 != 0x23 {
		t.Fatalf("Select Between Offsets (0x20 +4) = (%d..%d, ok=%v), want 0x20..0x23", s0, e0, ok)
	}
	spans := d.hexModel.doc.PieceTable().AddedSpansInRange(0, 64)
	if len(spans) == 0 {
		t.Fatal("expected non-empty AddedSpansInRange for unsaved edits")
	}

	// Non-zero byte scan from offset 4 should jump to 0x10 (skipping zero padding at 0x04..0x0F).
	st.moveCursor(4, false)
	st.goToNonZeroByte(true)
	until(t, tt, func() bool { return st.cursor == 0x10 })
	st.goToNonZeroByte(false)
	until(t, tt, func() bool { return st.cursor == 0x03 })

	// copyType + decodedTextEncoding + renderControlCharacters + dimZeros settings.
	a.changePreference(userScope, hexCopyType, "Base64")
	a.changePreference(userScope, hexDecodedEncoding, "utf-8")
	a.changePreference(userScope, hexRenderControlChars, "true")
	a.changePreference(userScope, hexColorSchemePref, "dimZeros")
	tt.Frame()
	if st.defaultCopyType.Peek() != hexdoc.CopyBase64 ||
		st.decodedEncoding.Peek() != hexdoc.DecodedUTF8 ||
		!st.renderControlChars.Peek() ||
		st.colorScheme.Peek() != hexdoc.ColorSchemeDimZeros {
		t.Fatalf("v1.12 settings not applied: copy=%v enc=%v ctrl=%v scheme=%v",
			st.defaultCopyType.Peek(), st.decodedEncoding.Peek(), st.renderControlChars.Peek(), st.colorScheme.Peek())
	}

	// 6. Top-left quick settings gear popover: toggle open, set custom Bytes per row (12) and invalid validation.
	click(t, tt, loc.HexQuickSettings())
	until(t, tt, func() bool { return st.settingsOpen.Peek() })
	st.settingsBPRDraft.Set("12")
	if !st.commitQuickSettingsBPR() || st.bpr() != 12 {
		t.Fatalf("expected custom bytesPerRow=12 via quick settings, got %d (err=%v)", st.bpr(), st.settingsBPRError.Peek())
	}
	st.settingsBPRDraft.Set("999")
	if st.commitQuickSettingsBPR() || !st.settingsBPRError.Peek() || st.bpr() != 12 {
		t.Fatalf("expected out-of-range 999 to fail validation and keep 12, got %d (err=%v)", st.bpr(), st.settingsBPRError.Peek())
	}
	st.closeQuickSettings()
	tt.Frame()
	if st.settingsOpen.Peek() {
		t.Fatal("expected quick settings popover to close")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestHexEditorAuditRegressions(t *testing.T) {
	root := t.TempDir()
	binPath := filepath.Join(root, "audit.bin")
	payload := make([]byte, 64)
	copy(payload[0x00:], []byte("AAxxAAxxAA"))
	copy(payload[0x20:], []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08})
	if err := os.WriteFile(binPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	a, tt := testApp(t, root)
	d := openInHex(t, a, tt, "audit.bin")
	st := d.hex
	st.focus()
	tt.Frame()

	// 1. Data Inspector edit with a left-to-right selection (anchor=0x20, cursor=0x23)
	// must overwrite selection start 0x20..0x23, NOT cursor 0x23..0x26.
	st.selectRange(0x20, 0x23)
	st.bigEndian.Set(true)
	st.startInspectorEdit(hexdoc.FieldUint32, "")
	st.inspectEditDraft.Set("0xAABBCCDD")
	if !st.commitInspectorEdit() {
		t.Fatalf("commitInspectorEdit failed: %q", st.inspectEditError.Peek())
	}
	got20, _ := d.hexModel.doc.Slice(0x20, 8)
	want20 := []byte{0xAA, 0xBB, 0xCC, 0xDD, 0x05, 0x06, 0x07, 0x08}
	if !bytes.Equal(got20, want20) {
		t.Fatalf("inspector selection edit wrote %X, want %X", got20, want20)
	}

	// 2. Replace All is undone & redone in a single Undo/Redo step.
	st.openReplace()
	st.findModeHex.Set(false)
	st.findQuery.Set("AA")
	until(t, tt, func() bool { return !st.findSearching.Peek() && len(st.findMatches) == 3 })
	st.findReplacement.Set("ZZZ")
	if n := st.replaceAll(); n != 3 {
		t.Fatalf("replaceAll count = %d, want 3", n)
	}
	gotPrefix, _ := d.hexModel.doc.Slice(0, 13)
	if string(gotPrefix) != "ZZZxxZZZxxZZZ" {
		t.Fatalf("after replaceAll = %q, want ZZZxxZZZxxZZZ", gotPrefix)
	}
	if !st.undo() {
		t.Fatal("expected single Undo to revert Replace All")
	}
	gotPrefix, _ = d.hexModel.doc.Slice(0, 10)
	if string(gotPrefix) != "AAxxAAxxAA" {
		t.Fatalf("after 1 Undo of replaceAll = %q, want AAxxAAxxAA", gotPrefix)
	}
	if !st.redo() {
		t.Fatal("expected single Redo to reapply Replace All")
	}
	gotPrefix, _ = d.hexModel.doc.Slice(0, 13)
	if string(gotPrefix) != "ZZZxxZZZxxZZZ" {
		t.Fatalf("after 1 Redo of replaceAll = %q, want ZZZxxZZZxxZZZ", gotPrefix)
	}

	// 3. Zero-width regex must not match or corrupt bytes during Replace All.
	st.findRegex.Set(true)
	st.findQuery.Set("^")
	until(t, tt, func() bool { return !st.findSearching.Peek() })
	if len(st.findMatches) != 0 {
		t.Fatalf("expected 0 matches for zero-width regex ^, got %d", len(st.findMatches))
	}
	if n := st.replaceAll(); n != 0 {
		t.Fatalf("expected replaceAll=0 on zero-width regex, got %d", n)
	}
	st.closeFind()
	tt.Frame()

	// 4. Custom hexeditor.columnWidth (1..512) survives preference sanitization, and 512 B/row renders cleanly.
	a.changePreference(userScope, hexColumnWidth, "12")
	tt.Frame()
	if got := a.prefs.value(hexColumnWidth, workspaceScope); got != "12" {
		t.Fatalf("custom hexColumnWidth = %q, want 12", got)
	}
	vals := map[string]string{hexColumnWidth: "12"}
	a.prefs.sanitizeValues(vals)
	if vals[hexColumnWidth] != "12" {
		t.Fatalf("sanitizeValues dropped valid hexColumnWidth 12: %+v", vals)
	}
	st.setBytesPerRow(512)
	tt.Frame()

	// 5. Explorer rename of an open dirty Hex file relocates hexModel/doc and saves to the new path.
	explorerMenu(t, tt, "audit.bin")
	chooseExplorerItem(t, tt, loc.RenameMenu())
	until(t, tt, func() bool { return tt.Focused(loc.FilesRename("audit.bin")) })
	tt.Type("renamed")
	tt.Key(0, ui.KeyEnter)
	renamedPath := filepath.Join(root, "renamed.bin")
	until(t, tt, func() bool { return a.current() != nil && a.current().path == renamedPath })
	cur := a.current()
	if cur.hex.doc != cur {
		t.Fatal("expected hex.doc pointer to be updated to relocated document")
	}
	if cur.hexModel.path != renamedPath || cur.hexModel.doc.Path() != renamedPath {
		t.Fatalf("hexModel path=%q doc.Path=%q, want %q", cur.hexModel.path, cur.hexModel.doc.Path(), renamedPath)
	}
	tt.Key(ui.Cmd, ui.KeyS)
	until(t, tt, func() bool { return !cur.modified() && !cur.isSaving() })
	diskBytes, err := os.ReadFile(renamedPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(diskBytes, []byte("ZZZxxZZZxxZZZ")) {
		t.Fatalf("saved renamed hex file missing edits: %q", diskBytes[:min(16, len(diskBytes))])
	}

	// 6. Deleting an open dirty Hex file via Explorer shows confirmation and closes cleanly without panic.
	cur.hex.moveCursor(0, false)
	cur.hex.typeText("ee")
	tt.Frame()
	if !cur.modified() {
		t.Fatal("expected renamed hex file to be modified before delete test")
	}
	trashDir := t.TempDir()
	a.files.trash = func(path string) error {
		return os.Rename(path, filepath.Join(trashDir, filepath.Base(path)))
	}
	explorerMenu(t, tt, "renamed.bin")
	chooseExplorerItem(t, tt, loc.Delete())
	until(t, tt, func() bool { return tt.Focused(loc.FilesMoveToTrash(trashName())) })
	tt.Key(0, ui.KeyEnter)
	until(t, tt, func() bool { return a.current() == nil })

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}
}

func TestHexEditorCrossPlatformMenusAndShortcuts(t *testing.T) {
	// 1. Windows & Linux in-window titlebar Edit / Selection / Go menus on a Hex tab.
	for _, goos := range []string{"windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			root := t.TempDir()
			binPath := filepath.Join(root, "cross.bin")
			data := make([]byte, 48)
			for i := range data {
				data[i] = byte(i)
			}
			if err := os.WriteFile(binPath, data, 0o644); err != nil {
				t.Fatal(err)
			}

			a, tt := testAppOnPlatform(t, root, goos, 1180, 760)
			tt.SetTitleBar(ui.TitleBar{Height: 38, Right: 138, Bottom: 38})
			d := openInHex(t, a, tt, "cross.bin")
			st := d.hex
			st.focus()
			tt.Frame()

			// Type one byte so Undo becomes available in the titlebar Edit menu.
			tt.Type("ff")
			tt.Frame()
			if !d.modified() {
				t.Fatalf("%s: expected modified hex doc", goos)
			}

			// Edit menu: Undo and Replace are enabled, and Undo reverts the edit.
			click(t, tt, loc.CmdEdit()+"(E)")
			if found, enabled := menuItemEnabled(tt, loc.CmdUndo()); !found || !enabled {
				t.Fatalf("%s: Edit menu Undo found=%v enabled=%v", goos, found, enabled)
			}
			if found, enabled := menuItemEnabled(tt, loc.CmdReplace()); !found || !enabled {
				t.Fatalf("%s: Edit menu Replace found=%v enabled=%v", goos, found, enabled)
			}
			click(t, tt, loc.CmdUndo())
			tt.Frame()
			if d.modified() {
				t.Fatalf("%s: titlebar Edit->Undo did not revert hex edit", goos)
			}

			// Selection menu: Select All selects entire file.
			click(t, tt, loc.CmdSelection()+"(S)")
			click(t, tt, loc.CmdSelectAll())
			tt.Frame()
			if s0, e0, ok := st.selectionRange(); !ok || s0 != 0 || e0 != int64(len(data)-1) {
				t.Fatalf("%s: titlebar Selection->SelectAll = (%d..%d, ok=%v), want 0..%d", goos, s0, e0, ok, len(data)-1)
			}

			// Go menu: text-only Go to Symbol is disabled; Go to Offset is enabled and opens Go-to bar.
			click(t, tt, loc.CmdGo()+"(G)")
			if found, enabled := menuItemEnabled(tt, loc.QuickSymbol()); !found || enabled {
				t.Fatalf("%s: Go menu QuickSymbol should be disabled on hex tab (found=%v enabled=%v)", goos, found, enabled)
			}
			if found, enabled := menuItemEnabled(tt, loc.HexGoToOffset()); !found || !enabled {
				t.Fatalf("%s: Go menu HexGoToOffset found=%v enabled=%v", goos, found, enabled)
			}
			click(t, tt, loc.HexGoToOffset())
			until(t, tt, func() bool { return st.gotoOpen.Peek() })
			st.closeGoToOffset()
			tt.Frame()
		})
	}

	// 2. macOS & Windows/Linux platform-specific keyboard shortcuts.
	t.Run("platform_shortcuts", func(t *testing.T) {
		root := t.TempDir()
		binPath := filepath.Join(root, "keys.bin")
		data := make([]byte, 48)
		for i := range data {
			data[i] = byte(i)
		}
		if err := os.WriteFile(binPath, data, 0o644); err != nil {
			t.Fatal(err)
		}

		a, tt := testApp(t, root)
		d := openInHex(t, a, tt, "keys.bin")
		st := d.hex
		st.focus()
		tt.Frame()

		// macOS Cmd+Alt+F opens Replace.
		tt.Key(ui.Cmd|ui.Alt, ui.KeyF)
		until(t, tt, func() bool { return st.findOpen.Peek() && st.findReplacing.Peek() })
		st.closeFind()
		tt.Frame()

		// macOS Ctrl+G opens Go to Offset.
		tt.Key(ui.Ctrl, ui.KeyG)
		until(t, tt, func() bool { return st.gotoOpen.Peek() })
		st.closeGoToOffset()
		tt.Frame()

		// Windows/Linux Ctrl+Y (Cmd+Y) redoes after Undo.
		tt.Type("aa")
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyZ)
		tt.Frame()
		if d.modified() {
			t.Fatal("expected Undo to clear modified")
		}
		tt.Key(ui.Cmd, ui.KeyY)
		tt.Frame()
		if !d.modified() {
			t.Fatal("expected Cmd+Y (Ctrl+Y) to redo hex edit")
		}

		// macOS Cmd+Arrow / Cmd+Shift+Arrow row and file navigation (bpr=16, len=48).
		st.moveCursor(5, false)
		tt.Key(ui.Super, ui.KeyRight)
		if st.cursor != 15 {
			t.Fatalf("Super+Right cursor = %d, want 15", st.cursor)
		}
		tt.Key(ui.Super, ui.KeyLeft)
		if st.cursor != 0 {
			t.Fatalf("Super+Left cursor = %d, want 0", st.cursor)
		}
		tt.Key(ui.Super, ui.KeyDown)
		if st.cursor != 47 {
			t.Fatalf("Super+Down cursor = %d, want 47", st.cursor)
		}
		tt.Key(ui.Super, ui.KeyUp)
		if st.cursor != 0 {
			t.Fatalf("Super+Up cursor = %d, want 0", st.cursor)
		}
		tt.Key(ui.Super|ui.Shift, ui.KeyRight)
		if s0, e0, ok := st.selectionRange(); !ok || s0 != 0 || e0 != 15 {
			t.Fatalf("Super+Shift+Right selection = (%d..%d, ok=%v), want 0..15", s0, e0, ok)
		}
	})
}
