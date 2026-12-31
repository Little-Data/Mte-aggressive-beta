//go:build !windows && !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package app

import "os"

func isTerminalFile(*os.File) bool {
	return false
}
