//go:build !windows

package osutil

import (
	"os/exec"
	"syscall"
)

// PrepareProcessGroup puts cmd in its own process group so cancelling it can
// terminate the entire child process tree.
func PrepareProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		return KillProcessTree(cmd)
	}
}

// KillProcessTree terminates cmd and all processes in its process group.
func KillProcessTree(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	if pid > 0 && cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid {
		// With Setpgid=true, pgid == pid; signal -pid directly so grandchildren
		// are still killed even if the direct child already exited.
		if err := syscall.Kill(-pid, syscall.SIGKILL); err == nil || err == syscall.ESRCH {
			return nil
		}
	}
	pgid, err := syscall.Getpgid(pid)
	if err == nil && pgid > 0 && pgid != syscall.Getpgrp() {
		return syscall.Kill(-pgid, syscall.SIGKILL)
	}
	return cmd.Process.Kill()
}
