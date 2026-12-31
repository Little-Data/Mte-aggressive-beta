package textfile

import (
	"errors"

	"github.com/gogs/chardet"
)

const (
	// detectSampleBytes caps the byte slice inspected by chardet so large
	// legacy files remain fast to open.
	detectSampleBytes = 64 << 10
	// detectSampleLeadBack keeps a small amount of leading context before the
	// first non-ASCII byte when sampling inside a large file.
	detectSampleLeadBack = 4 << 10
	// minChardetConfidence filters out weak statistical guesses (for example,
	// gogs/chardet assigns confidence 10 to <=10 CJK double-byte characters).
	minChardetConfidence = 30
	// unsupportedChardetConfidence prevents misclassifying clearly detected
	// unsupported encodings (such as Shift_JIS or Windows-1251) into another
	// legacy code page.
	unsupportedChardetConfidence = 50
	// minUnsupportedHighBytes avoids letting single-byte trigram noise on a
	// handful of non-ASCII bytes veto the platform ANSI fallback.
	minUnsupportedHighBytes = 16
)

func nonASCIISample(raw []byte, limit int) []byte {
	if len(raw) <= limit {
		return raw
	}
	first := -1
	for i, b := range raw {
		if b >= 0x80 {
			first = i
			break
		}
	}
	if first < 0 {
		return raw[:limit]
	}
	start := max(0, first-detectSampleLeadBack)
	// Align forward to a line boundary when we moved past offset 0 so the
	// sample does not begin mid-character or mid-word.
	if start > 0 && start < first {
		for i := start; i < first; i++ {
			if raw[i] == '\n' {
				start = i + 1
				break
			}
		}
	}
	end := min(len(raw), start+limit)
	return raw[start:end]
}

func isUnicodeCharset(charset string) bool {
	switch normalizeCharsetName(charset) {
	case "utf8", "utf16be", "utf16le", "utf32be", "utf32le":
		return true
	default:
		return false
	}
}

func mapChardetCharset(charset string) []Encoding {
	switch normalizeCharsetName(charset) {
	case "gb18030", "gbk", "gb2312":
		// Prefer GBK when the entire file is valid GBK (standard Windows
		// Simplified Chinese ANSI), and fall through to GB18030 when 4-byte
		// GB18030 sequences are present.
		return []Encoding{GBK, GB18030}
	case "big5":
		return []Encoding{Big5}
	case "iso88591", "windows1252":
		return []Encoding{Windows1252}
	default:
		return nil
	}
}

func isLatinSingleByteCharset(charset string) bool {
	switch normalizeCharsetName(charset) {
	case "iso88591", "windows1252", "iso88592", "windows1250", "iso88599", "windows1254":
		return true
	default:
		return false
	}
}

func countHighBytes(b []byte) int {
	n := 0
	for _, c := range b {
		if c >= 0x80 {
			n++
		}
	}
	return n
}

// detectLegacyEncoding identifies a non-UTF-8, NUL-free file using:
//  1. pure-Go statistical detection (gogs/chardet) + strict full-file decode
//  2. platform ANSI / locale fallback + strict full-file decode for short or
//     low-confidence inputs
//
// If no candidate strictly decodes the entire file with sufficient certainty,
// ErrEncoding is returned so the UI asks the user to choose an encoding.
func detectLegacyEncoding(raw []byte) (string, Encoding, error) {
	sample := nonASCIISample(raw, detectSampleBytes)
	results, _ := chardet.NewTextDetector().DetectAll(sample)
	plausibleLatin := looksPlausibleWindows1252(sample)
	highBytes := countHighBytes(sample)

	topSupportedConf := 0
	topUnsupportedConf := 0
	for _, r := range results {
		if isUnicodeCharset(r.Charset) {
			continue
		}
		// Latin single-byte recognizers score ASCII letters too, so an ASCII-heavy
		// file with CJK bytes (e.g. English code with short GBK comments) can
		// produce false high scores for ISO-8859-1/2/9. Ignore them when the
		// non-ASCII byte runs do not look like single-byte Latin text.
		if isLatinSingleByteCharset(r.Charset) && !plausibleLatin {
			continue
		}
		if len(mapChardetCharset(r.Charset)) > 0 {
			if r.Confidence > topSupportedConf {
				topSupportedConf = r.Confidence
			}
		} else if r.Confidence > topUnsupportedConf {
			topUnsupportedConf = r.Confidence
		}
	}

	if highBytes >= minUnsupportedHighBytes && topUnsupportedConf >= unsupportedChardetConfidence && topUnsupportedConf > topSupportedConf {
		return "", "", ErrEncoding
	}

	tried := make(map[Encoding]bool, len(Encodings))
	tryCandidate := func(cand Encoding) (string, bool, error) {
		if tried[cand] {
			return "", false, nil
		}
		tried[cand] = true
		if cand == Windows1252 && !plausibleLatin {
			return "", false, nil
		}
		text, err := decode(raw, cand)
		if err == nil {
			return text, true, nil
		}
		if errors.Is(err, ErrBinary) {
			return "", false, ErrBinary
		}
		return "", false, nil
	}

	for _, r := range results {
		if r.Confidence < minChardetConfidence {
			break
		}
		cands := mapChardetCharset(r.Charset)
		for _, cand := range cands {
			text, ok, err := tryCandidate(cand)
			if err != nil {
				return "", "", err
			}
			if ok {
				return text, cand, nil
			}
		}
	}

	for _, cand := range fallbackEncodings() {
		text, ok, err := tryCandidate(cand)
		if err != nil {
			return "", "", err
		}
		if ok {
			return text, cand, nil
		}
	}

	return "", "", ErrEncoding
}

// looksPlausibleWindows1252 guards Windows-1252 fallback against silently
// misdecoding short CJK (GBK/Big5) byte sequences as mojibake Latin-1 letters
// (for example, GBK "中文" = 0xD6 0xD0 0xCE 0xC4 -> "ÖÐÎÄ").
func looksPlausibleWindows1252(b []byte) bool {
	var asciiLetters, highBytes int
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x20 {
			if c != '\t' && c != '\n' && c != '\r' && c != '\f' {
				return false
			}
			i++
			continue
		}
		if c == 0x7F {
			return false
		}
		if c < 0x80 {
			if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == ' ' {
				asciiLetters++
			}
			i++
			continue
		}

		// Measure a contiguous run of high bytes (>= 0x80).
		j := i
		for j < len(b) && b[j] >= 0x80 {
			if isUndefinedWindows1252(b[j]) {
				return false
			}
			j++
		}
		run := b[i:j]
		highBytes += len(run)
		if !plausibleWindows1252HighRun(run) {
			return false
		}
		i = j
	}
	if highBytes == 0 {
		return false
	}
	// A snippet consisting of multiple high bytes with zero ASCII letters,
	// digits, or spaces is far more likely to be CJK than Western text.
	if highBytes >= 2 && asciiLetters == 0 {
		return false
	}
	return true
}

func isUndefinedWindows1252(c byte) bool {
	switch c {
	case 0x81, 0x8D, 0x8F, 0x90, 0x9D:
		return true
	default:
		return false
	}
}

func isWindows1252QuoteOrDash(c byte) bool {
	switch c {
	case 0x84, // „
		0x85,       // …
		0x91, 0x92, // ‘ ’
		0x93, 0x94, // “ ”
		0x95,       // •
		0x96, 0x97, // – —
		0xA0, // NBSP
		0xAB, // «
		0xBB: // »
		return true
	default:
		return false
	}
}

func isWindows1252OpenPunct(c byte) bool {
	return isWindows1252QuoteOrDash(c) || c == 0xA1 || c == 0xBF // ¡ ¿
}

func isWindows1252LowerLetter(c byte) bool {
	return (c >= 0xE0 && c <= 0xF6) || (c >= 0xF8 && c <= 0xFF) || c == 0xDF || c == 0x9A || c == 0x9C || c == 0x9E
}

func isWindows1252Letter(c byte) bool {
	if isWindows1252LowerLetter(c) {
		return true
	}
	return (c >= 0xC0 && c <= 0xD6) || (c >= 0xD8 && c <= 0xDE) || c == 0x8A || c == 0x8C || c == 0x8E || c == 0x9F
}

func plausibleWindows1252HighRun(run []byte) bool {
	if len(run) == 1 {
		return true
	}
	// Repeated punctuation/symbols such as "——" or "···".
	allSamePunct := isWindows1252QuoteOrDash(run[0]) || run[0] == 0xB7
	for _, c := range run[1:] {
		if c != run[0] {
			allSamePunct = false
			break
		}
	}
	if allSamePunct {
		return true
	}
	// Trim leading/trailing quotes, guillemets, dashes, NBSP, or leading ¡/¿
	// (e.g. "«é»", "“À”", "¡Órale!"). Do not trim currency signs like £/¥ (0xA3/0xA5)
	// because GBK fullwidth punctuation (e.g. ，= 0xA3 0xAC, 。= 0xA1 0xA3) starts
	// with 0xA1/0xA3.
	trimmedLead := false
	for len(run) > 0 && isWindows1252OpenPunct(run[0]) {
		trimmedLead = true
		run = run[1:]
	}
	trimmedTrail := false
	for len(run) > 0 && isWindows1252QuoteOrDash(run[len(run)-1]) {
		trimmedTrail = true
		run = run[:len(run)-1]
	}
	if len(run) == 0 {
		// Allow pure quote/dash punctuation pairs (e.g. "…»", "”’"), but reject
		// sequences that relied solely on ¡/¿ without a following letter.
		return trimmedTrail || !trimmedLead
	}
	if len(run) == 1 {
		return isWindows1252Letter(run[0])
	}
	if len(run) == 2 {
		// Allow two adjacent lowercase accented letters (e.g. French "créé").
		return isWindows1252LowerLetter(run[0]) && isWindows1252LowerLetter(run[1])
	}
	// Runs of 3+ distinct non-punctuation high bytes are characteristic of CJK
	// multi-byte encodings (GBK/Big5) rather than Windows-1252 text.
	return false
}
