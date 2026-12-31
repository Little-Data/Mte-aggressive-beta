//go:build !windows

package app

import "errors"

func installWindowsFileAssociations(string) (string, error) {
	return "", errors.New("Windows file association registration is not supported on this platform")
}

func uninstallWindowsFileAssociations() (string, error) {
	return "", errors.New("Windows file association uninstallation is not supported on this platform")
}
