package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestWindowsInstallerIncludeScript(t *testing.T) {
	path := filepath.Join("..", "..", "packaging", "windows", "installer.nsh")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	// NSIS reads included scripts without a UTF-8 BOM using the host ANSI code page,
	// which corrupts Simplified Chinese LangStrings on English Windows CI runners.
	utf8BOM := []byte{0xEF, 0xBB, 0xBF}
	if !bytes.HasPrefix(raw, utf8BOM) {
		t.Fatalf("%s must start with a UTF-8 BOM for NSIS Unicode builds", path)
	}
	trimmed := bytes.TrimPrefix(raw, utf8BOM)
	if bytes.HasPrefix(trimmed, utf8BOM) {
		t.Fatalf("%s must not start with a duplicate UTF-8 BOM", path)
	}
	script := string(trimmed)

	for _, want := range []string{
		`!include "nsDialogs.nsh"`,
		`!macro MTE_EXT_LIST op`,
		`!macro customInit`,
		`StrCpy $MteInstallAddToPath "${BST_CHECKED}"`,
		`StrCpy $MteInstallContextMenu "${BST_CHECKED}"`,
		`StrCpy $MteInstallFileAssociations "${BST_UNCHECKED}"`,
		`!insertmacro MTE_EXT_LIST MTE_EXT_INIT_BASIC`,
		`!macro customPage`,
		`!macro customPageLeave`,
		`!macro customPage2`,
		`!macro customPage2Leave`,
		`${If} $MteInstallFileAssociations != ${BST_CHECKED}`,
		`!macro customShouldRegisterFileAssociations skipLabel`,
		`Goto ${skipLabel}`,
		`!macro customInstall`,
		`${If} $MteInstallAddToPath == ${BST_CHECKED}`,
		`${If} $MteInstallContextMenu == ${BST_CHECKED}`,
		`ExecWait '"$INSTDIR\MTE(pre beta).exe" --mte-install-file-associations="$MteSelectedExtensions"'`,
		`!macro customUnInstall`,
		`ExecWait '"$INSTDIR\MTE(pre beta).exe" --mte-uninstall-path'`,
		`ExecWait '"$INSTDIR\MTE(pre beta).exe" --mte-uninstall-context-menu'`,
		`ExecWait '"$INSTDIR\MTE(pre beta).exe" --mte-uninstall-file-associations'`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("%s missing expected line/macro %q", path, want)
		}
	}

	for _, key := range []string{
		"MTE_TASKS_TITLE",
		"MTE_TASKS_SUBTITLE",
		"MTE_TASKS_INTRO",
		"MTE_TASK_ADD_PATH",
		"MTE_TASK_CONTEXT_MENU",
		"MTE_TASK_FILE_ASSOC",
		"MTE_TASK_FILE_ASSOC_HINT",
		"MTE_ASSOC_TITLE",
		"MTE_ASSOC_SUBTITLE",
		"MTE_ASSOC_INTRO",
		"MTE_ASSOC_SELECT_BASIC",
		"MTE_ASSOC_SELECT_ALL",
		"MTE_ASSOC_CLEAR_ALL",
		"MTE_ASSOC_CUSTOM_LABEL",
	} {
		for _, lang := range []string{"${LANG_SIMPCHINESE}", "${LANG_ENGLISH}"} {
			decl := "LangString " + key + " " + lang + " "
			if !strings.Contains(script, decl) {
				t.Errorf("%s missing %q", path, decl)
			}
		}
	}

	// Verify MTE_EXT_LIST stays in sync with Windows fileAssociations in mygo.json,
	// uses non-overlapping coordinates within the 300u x 140u dialog, and defaults
	// basic text/config extensions to checked.
	mygoRaw, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatalf("read mygo.json: %v", err)
	}
	var cfg struct {
		FileAssociations []struct {
			Ext       []string `json:"ext"`
			Platforms []string `json:"platforms"`
		} `json:"fileAssociations"`
	}
	if err := json.Unmarshal(mygoRaw, &cfg); err != nil {
		t.Fatalf("parse mygo.json: %v", err)
	}
	wantExts := make(map[string]bool)
	for _, fa := range cfg.FileAssociations {
		if !slices.Contains(fa.Platforms, "windows") {
			continue
		}
		for _, ext := range fa.Ext {
			wantExts[ext] = true
		}
	}

	re := regexp.MustCompile(`!insertmacro \$\{op\}\s+([a-z0-9_+-]+)\s+(\d+)u\s+(\d+)u\s+(\d+)u\s+\$\{(BST_(?:UN)?CHECKED)\}`)
	matches := re.FindAllStringSubmatch(script, -1)
	if len(matches) != len(wantExts) {
		t.Fatalf("MTE_EXT_LIST has %d entries, mygo.json has %d Windows extensions", len(matches), len(wantExts))
	}

	basicDefaults := map[string]bool{
		"txt": true, "log": true, "md": true, "markdown": true,
		"json": true, "jsonc": true, "yaml": true, "yml": true,
		"toml": true, "ini": true, "cfg": true, "conf": true,
		"env": true, "csv": true,
	}
	type rect struct{ x, y, w, h int }
	var rects []rect
	seen := make(map[string]bool)
	for _, m := range matches {
		ext := m[1]
		x, _ := strconv.Atoi(m[2])
		y, _ := strconv.Atoi(m[3])
		w, _ := strconv.Atoi(m[4])
		state := m[5]

		if seen[ext] {
			t.Errorf("duplicate extension %q in MTE_EXT_LIST", ext)
		}
		seen[ext] = true
		if !wantExts[ext] {
			t.Errorf("extension %q in MTE_EXT_LIST is not a Windows fileAssociation in mygo.json", ext)
		}
		if x+w > 300 || y+10 > 106 {
			t.Errorf("extension %q checkbox (%du,%du,%du,10u) exceeds grid bounds", ext, x, y, w)
		}
		r := rect{x: x, y: y, w: w, h: 10}
		for _, prev := range rects {
			if r.x < prev.x+prev.w && r.x+r.w > prev.x && r.y < prev.y+prev.h && r.y+r.h > prev.y {
				t.Errorf("extension %q checkbox %+v overlaps previous checkbox %+v", ext, r, prev)
			}
		}
		rects = append(rects, r)

		wantState := "BST_UNCHECKED"
		if basicDefaults[ext] {
			wantState = "BST_CHECKED"
		}
		if state != wantState {
			t.Errorf("extension %q default state = %s, want %s", ext, state, wantState)
		}
	}

	// Unchecking options during reinstall must skip registration without deleting existing settings.
	installIdx := strings.Index(script, "!macro customInstall")
	uninstallIdx := strings.Index(script, "!macro customUnInstall")
	if installIdx < 0 || uninstallIdx < 0 || uninstallIdx <= installIdx {
		t.Fatalf("expected customInstall before customUnInstall")
	}
	installSection := script[installIdx:uninstallIdx]
	if strings.Contains(installSection, "--mte-uninstall-") {
		t.Errorf("customInstall must not run uninstall flags when options are unchecked:\n%s", installSection)
	}
}
