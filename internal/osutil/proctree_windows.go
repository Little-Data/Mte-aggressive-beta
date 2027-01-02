//go:build windows

package osutil

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

// PrepareProcessGroup configures cmd so cancellation cleans up its child tree.
func PrepareProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	HideWindow(cmd)
	cmd.Cancel = func() error {
		return KillProcessTree(cmd)
	}
}

// KillProcessTree terminates cmd and its descendant processes on Windows.
func KillProcessTree(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	taskkillExe := "taskkill.exe"
	if sysRoot := os.Getenv("SystemRoot"); sysRoot != "" {
		cand := filepath.Join(sysRoot, "System32", "taskkill.exe")
		if _, err := os.Stat(cand); err == nil {
			taskkillExe = cand
		}
	}
	kill := exec.Command(taskkillExe, "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	HideWindow(kill)
	if err := kill.Run(); err == nil {
		return nil
	}
	return cmd.Process.Kill()
}
