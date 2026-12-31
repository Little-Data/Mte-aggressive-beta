package osutil

import (
	"path/filepath"
	"testing"
)

// RevealInFileManager runs the platform's file manager; only the command
// it builds is checked here, so no window opens during tests.
func TestRevealCommand(t *testing.T) {
	dir := t.TempDir()
	name, args, err := revealCommand(dir)
	if err != nil {
		t.Fatalf("revealCommand: %v", err)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if name == "" {
		t.Fatal("empty command name")
	}
	if len(args) != 1 || args[0] != abs {
		t.Fatalf("args = %q, want [%q]", args, abs)
	}
}
