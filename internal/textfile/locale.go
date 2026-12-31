package textfile

import (
	"os"
	"strings"

	"github.com/egoist/mygo/i18n"
)

// detectSystemEncoding returns the platform's default legacy ANSI encoding for
// short-text fallback when statistical detection has low confidence.
// Tests may override this hook for deterministic cross-platform coverage.
var detectSystemEncoding = systemEncoding

// detectAppLocale returns the app's active UI locale tag.
// Tests may override this hook for deterministic coverage.
var detectAppLocale = i18n.Locale

func encodingForWindowsCodePage(cp uint32) Encoding {
	switch cp {
	case 936:
		return GBK
	case 54936:
		return GB18030
	case 950:
		return Big5
	case 1252:
		return Windows1252
	default:
		return ""
	}
}

func encodingForWindowsLangID(langID uint16) Encoding {
	if langID == 0 {
		return ""
	}
	primary := langID & 0x03FF
	sub := (langID >> 10) & 0x3F
	switch primary {
	case 0x04: // LANG_CHINESE
		switch sub {
		case 0x01, 0x03, 0x05, 0x1F: // Taiwan, Hong Kong, Macau, zh-Hant (0x7C04)
			return Big5
		default: // PRC (0x02), Singapore (0x04), zh-Hans (0x7804), Neutral
			return GBK
		}
	case 0x03, // Catalan
		0x06, // Danish
		0x07, // German
		0x09, // English
		0x0A, // Spanish
		0x0B, // Finnish
		0x0C, // French
		0x0F, // Icelandic
		0x10, // Italian
		0x13, // Dutch
		0x14, // Norwegian
		0x16, // Portuguese
		0x1D, // Swedish
		0x21, // Indonesian
		0x2D, // Basque
		0x36, // Afrikaans
		0x3C, // Irish
		0x3E, // Malay
		0x56: // Galician
		return Windows1252
	default:
		return ""
	}
}

func encodingForLocaleTag(tag string) Encoding {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return ""
	}
	if at := strings.IndexByte(tag, '@'); at >= 0 {
		tag = tag[:at]
	}
	if dot := strings.IndexByte(tag, '.'); dot >= 0 {
		charset := normalizeCharsetName(tag[dot+1:])
		tag = tag[:dot]
		switch charset {
		case "", "utf8":
		case "gb18030":
			return GB18030
		case "gbk", "gb2312", "cp936", "euccn":
			return GBK
		case "big5", "big5hkscs", "cp950":
			return Big5
		case "windows1252", "cp1252", "iso88591", "latin1":
			return Windows1252
		default:
			// An explicit non-UTF-8 charset that MTE does not support.
			return ""
		}
	}
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"))
	if norm == "" || norm == "c" || norm == "posix" {
		return ""
	}
	parts := strings.Split(norm, "-")
	switch parts[0] {
	case "zh":
		for _, p := range parts[1:] {
			switch p {
			case "hant", "tw", "hk", "mo":
				return Big5
			case "hans", "cn", "sg":
				return GBK
			}
		}
		return GBK
	case "en", "de", "fr", "es", "it", "pt", "nl", "sv", "da", "no", "nb", "nn", "fi", "is", "ca", "eu", "gl", "ga", "af", "id", "ms":
		return Windows1252
	default:
		return ""
	}
}

func normalizeCharsetName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
			b.WriteByte(c + ('a' - 'A'))
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			b.WriteByte(c)
		}
	}
	return b.String()
}

// envLocaleEncoding parses POSIX locale variables. It returns set=true when a
// POSIX locale variable explicitly specifies a locale (including C/POSIX) so
// callers can distinguish an explicit C locale from an unset GUI environment.
// macOS Terminal's languageless "UTF-8" value (e.g. LC_CTYPE=UTF-8) carries no
// language or legacy charset hint and is skipped so LANG or AppleLanguages can
// still be consulted.
func envLocaleEncoding() (enc Encoding, set bool) {
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		val := strings.TrimSpace(os.Getenv(key))
		if val == "" || normalizeCharsetName(val) == "utf8" {
			continue
		}
		return encodingForLocaleTag(val), true
	}
	if langs := strings.TrimSpace(os.Getenv("LANGUAGE")); langs != "" {
		for _, part := range strings.Split(langs, ":") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if enc := encodingForLocaleTag(part); enc != "" {
				return enc, true
			}
		}
		return "", true
	}
	return "", false
}

func fallbackEncodings() []Encoding {
	var out []Encoding
	appendUnique := func(enc Encoding) {
		if enc == "" {
			return
		}
		for _, existing := range out {
			if existing == enc {
				return
			}
		}
		out = append(out, enc)
	}
	add := func(enc Encoding) {
		appendUnique(enc)
		// GB18030 is a strict superset of GBK; allow files with 4-byte
		// GB18030 sequences to fall through cleanly on GBK systems.
		if enc == GBK {
			appendUnique(GB18030)
		}
	}
	add(detectSystemEncoding())
	add(encodingForLocaleTag(detectAppLocale()))
	return out
}
