//go:build windows

package textfile

import "golang.org/x/sys/windows"

var (
	kernel32DLL                    = windows.NewLazySystemDLL("kernel32.dll")
	procGetACP                     = kernel32DLL.NewProc("GetACP")
	procGetUserDefaultUILanguage   = kernel32DLL.NewProc("GetUserDefaultUILanguage")
	procGetSystemDefaultUILanguage = kernel32DLL.NewProc("GetSystemDefaultUILanguage")
)

func getWindowsACP() uint32 {
	if err := procGetACP.Find(); err != nil {
		return 0
	}
	cp, _, _ := procGetACP.Call()
	return uint32(cp)
}

func getWindowsLangID(proc *windows.LazyProc) uint16 {
	if err := proc.Find(); err != nil {
		return 0
	}
	id, _, _ := proc.Call()
	return uint16(id)
}

func systemEncoding() Encoding {
	cp := getWindowsACP()
	if enc := encodingForWindowsCodePage(cp); enc != "" {
		return enc
	}
	// When Windows is configured with Beta UTF-8 (CP 65001) or returns an
	// unmapped code page, fall back to the Windows UI language for legacy
	// short-text hints.
	if cp == 65001 || cp == 0 {
		if enc := encodingForWindowsLangID(getWindowsLangID(procGetUserDefaultUILanguage)); enc != "" {
			return enc
		}
		if enc := encodingForWindowsLangID(getWindowsLangID(procGetSystemDefaultUILanguage)); enc != "" {
			return enc
		}
	}
	return ""
}
