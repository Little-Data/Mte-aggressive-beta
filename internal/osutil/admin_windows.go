//go:build windows

package osutil

import "golang.org/x/sys/windows"

// IsAdmin reports whether the current process is running with elevated
// administrator privileges.
func IsAdmin() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}
