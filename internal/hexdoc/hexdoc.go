package hexdoc

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"

	"mte/internal/pagedfile"
)

// ColorScheme selects how bytes are colorized in the Hex Editor
// (aligning with microsoft/vscode-hexeditor and "Hex Editor with Colors").
type ColorScheme string

const (
	ColorSchemeCategories ColorScheme = "categories"
	ColorSchemeDimZeros   ColorScheme = "dimZeros"
	ColorSchemeRainbow    ColorScheme = "rainbow"
	ColorSchemeGradient   ColorScheme = "gradient"
	ColorSchemeNone       ColorScheme = "none"
)

// NormalizeColorScheme returns a valid ColorScheme, defaulting to ColorSchemeCategories.
func NormalizeColorScheme(raw string) ColorScheme {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "categories":
		return ColorSchemeCategories
	case "dimzeros":
		return ColorSchemeDimZeros
	case "rainbow":
		return ColorSchemeRainbow
	case "gradient":
		return ColorSchemeGradient
	case "none":
		return ColorSchemeNone
	default:
		return ColorSchemeCategories
	}
}

// DecodedEncoding selects how the decoded text column interprets bytes.
type DecodedEncoding string

const (
	DecodedASCII       DecodedEncoding = "ascii"
	DecodedUTF8        DecodedEncoding = "utf-8"
	DecodedUTF16LE     DecodedEncoding = "utf-16le"
	DecodedUTF16BE     DecodedEncoding = "utf-16be"
	DecodedWindows1252 DecodedEncoding = "windows-1252"
	DecodedGB18030     DecodedEncoding = "gb18030"
	DecodedBig5        DecodedEncoding = "big5"
	DecodedShiftJIS    DecodedEncoding = "shift_jis"
)

// DecodedEncodings lists the supported decoded text column encodings in display order.
var DecodedEncodings = []DecodedEncoding{
	DecodedASCII,
	DecodedUTF8,
	DecodedUTF16LE,
	DecodedUTF16BE,
	DecodedWindows1252,
	DecodedGB18030,
	DecodedBig5,
	DecodedShiftJIS,
}

func NormalizeDecodedEncoding(raw string) DecodedEncoding {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "utf-8", "utf8":
		return DecodedUTF8
	case "utf-16le", "utf16le":
		return DecodedUTF16LE
	case "utf-16be", "utf16be":
		return DecodedUTF16BE
	case "windows-1252", "cp1252":
		return DecodedWindows1252
	case "gb18030", "gbk":
		return DecodedGB18030
	case "big5":
		return DecodedBig5
	case "shift_jis", "shift-jis", "sjis":
		return DecodedShiftJIS
	default:
		return DecodedASCII
	}
}

func (e DecodedEncoding) Label() string {
	switch e {
	case DecodedUTF8:
		return "UTF-8"
	case DecodedUTF16LE:
		return "UTF-16 LE"
	case DecodedUTF16BE:
		return "UTF-16 BE"
	case DecodedWindows1252:
		return "Windows-1252"
	case DecodedGB18030:
		return "GB18030"
	case DecodedBig5:
		return "Big5"
	case DecodedShiftJIS:
		return "Shift_JIS"
	default:
		return "ASCII"
	}
}

// ByteClass categorizes a byte value for semantic colorization.
type ByteClass uint8

const (
	ByteNull ByteClass = iota
	ByteWhitespace
	ByteControl
	ByteDigit
	ByteAlpha
	BytePunct
	ByteHigh
	ByteFF
)

// ClassifyByte returns the semantic color category for b.
func ClassifyByte(b byte) ByteClass {
	switch {
	case b == 0x00:
		return ByteNull
	case b == 0x09 || b == 0x0A || b == 0x0D || b == 0x20:
		return ByteWhitespace
	case b < 0x20 || b == 0x7F:
		return ByteControl
	case b >= '0' && b <= '9':
		return ByteDigit
	case (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z'):
		return ByteAlpha
	case b >= 0x21 && b <= 0x7E:
		return BytePunct
	case b == 0xFF:
		return ByteFF
	default:
		return ByteHigh
	}
}

// ASCIIPreviewRune returns the printable ASCII character for b, or '·' (U+00B7)
// for non-printable/non-ASCII bytes.
func ASCIIPreviewRune(b byte) rune {
	return PreviewByteRune(b, false)
}

// PreviewByteRune renders a single byte in ASCII mode, optionally substituting
// Unicode Control Pictures (␀..␟, ␡) for ASCII control characters.
func PreviewByteRune(b byte, renderControlChars bool) rune {
	if b >= 0x20 && b <= 0x7E {
		return rune(b)
	}
	if renderControlChars {
		if b < 0x20 {
			return rune(0x2400 + int(b))
		}
		if b == 0x7F {
			return '␡'
		}
	}
	return '·'
}

// DecodedCell represents the rendered glyph aligned to one byte column in the
// decoded text pane. For multi-byte characters, the leading byte holds the
// rune and trailing continuation bytes hold 0 (blank slot) so columns stay aligned.
type DecodedCell struct {
	Rune      rune
	Printable bool
}

// DecodeRowCells decodes a row of bytes using enc into one DecodedCell per byte,
// keeping 1:1 column alignment with the hex grid.
func DecodeRowCells(row []byte, enc DecodedEncoding, renderControlChars bool) []DecodedCell {
	cells := make([]DecodedCell, len(row))
	switch enc {
	case DecodedASCII:
		for i, b := range row {
			r := PreviewByteRune(b, renderControlChars)
			cells[i] = DecodedCell{Rune: r, Printable: b >= 0x20 && b <= 0x7E}
		}
	case DecodedUTF8:
		for i := 0; i < len(row); {
			b := row[i]
			if b < 0x80 {
				r := PreviewByteRune(b, renderControlChars)
				cells[i] = DecodedCell{Rune: r, Printable: b >= 0x20 && b <= 0x7E}
				i++
				continue
			}
			r, n := utf8.DecodeRune(row[i:])
			if r == utf8.RuneError && n == 1 {
				cells[i] = DecodedCell{Rune: '·', Printable: false}
				i++
				continue
			}
			cells[i] = DecodedCell{Rune: displayDecodedRune(r, renderControlChars), Printable: r >= 0x20 && r != 0x7F}
			for k := 1; k < n && i+k < len(row); k++ {
				cells[i+k] = DecodedCell{Rune: 0, Printable: true}
			}
			i += n
		}
	case DecodedUTF16LE, DecodedUTF16BE:
		bigEnd := enc == DecodedUTF16BE
		for i := 0; i < len(row); {
			if i+1 >= len(row) {
				cells[i] = DecodedCell{Rune: '·', Printable: false}
				i++
				continue
			}
			var u uint16
			if bigEnd {
				u = binary.BigEndian.Uint16(row[i : i+2])
			} else {
				u = binary.LittleEndian.Uint16(row[i : i+2])
			}
			r := rune(u)
			span := 2
			if utf16.IsSurrogate(r) && i+3 < len(row) {
				var u2 uint16
				if bigEnd {
					u2 = binary.BigEndian.Uint16(row[i+2 : i+4])
				} else {
					u2 = binary.LittleEndian.Uint16(row[i+2 : i+4])
				}
				if dec := utf16.DecodeRune(r, rune(u2)); dec != utf8.RuneError {
					r = dec
					span = 4
				} else {
					r = '·'
				}
			} else if utf16.IsSurrogate(r) {
				r = '·'
			}
			cells[i] = DecodedCell{Rune: displayDecodedRune(r, renderControlChars), Printable: r >= 0x20 && r != 0x7F && r != '·'}
			for k := 1; k < span && i+k < len(row); k++ {
				cells[i+k] = DecodedCell{Rune: 0, Printable: true}
			}
			i += span
		}
	case DecodedWindows1252:
		dec := charmap.Windows1252.NewDecoder()
		var tmp [4]byte
		for i, b := range row {
			if b < 0x80 {
				cells[i] = DecodedCell{Rune: PreviewByteRune(b, renderControlChars), Printable: b >= 0x20 && b <= 0x7E}
				continue
			}
			nDst, _, err := dec.Transform(tmp[:], []byte{b}, true)
			if err != nil || nDst == 0 {
				cells[i] = DecodedCell{Rune: '·', Printable: false}
				continue
			}
			r, _ := utf8.DecodeRune(tmp[:nDst])
			cells[i] = DecodedCell{Rune: displayDecodedRune(r, renderControlChars), Printable: r >= 0x20 && r != utf8.RuneError}
		}
	default:
		var encImpl encoding.Encoding
		switch enc {
		case DecodedGB18030:
			encImpl = simplifiedchinese.GB18030
		case DecodedBig5:
			encImpl = traditionalchinese.Big5
		case DecodedShiftJIS:
			encImpl = japanese.ShiftJIS
		}
		if encImpl == nil {
			return DecodeRowCells(row, DecodedASCII, renderControlChars)
		}
		decodeMultiByteRow(row, encImpl, renderControlChars, cells)
	}
	return cells
}

func decodeMultiByteRow(row []byte, enc encoding.Encoding, renderControlChars bool, cells []DecodedCell) {
	dec := enc.NewDecoder()
	for i := 0; i < len(row); {
		b := row[i]
		if b < 0x80 {
			cells[i] = DecodedCell{Rune: PreviewByteRune(b, renderControlChars), Printable: b >= 0x20 && b <= 0x7E}
			i++
			continue
		}
		matched := false
		for _, n := range []int{2, 4} {
			if i+n > len(row) {
				continue
			}
			dec.Reset()
			out, err := dec.Bytes(row[i : i+n])
			if err != nil || len(out) == 0 {
				continue
			}
			r, rlen := utf8.DecodeRune(out)
			if r != utf8.RuneError && rlen == len(out) {
				cells[i] = DecodedCell{Rune: displayDecodedRune(r, renderControlChars), Printable: true}
				for k := 1; k < n; k++ {
					cells[i+k] = DecodedCell{Rune: 0, Printable: true}
				}
				i += n
				matched = true
				break
			}
		}
		if !matched {
			cells[i] = DecodedCell{Rune: '·', Printable: false}
			i++
		}
	}
}

func displayDecodedRune(r rune, renderControlChars bool) rune {
	if r < 0x20 {
		if renderControlChars {
			return rune(0x2400 + int(r))
		}
		return '·'
	}
	if r == 0x7F {
		if renderControlChars {
			return '␡'
		}
		return '·'
	}
	if r == utf8.RuneError || (r >= 0x80 && r <= 0x9F) {
		return '·'
	}
	return r
}

// OffsetDigits returns the hex digit width needed to display offsets up to size.
// Minimum width is 8 (up to 4 GiB), expanding in 2-digit steps for larger files.
func OffsetDigits(size int64) int {
	if size <= 0xFFFFFFFF {
		return 8
	}
	digits := 8
	v := uint64(size)
	for digits < 16 && v >= (uint64(1)<<(digits*4)) {
		digits += 2
	}
	return digits
}

// FormatOffset formats off as an uppercase fixed-width hexadecimal address.
func FormatOffset(off int64, digits int) string {
	if off < 0 {
		off = 0
	}
	if digits < 8 {
		digits = 8
	}
	return fmt.Sprintf("%0*X", digits, uint64(off))
}

// FormatOffsetDecimal formats off as a zero-padded decimal address.
func FormatOffsetDecimal(off int64, digits int) string {
	if off < 0 {
		off = 0
	}
	width := max(10, digits+2)
	return fmt.Sprintf("%0*d", width, off)
}

var (
	ErrEmptyOffset   = errors.New("hexdoc: empty offset")
	ErrInvalidOffset = errors.New("hexdoc: invalid offset")
	ErrOffsetRange   = errors.New("hexdoc: offset out of range")
	ErrEmptyPattern  = errors.New("hexdoc: empty hex pattern")
	ErrBadPattern    = errors.New("hexdoc: invalid hex pattern")
	ErrBadValue      = errors.New("hexdoc: invalid value")
)

// ParseOffset parses a user-entered byte offset expression.
// Supported formats:
//   - Hexadecimal: "0x1A4", "0X1a4", "1A4h", "$1A4"
//   - Decimal: "420"
//   - Percentage: "50%" (of size)
//   - Relative: "+0x10", "+16", "-0x10", "-16" (relative to current)
func ParseOffset(raw string, current, size int64) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, ErrEmptyOffset
	}
	if strings.HasSuffix(s, "%") {
		numStr := strings.TrimSpace(strings.TrimSuffix(s, "%"))
		pct, err := strconv.ParseFloat(numStr, 64)
		if err != nil || math.IsNaN(pct) || math.IsInf(pct, 0) || pct < 0 || pct > 100 {
			return 0, ErrInvalidOffset
		}
		if size <= 0 {
			return 0, nil
		}
		off := int64(math.Round(pct / 100.0 * float64(size-1)))
		return clampOffset(off, size), nil
	}

	relative := int64(0)
	isRelative := false
	switch s[0] {
	case '+':
		isRelative = true
		relative = 1
		s = strings.TrimSpace(s[1:])
	case '-':
		isRelative = true
		relative = -1
		s = strings.TrimSpace(s[1:])
	}
	if s == "" {
		return 0, ErrInvalidOffset
	}

	val, err := parseUnsignedOffset(s)
	if err != nil {
		return 0, err
	}
	if val > math.MaxInt64 {
		return 0, ErrOffsetRange
	}
	var target int64
	if isRelative {
		if relative < 0 {
			target = current - int64(val)
		} else {
			if int64(val) > math.MaxInt64-current {
				return 0, ErrOffsetRange
			}
			target = current + int64(val)
		}
	} else {
		target = int64(val)
	}
	if target < 0 || (size > 0 && target >= size) || (size == 0 && target != 0) {
		return 0, ErrOffsetRange
	}
	return target, nil
}

// ParseOffsetRange parses a "Select Between Offsets" expression into an inclusive
// [start, end] byte range. Supported formats:
//   - "0x10..0x3F" / "0x10-0x3F" / "0x10, 0x3F" / "0x10:0x3F" (inclusive start..end)
//   - "0x10 +32" / "0x10 +0x20" (start offset and byte length, selects start..start+len-1)
func ParseOffsetRange(raw string, current, size int64) (start, end int64, err error) {
	if size <= 0 {
		return 0, 0, ErrOffsetRange
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, ErrEmptyOffset
	}
	var left, right string
	byLength := false
	switch {
	case strings.Contains(s, ".."):
		parts := strings.SplitN(s, "..", 2)
		left, right = parts[0], parts[1]
	case strings.Contains(s, ","):
		parts := strings.SplitN(s, ",", 2)
		left, right = parts[0], parts[1]
	case strings.Contains(s, ":"):
		parts := strings.SplitN(s, ":", 2)
		left, right = parts[0], parts[1]
	case strings.Contains(s, "+") && strings.Index(s, "+") > 0:
		idx := strings.Index(s, "+")
		left, right = s[:idx], s[idx+1:]
		byLength = true
	case strings.Contains(s, "-") && strings.Index(s, "-") > 0:
		idx := strings.Index(s, "-")
		left, right = s[:idx], s[idx+1:]
	default:
		fields := strings.Fields(s)
		if len(fields) != 2 {
			return 0, 0, ErrInvalidOffset
		}
		left, right = fields[0], fields[1]
		if strings.HasPrefix(right, "+") {
			right = right[1:]
			byLength = true
		}
	}

	start, err = ParseOffset(left, current, size)
	if err != nil {
		return 0, 0, err
	}
	if byLength {
		length, lerr := parseUnsignedOffset(strings.TrimSpace(right))
		if lerr != nil || length == 0 || length > uint64(size-start) {
			return 0, 0, ErrOffsetRange
		}
		return start, start + int64(length) - 1, nil
	}
	end, err = ParseOffset(right, start, size)
	if err != nil {
		return 0, 0, err
	}
	if end < start {
		start, end = end, start
	}
	return start, end, nil
}

func parseUnsignedOffset(s string) (uint64, error) {
	cleaned := strings.ReplaceAll(s, "_", "")
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	if cleaned == "" {
		return 0, ErrInvalidOffset
	}
	base := 10
	switch {
	case strings.HasPrefix(cleaned, "0x") || strings.HasPrefix(cleaned, "0X"):
		base = 16
		cleaned = cleaned[2:]
	case strings.HasPrefix(cleaned, "$"):
		base = 16
		cleaned = cleaned[1:]
	case strings.HasSuffix(cleaned, "h") || strings.HasSuffix(cleaned, "H"):
		base = 16
		cleaned = cleaned[:len(cleaned)-1]
	default:
		for i := 0; i < len(cleaned); i++ {
			c := cleaned[i]
			if (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
				base = 16
				break
			}
		}
	}
	if cleaned == "" {
		return 0, ErrInvalidOffset
	}
	v, err := strconv.ParseUint(cleaned, base, 64)
	if err != nil {
		return 0, ErrInvalidOffset
	}
	return v, nil
}

func clampOffset(off, size int64) int64 {
	if size <= 0 || off < 0 {
		return 0
	}
	if off >= size {
		return size - 1
	}
	return off
}

// ParseSingleByte parses a single byte value (e.g. "00", "90", "0xFF", "FF").
func ParseSingleByte(raw string) (byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, ErrBadValue
	}
	s = strings.TrimPrefix(s, "0x")
	s = strings.TrimPrefix(s, "0X")
	if len(s) == 0 || len(s) > 2 {
		return 0, ErrBadValue
	}
	v, err := strconv.ParseUint(s, 16, 8)
	if err != nil {
		return 0, ErrBadValue
	}
	return byte(v), nil
}

// --- Copy As Formats (100% aligned with microsoft/vscode-hexeditor) ---

type CopyFormat uint8

const (
	CopyHex         CopyFormat = iota // "Hex Octets": 48 65 6C 6C 6F
	CopyHexCompact                    // "Hex": 48656c6c6f
	CopyLiteral                       // "Literal": \x48\x65\x6c\x6c\x6f
	CopyASCII                         // Printable ASCII
	CopyUTF8                          // "UTF-8"
	CopyBase64                        // "Base64"
	CopyCArray                        // "C": unsigned char data[N] = { ... };
	CopyGoSlice                       // "Go": var data = []byte{ ... }
	CopyJavaArray                     // "Java": byte data[] = { ... };
	CopyJSONArray                     // "JSON": [72, 101, ...]
	CopyPythonBytes                   // Python: b"\x48\x65..."
	CopyHexDump                       // "Hex Dump": hexdump -C -v
)

// NormalizeCopyFormat maps a hexeditor.copyType setting string to CopyFormat.
func NormalizeCopyFormat(raw string) CopyFormat {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "hex":
		return CopyHexCompact
	case "literal":
		return CopyLiteral
	case "ascii":
		return CopyASCII
	case "utf-8", "utf8":
		return CopyUTF8
	case "base64":
		return CopyBase64
	case "c":
		return CopyCArray
	case "go":
		return CopyGoSlice
	case "java":
		return CopyJavaArray
	case "json":
		return CopyJSONArray
	case "python":
		return CopyPythonBytes
	case "hex dump", "hexdump":
		return CopyHexDump
	default:
		return CopyHex
	}
}

// FormatBytes formats raw bytes according to format for clipboard Copy As.
func FormatBytes(data []byte, format CopyFormat) string {
	return FormatBytesAt(data, 0, "data", format)
}

// FormatBytesAt formats raw bytes with starting offset and variable name context
// (used by Hex Dump, C, Go, and Java formats, matching VS Code Hex Editor).
func FormatBytesAt(data []byte, startOffset int64, varName string, format CopyFormat) string {
	name := sanitizeIdent(varName)
	switch format {
	case CopyHex:
		return FormatHexBytes(data, true)
	case CopyHexCompact:
		return hex.EncodeToString(data)
	case CopyLiteral:
		return FormatLiteralBytes(data)
	case CopyASCII:
		return FormatASCIIBytes(data)
	case CopyUTF8:
		return string(data)
	case CopyBase64:
		return base64.StdEncoding.EncodeToString(data)
	case CopyCArray:
		return FormatCArrayNamed(data, name)
	case CopyGoSlice:
		return FormatGoSliceNamed(data, name)
	case CopyJavaArray:
		return FormatJavaArrayNamed(data, name)
	case CopyJSONArray:
		return FormatJSONArray(data)
	case CopyPythonBytes:
		return FormatPythonBytes(data)
	case CopyHexDump:
		return FormatHexDump(data, startOffset)
	default:
		return FormatHexBytes(data, true)
	}
}

func sanitizeIdent(raw string) string {
	var sb strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			if sb.Len() == 0 && c >= '0' && c <= '9' {
				sb.WriteByte('_')
			}
			sb.WriteByte(c)
		} else if sb.Len() > 0 {
			sb.WriteByte('_')
		}
	}
	if sb.Len() == 0 {
		return "data"
	}
	return sb.String()
}

// FormatHexBytes formats data as space-separated two-digit hex bytes.
func FormatHexBytes(data []byte, uppercase bool) string {
	if len(data) == 0 {
		return ""
	}
	const upperHex = "0123456789ABCDEF"
	const lowerHex = "0123456789abcdef"
	digits := upperHex
	if !uppercase {
		digits = lowerHex
	}
	out := make([]byte, len(data)*3-1)
	for i, b := range data {
		off := i * 3
		out[off] = digits[b>>4]
		out[off+1] = digits[b&0x0F]
		if i+1 < len(data) {
			out[off+2] = ' '
		}
	}
	return string(out)
}

// FormatLiteralBytes formats data as \x48\x65... matching VS Code's Literal format.
func FormatLiteralBytes(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(data) * 4)
	for _, b := range data {
		fmt.Fprintf(&sb, `\x%02x`, b)
	}
	return sb.String()
}

// FormatASCIIBytes formats data as printable ASCII (replacing non-printable
// bytes with '.').
func FormatASCIIBytes(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	out := make([]byte, len(data))
	for i, b := range data {
		if b >= 0x20 && b <= 0x7E {
			out[i] = b
		} else {
			out[i] = '.'
		}
	}
	return string(out)
}

// FormatCArray formats data as a comma-separated C hex byte literal list.
func FormatCArray(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(data) * 6)
	for i, b := range data {
		if i > 0 {
			sb.WriteString(", ")
		}
		fmt.Fprintf(&sb, "0x%02X", b)
	}
	return sb.String()
}

// FormatCArrayNamed formats data as a C unsigned char array declaration.
func FormatCArrayNamed(data []byte, name string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "unsigned char %s[%d] = {\n", name, len(data))
	writeHexArrayBody(&sb, data)
	sb.WriteString("};\n")
	return sb.String()
}

// FormatGoSliceNamed formats data as a Go byte slice declaration.
func FormatGoSliceNamed(data []byte, name string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "// %s (%d bytes)\nvar %s = []byte{\n", name, len(data), name)
	writeHexArrayBody(&sb, data)
	sb.WriteString("}\n")
	return sb.String()
}

// FormatJavaArrayNamed formats data as a Java byte array declaration.
func FormatJavaArrayNamed(data []byte, name string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "byte %s[] = {\n", name)
	for i, b := range data {
		if i%8 == 0 {
			sb.WriteByte('\t')
		}
		if b >= 0x80 {
			fmt.Fprintf(&sb, "(byte)0x%02x, ", b)
		} else {
			fmt.Fprintf(&sb, "0x%02x, ", b)
		}
		if i%8 == 7 || i+1 == len(data) {
			sb.WriteByte('\n')
		}
	}
	sb.WriteString("};\n")
	return sb.String()
}

func writeHexArrayBody(sb *strings.Builder, data []byte) {
	for i, b := range data {
		if i%8 == 0 {
			sb.WriteByte('\t')
		}
		fmt.Fprintf(sb, "0x%02x, ", b)
		if i%8 == 7 || i+1 == len(data) {
			sb.WriteByte('\n')
		}
	}
}

// FormatJSONArray formats data as a JSON array of unsigned byte integers.
func FormatJSONArray(data []byte) string {
	var sb strings.Builder
	sb.Grow(len(data)*4 + 2)
	sb.WriteByte('[')
	for i, b := range data {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(strconv.Itoa(int(b)))
	}
	sb.WriteByte(']')
	return sb.String()
}

// FormatPythonBytes formats data as a Python bytes literal.
func FormatPythonBytes(data []byte) string {
	return `b"` + FormatLiteralBytes(data) + `"`
}

// FormatHexDump formats data in canonical `hexdump -C -v` style starting at startOffset.
func FormatHexDump(data []byte, startOffset int64) string {
	if len(data) == 0 {
		return ""
	}
	if startOffset < 0 {
		startOffset = 0
	}
	var sb strings.Builder
	for i := 0; i < len(data); i += 16 {
		line := data[i:min(i+16, len(data))]
		fmt.Fprintf(&sb, "%08x  ", uint64(startOffset)+uint64(i))
		for j := 0; j < 16; j++ {
			if j < len(line) {
				fmt.Fprintf(&sb, "%02x ", line[j])
			} else {
				sb.WriteString("   ")
			}
			if j == 7 {
				sb.WriteByte(' ')
			}
		}
		sb.WriteString(" |")
		for _, b := range line {
			if b >= 0x20 && b <= 0x7E {
				sb.WriteByte(b)
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteString("|\n")
	}
	fmt.Fprintf(&sb, "%08x\n", uint64(startOffset)+uint64(len(data)))
	return sb.String()
}

// ParsePasteBytes converts clipboard text into raw bytes.
// When inASCIIPane is false, hex strings (e.g. "48 65 6C 6C 6F", "0x48, 0x65",
// "\x48\x65", or "deadbeef") are decoded into bytes; if the text is not valid
// hex, it falls back to the raw UTF-8 bytes of text.
// When inASCIIPane is true, raw UTF-8 bytes are returned directly.
func ParsePasteBytes(text string, inASCIIPane bool) []byte {
	if text == "" {
		return nil
	}
	if !inASCIIPane {
		if b, ok := parseLooseHexBytes(text); ok {
			return b
		}
	}
	return []byte(text)
}

func parseLooseHexBytes(text string) ([]byte, bool) {
	s := strings.TrimSpace(text)
	if s == "" {
		return nil, false
	}
	s = strings.ReplaceAll(s, "0x", " ")
	s = strings.ReplaceAll(s, "0X", " ")
	s = strings.ReplaceAll(s, `\x`, " ")
	s = strings.ReplaceAll(s, `\X`, " ")
	var clean strings.Builder
	clean.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'):
			clean.WriteByte(c)
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ',' || c == '-' || c == '_' || c == ':':
			continue
		default:
			return nil, false
		}
	}
	hexStr := clean.String()
	if len(hexStr) == 0 || len(hexStr)%2 != 0 {
		return nil, false
	}
	out, err := hex.DecodeString(hexStr)
	if err != nil {
		return nil, false
	}
	return out, true
}

// --- Wildcard-Capable Hex Search Pattern & Non-Zero Byte Scanner ---

type HexToken struct {
	Value byte
	Mask  byte
}

type HexPattern struct {
	Tokens []HexToken
}

func (p HexPattern) HasWildcards() bool {
	for _, tok := range p.Tokens {
		if tok.Mask != 0xFF {
			return true
		}
	}
	return false
}

func (p HexPattern) ExactBytes() []byte {
	out := make([]byte, len(p.Tokens))
	for i, tok := range p.Tokens {
		out[i] = tok.Value
	}
	return out
}

func (p HexPattern) Matches(window []byte) bool {
	if len(window) < len(p.Tokens) {
		return false
	}
	for i, tok := range p.Tokens {
		if tok.Mask != 0 && (window[i]&tok.Mask) != tok.Value {
			return false
		}
	}
	return true
}

// ParseHexPatternWithWildcards parses a hex search pattern supporting '?' and
// '??' / '*' wildcards (e.g. "DE ?? BE EF", "4? 5A", "deadbeef").
func ParseHexPatternWithWildcards(raw string) (HexPattern, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return HexPattern{}, ErrEmptyPattern
	}
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '-' || r == '_' || r == ','
	})
	var nibbles []byte
	for _, f := range fields {
		f = strings.TrimPrefix(f, "0x")
		f = strings.TrimPrefix(f, "0X")
		if f == "?" || f == "*" {
			nibbles = append(nibbles, 0xFF, 0xFF)
			continue
		}
		for i := 0; i < len(f); i++ {
			c := f[i]
			switch {
			case c >= '0' && c <= '9':
				nibbles = append(nibbles, c-'0')
			case c >= 'a' && c <= 'f':
				nibbles = append(nibbles, c-'a'+10)
			case c >= 'A' && c <= 'F':
				nibbles = append(nibbles, c-'A'+10)
			case c == '?' || c == '*':
				nibbles = append(nibbles, 0xFF)
			default:
				return HexPattern{}, ErrBadPattern
			}
		}
	}
	if len(nibbles) == 0 {
		return HexPattern{}, ErrEmptyPattern
	}
	if len(nibbles)%2 != 0 {
		return HexPattern{}, ErrBadPattern
	}
	tokens := make([]HexToken, len(nibbles)/2)
	for i := range tokens {
		hi, lo := nibbles[i*2], nibbles[i*2+1]
		var val, mask byte
		if hi != 0xFF {
			val |= hi << 4
			mask |= 0xF0
		}
		if lo != 0xFF {
			val |= lo
			mask |= 0x0F
		}
		tokens[i] = HexToken{Value: val, Mask: mask}
	}
	return HexPattern{Tokens: tokens}, nil
}

type MatchSpan struct {
	Start int64
	End   int64
}

// ScanHexPattern streams through src via ReadRawAt (never polluting the viewport LRU)
// and finds up to maxMatches non-overlapping matches of pat.
func ScanHexPattern(ctx context.Context, src pagedfile.ByteSource, pat HexPattern, maxMatches int) (matches []MatchSpan, capped bool, err error) {
	plen := len(pat.Tokens)
	if src == nil || plen == 0 {
		return nil, false, nil
	}
	if maxMatches <= 0 {
		maxMatches = 10_000
	}
	size := src.Size()
	if size < int64(plen) {
		return nil, false, nil
	}
	anchorIdx := -1
	var anchorVal byte
	for i, tok := range pat.Tokens {
		if tok.Mask == 0xFF {
			anchorIdx = i
			anchorVal = tok.Value
			break
		}
	}

	const chunkSize = 256 << 10
	bufSize := max(chunkSize, plen*4)
	buf := make([]byte, bufSize)

	var off int64
	for off+int64(plen) <= size {
		if err := ctx.Err(); err != nil {
			return matches, capped, err
		}
		want := int64(len(buf))
		if rem := size - off; want > rem {
			want = rem
		}
		n, rerr := src.ReadRawAt(buf[:want], off)
		if rerr != nil && rerr != io.EOF {
			return matches, capped, rerr
		}
		if n < plen {
			break
		}
		limit := n - plen
		i := 0
		for i <= limit {
			if anchorIdx >= 0 && buf[i+anchorIdx] != anchorVal {
				i++
				continue
			}
			if pat.Matches(buf[i : i+plen]) {
				if len(matches) >= maxMatches {
					return matches, true, nil
				}
				matches = append(matches, MatchSpan{
					Start: off + int64(i),
					End:   off + int64(i+plen),
				})
				i += plen
				continue
			}
			i++
		}
		step := int64(n - plen + 1)
		if step <= 0 {
			break
		}
		if len(matches) > 0 && matches[len(matches)-1].End > off+step {
			step = matches[len(matches)-1].End - off
		}
		off += step
	}
	return matches, false, nil
}

// FindNonZeroByte scans forward (forward=true, starting strictly after fromOff)
// or backward (forward=false, starting strictly before fromOff) using ReadRawAt
// to locate the nearest non-zero byte without polluting the viewport LRU.
func FindNonZeroByte(ctx context.Context, src pagedfile.ByteSource, fromOff int64, forward bool) (int64, bool, error) {
	if src == nil {
		return 0, false, nil
	}
	size := src.Size()
	if size <= 0 {
		return 0, false, nil
	}
	const chunkSize = 256 << 10
	buf := make([]byte, chunkSize)

	if forward {
		off := max(int64(0), fromOff+1)
		for off < size {
			if err := ctx.Err(); err != nil {
				return 0, false, err
			}
			want := min(int64(len(buf)), size-off)
			n, err := src.ReadRawAt(buf[:want], off)
			if err != nil && err != io.EOF {
				return 0, false, err
			}
			if n == 0 {
				break
			}
			for i := 0; i < n; i++ {
				if buf[i] != 0 {
					return off + int64(i), true, nil
				}
			}
			off += int64(n)
		}
		return 0, false, nil
	}

	// Backward scan: end is exclusive upper bound (<= fromOff).
	end := min(size, fromOff)
	for end > 0 {
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
		start := max(int64(0), end-int64(len(buf)))
		want := int(end - start)
		n, err := src.ReadRawAt(buf[:want], start)
		if err != nil && err != io.EOF {
			return 0, false, err
		}
		if n == 0 {
			break
		}
		for i := n - 1; i >= 0; i-- {
			if buf[i] != 0 {
				return start + int64(i), true, nil
			}
		}
		end = start
	}
	return 0, false, nil
}

// --- Data Inspector (Official VS Code Types + Bidirectional Encode) ---

type InspectorField uint8

const (
	FieldNone InspectorField = iota
	FieldBinary
	FieldOctal
	FieldUint8
	FieldInt8
	FieldUint16
	FieldInt16
	FieldUint24
	FieldInt24
	FieldUint32
	FieldInt32
	FieldUint64
	FieldInt64
	FieldULEB128
	FieldSLEB128
	FieldFloat16
	FieldBFloat16
	FieldFloat32
	FieldFloat64
	FieldGUID
	FieldUTF8
	FieldUTF16
)

// Editable reports whether field supports bidirectional write-back into bytes.
func (f InspectorField) Editable() bool {
	switch f {
	case FieldBinary, FieldOctal,
		FieldUint8, FieldInt8,
		FieldUint16, FieldInt16,
		FieldUint24, FieldInt24,
		FieldUint32, FieldInt32,
		FieldUint64, FieldInt64,
		FieldFloat16, FieldBFloat16,
		FieldFloat32, FieldFloat64:
		return true
	default:
		return false
	}
}

// InspectorValues holds decoded primitive interpretations of up to 16 bytes at
// the active cursor offset (or active selection). Empty strings indicate insufficient bytes.
type InspectorValues struct {
	Binary   string
	Octal    string
	Uint8    string
	Int8     string
	Uint16   string
	Int16    string
	Uint24   string
	Int24    string
	Uint32   string
	Int32    string
	Uint64   string
	Int64    string
	ULEB128  string
	SLEB128  string
	Float16  string
	BFloat16 string
	Float32  string
	Float64  string
	GUID     string
	UTF8     string
	UTF16    string
}

// Inspect decodes up to 16 bytes starting at the cursor using the chosen byte order.
func Inspect(data []byte, bigEndian bool) InspectorValues {
	var out InspectorValues
	if len(data) == 0 {
		return out
	}
	var order binary.ByteOrder = binary.LittleEndian
	if bigEndian {
		order = binary.BigEndian
	}

	b0 := data[0]
	out.Binary = fmt.Sprintf("%08b", b0)
	out.Octal = fmt.Sprintf("%03o", b0)
	out.Uint8 = strconv.FormatUint(uint64(b0), 10)
	out.Int8 = strconv.FormatInt(int64(int8(b0)), 10)
	out.ULEB128 = decodeULEB128(data)
	out.SLEB128 = decodeSLEB128(data)

	if len(data) >= 2 {
		u16 := order.Uint16(data[:2])
		out.Uint16 = strconv.FormatUint(uint64(u16), 10)
		out.Int16 = strconv.FormatInt(int64(int16(u16)), 10)
		out.Float16 = formatFloat(decodeFloat16(u16), 32)
		out.BFloat16 = formatFloat(decodeBFloat16(u16), 32)
		out.UTF16 = decodeUTF16First(data, order)
	}
	if len(data) >= 3 {
		var u24 uint32
		if bigEndian {
			u24 = uint32(data[0])<<16 | uint32(data[1])<<8 | uint32(data[2])
		} else {
			u24 = uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16
		}
		out.Uint24 = strconv.FormatUint(uint64(u24), 10)
		i24 := int32(u24)
		if i24&0x800000 != 0 {
			i24 |= ^int32(0xFFFFFF)
		}
		out.Int24 = strconv.FormatInt(int64(i24), 10)
	}
	if len(data) >= 4 {
		u32 := order.Uint32(data[:4])
		out.Uint32 = strconv.FormatUint(uint64(u32), 10)
		out.Int32 = strconv.FormatInt(int64(int32(u32)), 10)
		out.Float32 = formatFloat(float64(math.Float32frombits(u32)), 32)
	}
	if len(data) >= 8 {
		u64 := order.Uint64(data[:8])
		out.Uint64 = strconv.FormatUint(u64, 10)
		out.Int64 = strconv.FormatInt(int64(u64), 10)
		out.Float64 = formatFloat(math.Float64frombits(u64), 64)
	}
	if len(data) >= 16 {
		out.GUID = formatGUID(data[:16], bigEndian)
	}

	r, n := utf8.DecodeRune(data)
	if r == utf8.RuneError && n == 1 {
		out.UTF8 = "Invalid"
	} else {
		out.UTF8 = formatInspectedRune(r)
	}
	return out
}

func decodeULEB128(data []byte) string {
	res := new(big.Int)
	var shift uint
	for i := 0; i < len(data); i++ {
		if shift > 128 {
			return ""
		}
		b := data[i]
		part := big.NewInt(int64(b & 0x7F))
		part.Lsh(part, shift)
		res.Or(res, part)
		if b&0x80 == 0 {
			return res.String()
		}
		shift += 7
	}
	return ""
}

func decodeSLEB128(data []byte) string {
	res := new(big.Int)
	var shift uint
	for i := 0; i < len(data); i++ {
		if shift > 128 {
			return ""
		}
		b := data[i]
		part := big.NewInt(int64(b & 0x7F))
		part.Lsh(part, shift)
		res.Or(res, part)
		shift += 7
		if b&0x80 == 0 {
			if b&0x40 != 0 {
				signMask := new(big.Int).Lsh(big.NewInt(1), shift)
				res.Sub(res, signMask)
			}
			return res.String()
		}
	}
	return ""
}

func decodeFloat16(bits uint16) float64 {
	sign := float64(1)
	if bits>>15 != 0 {
		sign = -1
	}
	exp := int((bits >> 10) & 0x1F)
	frac := int(bits & 0x03FF)
	switch exp {
	case 0:
		return sign * math.Ldexp(float64(frac), -24)
	case 31:
		if frac != 0 {
			return math.NaN()
		}
		return math.Inf(int(sign))
	default:
		return sign * math.Ldexp(float64(1024+frac), exp-25)
	}
}

func encodeFloat16(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xFF) - 127 + 15
	frac := bits & 0x007FFFFF
	if exp >= 31 {
		if ((bits>>23)&0xFF) == 0xFF && frac != 0 {
			return sign | 0x7E00
		}
		return sign | 0x7C00
	}
	if exp <= 0 {
		if exp < -10 {
			return sign
		}
		mant := (frac | 0x00800000) >> uint(14-exp)
		return sign | uint16(mant)
	}
	return sign | uint16(exp<<10) | uint16(frac>>13)
}

func decodeBFloat16(bits uint16) float64 {
	return float64(math.Float32frombits(uint32(bits) << 16))
}

func encodeBFloat16(f float32) uint16 {
	bits := math.Float32bits(f)
	return uint16(bits >> 16)
}

func formatGUID(b []byte, bigEndian bool) string {
	var idx [16]int
	if bigEndian {
		idx = [16]int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	} else {
		idx = [16]int{3, 2, 1, 0, 5, 4, 7, 6, 8, 9, 10, 11, 12, 13, 14, 15}
	}
	return fmt.Sprintf("{%02X%02X%02X%02X-%02X%02X-%02X%02X-%02X%02X-%02X%02X%02X%02X%02X%02X}",
		b[idx[0]], b[idx[1]], b[idx[2]], b[idx[3]],
		b[idx[4]], b[idx[5]],
		b[idx[6]], b[idx[7]],
		b[idx[8]], b[idx[9]],
		b[idx[10]], b[idx[11]], b[idx[12]], b[idx[13]], b[idx[14]], b[idx[15]])
}

// EncodeInspectorValue encodes a user-edited Data Inspector string back into
// raw bytes using the selected endianness.
func EncodeInspectorValue(field InspectorField, raw string, bigEndian bool) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, ErrBadValue
	}
	var order binary.ByteOrder = binary.LittleEndian
	if bigEndian {
		order = binary.BigEndian
	}
	switch field {
	case FieldBinary:
		cleaned := strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "_", "")
		cleaned = strings.TrimPrefix(strings.TrimPrefix(cleaned, "0b"), "0B")
		v, err := strconv.ParseUint(cleaned, 2, 8)
		if err != nil {
			return nil, ErrBadValue
		}
		return []byte{byte(v)}, nil
	case FieldOctal:
		cleaned := strings.TrimPrefix(strings.TrimPrefix(s, "0o"), "0O")
		v, err := strconv.ParseUint(cleaned, 8, 8)
		if err != nil {
			return nil, ErrBadValue
		}
		return []byte{byte(v)}, nil
	case FieldUint8:
		v, err := strconv.ParseUint(s, 0, 8)
		if err != nil {
			return nil, ErrBadValue
		}
		return []byte{byte(v)}, nil
	case FieldInt8:
		v, err := strconv.ParseInt(s, 0, 8)
		if err != nil {
			return nil, ErrBadValue
		}
		return []byte{byte(int8(v))}, nil
	case FieldUint16:
		v, err := strconv.ParseUint(s, 0, 16)
		if err != nil {
			return nil, ErrBadValue
		}
		out := make([]byte, 2)
		order.PutUint16(out, uint16(v))
		return out, nil
	case FieldInt16:
		v, err := strconv.ParseInt(s, 0, 16)
		if err != nil {
			return nil, ErrBadValue
		}
		out := make([]byte, 2)
		order.PutUint16(out, uint16(int16(v)))
		return out, nil
	case FieldUint24:
		v, err := strconv.ParseUint(s, 0, 24)
		if err != nil {
			return nil, ErrBadValue
		}
		return encodeUint24(uint32(v), bigEndian), nil
	case FieldInt24:
		v, err := strconv.ParseInt(s, 0, 32)
		if err != nil || v < -(1<<23) || v > (1<<23)-1 {
			return nil, ErrBadValue
		}
		return encodeUint24(uint32(v)&0xFFFFFF, bigEndian), nil
	case FieldUint32:
		v, err := strconv.ParseUint(s, 0, 32)
		if err != nil {
			return nil, ErrBadValue
		}
		out := make([]byte, 4)
		order.PutUint32(out, uint32(v))
		return out, nil
	case FieldInt32:
		v, err := strconv.ParseInt(s, 0, 32)
		if err != nil {
			return nil, ErrBadValue
		}
		out := make([]byte, 4)
		order.PutUint32(out, uint32(int32(v)))
		return out, nil
	case FieldUint64:
		v, err := strconv.ParseUint(s, 0, 64)
		if err != nil {
			return nil, ErrBadValue
		}
		out := make([]byte, 8)
		order.PutUint64(out, v)
		return out, nil
	case FieldInt64:
		v, err := strconv.ParseInt(s, 0, 64)
		if err != nil {
			return nil, ErrBadValue
		}
		out := make([]byte, 8)
		order.PutUint64(out, uint64(v))
		return out, nil
	case FieldFloat16:
		v, err := strconv.ParseFloat(s, 32)
		if err != nil {
			return nil, ErrBadValue
		}
		out := make([]byte, 2)
		order.PutUint16(out, encodeFloat16(float32(v)))
		return out, nil
	case FieldBFloat16:
		v, err := strconv.ParseFloat(s, 32)
		if err != nil {
			return nil, ErrBadValue
		}
		out := make([]byte, 2)
		order.PutUint16(out, encodeBFloat16(float32(v)))
		return out, nil
	case FieldFloat32:
		v, err := strconv.ParseFloat(s, 32)
		if err != nil {
			return nil, ErrBadValue
		}
		out := make([]byte, 4)
		order.PutUint32(out, math.Float32bits(float32(v)))
		return out, nil
	case FieldFloat64:
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, ErrBadValue
		}
		out := make([]byte, 8)
		order.PutUint64(out, math.Float64bits(v))
		return out, nil
	default:
		return nil, ErrBadValue
	}
}

func encodeUint24(v uint32, bigEndian bool) []byte {
	if bigEndian {
		return []byte{byte(v >> 16), byte(v >> 8), byte(v)}
	}
	return []byte{byte(v), byte(v >> 8), byte(v >> 16)}
}

func decodeUTF16First(data []byte, order binary.ByteOrder) string {
	if len(data) < 2 {
		return ""
	}
	u0 := order.Uint16(data[:2])
	if utf16.IsSurrogate(rune(u0)) {
		if len(data) < 4 {
			return "Invalid"
		}
		u1 := order.Uint16(data[2:4])
		r := utf16.DecodeRune(rune(u0), rune(u1))
		if r == unicodeReplacement {
			return "Invalid"
		}
		return formatInspectedRune(r)
	}
	return formatInspectedRune(rune(u0))
}

const unicodeReplacement = '\uFFFD'

func formatInspectedRune(r rune) string {
	switch {
	case r == '\n':
		return fmt.Sprintf(`'\n' (U+%04X)`, r)
	case r == '\r':
		return fmt.Sprintf(`'\r' (U+%04X)`, r)
	case r == '\t':
		return fmt.Sprintf(`'\t' (U+%04X)`, r)
	case r == 0:
		return "NUL (U+0000)"
	case r < 0x20 || r == 0x7F:
		return fmt.Sprintf("CTRL (U+%04X)", r)
	default:
		return fmt.Sprintf("%q (U+%04X)", r, r)
	}
}

func formatFloat(v float64, bitSize int) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "+Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	default:
		return strconv.FormatFloat(v, 'g', -1, bitSize)
	}
}
