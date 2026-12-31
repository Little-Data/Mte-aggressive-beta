//go:build darwin && !ios

package textfile

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

var (
	darwinLocaleOnce sync.Once
	darwinLocaleEnc  Encoding
)

func systemEncoding() Encoding {
	if enc, set := envLocaleEncoding(); set {
		return enc
	}
	// GUI apps launched from Finder/Dock typically have no LANG/LC_* env vars.
	darwinLocaleOnce.Do(func() {
		darwinLocaleEnc = readDarwinSystemEncoding()
	})
	return darwinLocaleEnc
}

func readDarwinSystemEncoding() Encoding {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleLanguages").Output(); err == nil {
		if tag := firstAppleLanguage(string(out)); tag != "" {
			if enc := encodingForLocaleTag(tag); enc != "" {
				return enc
			}
		}
	}
	if out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "-g", "AppleLocale").Output(); err == nil {
		if enc := encodingForLocaleTag(string(out)); enc != "" {
			return enc
		}
	}
	return ""
}

func firstAppleLanguage(plistOutput string) string {
	for _, line := range strings.Split(plistOutput, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "(" || line == ")" || line == "()" {
			continue
		}
		line = strings.TrimSuffix(line, ",")
		line = strings.Trim(line, `"`)
		if line != "" {
			return line
		}
	}
	return ""
}
