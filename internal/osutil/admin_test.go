package osutil

import (
	"os"
	"runtime"
	"testing"
)

func TestIsAdmin(t *testing.T) {
	got := IsAdmin()
	if runtime.GOOS != "windows" {
		want := os.Geteuid() == 0
		if got != want {
			t.Fatalf("IsAdmin() = %v, want %v (euid=%d)", got, want, os.Geteuid())
		}
	}
}
