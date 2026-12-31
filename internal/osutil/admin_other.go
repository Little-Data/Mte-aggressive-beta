//go:build !windows

package osutil

import "os"

// IsAdmin reports whether the current process is running with elevated
// administrator/root privileges.
func IsAdmin() bool {
	return os.Geteuid() == 0
}
