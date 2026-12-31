//go:build windows

package app

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows/registry"
)

func installWindowsFileAssociations(rawExts string) (string, error) {
	exts := parseWindowsFileAssociationExtensions(rawExts)
	if len(exts) == 0 {
		return "", nil
	}
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "", errors.New("cannot locate MTE(pre beta) executable")
	}

	entries := windowsFileAssociationEntries(exe, exts)
	for _, entry := range entries {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, entry.classKey, registry.SET_VALUE)
		if err != nil {
			return "", err
		}
		if err := k.SetStringValue("", entry.description); err != nil {
			_ = k.Close()
			return "", err
		}
		_ = k.Close()

		iconKey, _, err := registry.CreateKey(registry.CURRENT_USER, entry.classKey+`\DefaultIcon`, registry.SET_VALUE)
		if err != nil {
			return "", err
		}
		if err := iconKey.SetStringValue("", entry.icon); err != nil {
			_ = iconKey.Close()
			return "", err
		}
		_ = iconKey.Close()

		cmdKey, _, err := registry.CreateKey(registry.CURRENT_USER, entry.classKey+`\shell\open\command`, registry.SET_VALUE)
		if err != nil {
			return "", err
		}
		if err := cmdKey.SetStringValue("", entry.command); err != nil {
			_ = cmdKey.Close()
			return "", err
		}
		_ = cmdKey.Close()

		openWithKey, _, err := registry.CreateKey(registry.CURRENT_USER, entry.openWithKey, registry.SET_VALUE)
		if err != nil {
			return "", err
		}
		if err := openWithKey.SetStringValue(entry.progID, ""); err != nil {
			_ = openWithKey.Close()
			return "", err
		}
		_ = openWithKey.Close()
	}

	notifyShellAssociationsChanged()
	return fmt.Sprintf("Registered %d file association(s)", len(entries)), nil
}

func uninstallWindowsFileAssociations() (string, error) {
	classesKey, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes`, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	subkeys, err := classesKey.ReadSubKeyNames(-1)
	_ = classesKey.Close()
	if err != nil {
		return "", err
	}

	removed := 0
	for _, name := range subkeys {
		ext, ok := windowsFileAssociationExtFromProgID(name)
		if !ok {
			continue
		}
		openWithPath, progIDValue, deleteKeys := windowsFileAssociationCleanupKeys(name, ext)
		if owKey, err := registry.OpenKey(registry.CURRENT_USER, openWithPath, registry.SET_VALUE); err == nil {
			if delErr := owKey.DeleteValue(progIDValue); delErr != nil && !errors.Is(delErr, registry.ErrNotExist) {
				_ = owKey.Close()
				return "", delErr
			}
			_ = owKey.Close()
		} else if !errors.Is(err, registry.ErrNotExist) {
			return "", err
		}

		for _, keyPath := range deleteKeys {
			if delErr := registry.DeleteKey(registry.CURRENT_USER, keyPath); delErr != nil && !errors.Is(delErr, registry.ErrNotExist) {
				return "", delErr
			}
		}
		removed++
	}

	if removed > 0 {
		notifyShellAssociationsChanged()
	}
	return fmt.Sprintf("Removed %d file association(s)", removed), nil
}
