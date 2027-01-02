package hexdoc

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"strings"
	"testing"

	"mte/internal/pagedfile"
)

func TestClassifyByte(t *testing.T) {
	cases := []struct {
		b    byte
		want ByteClass
	}{
		{0x00, ByteNull},
		{' ', ByteWhitespace},
		{'\n', ByteWhitespace},
		{'\r', ByteWhitespace},
		{'\t', ByteWhitespace},
		{0x01, ByteControl},
		{0x1F, ByteControl},
		{0x7F, ByteControl},
		{'0', ByteDigit},
		{'9', ByteDigit},
		{'A', ByteAlpha},
		{'z', ByteAlpha},
		{'!', BytePunct},
		{'~', BytePunct},
		{0x80, ByteHigh},
		{0xFE, ByteHigh},
		{0xFF, ByteFF},
	}
	for _, tc := range cases {
		if got := ClassifyByte(tc.b); got != tc.want {
			t.Errorf("ClassifyByte(0x%02X) = %v, want %v", tc.b, got, tc.want)
		}
	}
}

func TestOffsetAndRangeParsing(t *testing.T) {
	if got := OffsetDigits(100); got != 8 {
		t.Fatalf("OffsetDigits(100) = %d, want 8", got)
	}
	if got := OffsetDigits(1 << 33); got != 10 {
		t.Fatalf("OffsetDigits(8 GiB) = %d, want 10", got)
	}
	if got := FormatOffset(0x1A4, 8); got != "000001A4" {
		t.Fatalf("FormatOffset = %q, want 000001A4", got)
	}
	if got := FormatOffsetDecimal(420, 8); got != "0000000420" {
		t.Fatalf("FormatOffsetDecimal = %q, want 0000000420", got)
	}

	s, e, err := ParseOffsetRange("0x10..0x2F", 0, 100)
	if err != nil || s != 0x10 || e != 0x2F {
		t.Fatalf("ParseOffsetRange(0x10..0x2F) = (%d, %d, %v)", s, e, err)
	}
	s, e, err = ParseOffsetRange("0x10 +16", 0, 100)
	if err != nil || s != 0x10 || e != 0x1F {
		t.Fatalf("ParseOffsetRange(0x10 +16) = (%d, %d, %v)", s, e, err)
	}
	s, e, err = ParseOffsetRange("32, 16", 0, 100)
	if err != nil || s != 16 || e != 32 {
		t.Fatalf("ParseOffsetRange reversed = (%d, %d, %v)", s, e, err)
	}
}

func TestOfficialCopyAsFormatsAndParsePaste(t *testing.T) {
	data := []byte{0x48, 0x65, 0x00, 0xFF}
	if got := FormatBytes(data, CopyHex); got != "48 65 00 FF" {
		t.Fatalf("CopyHex = %q", got)
	}
	if got := FormatBytes(data, CopyHexCompact); got != "486500ff" {
		t.Fatalf("CopyHexCompact = %q", got)
	}
	if got := FormatBytes(data, CopyLiteral); got != `\x48\x65\x00\xff` {
		t.Fatalf("CopyLiteral = %q", got)
	}
	if got := FormatBytes(data, CopyASCII); got != "He.." {
		t.Fatalf("CopyASCII = %q", got)
	}
	if got := FormatBytes(data, CopyBase64); got != "SGUA/w==" {
		t.Fatalf("CopyBase64 = %q", got)
	}
	if got := FormatBytesAt(data, 0, "sample", CopyCArray); !strings.Contains(got, "unsigned char sample[4]") || !strings.Contains(got, "0x48") {
		t.Fatalf("CopyCArray = %q", got)
	}
	if got := FormatBytesAt(data, 0, "sample", CopyGoSlice); !strings.Contains(got, "var sample = []byte{") {
		t.Fatalf("CopyGoSlice = %q", got)
	}
	if got := FormatBytesAt(data, 0, "sample", CopyJavaArray); !strings.Contains(got, "byte sample[]") || !strings.Contains(got, "(byte)0xff") {
		t.Fatalf("CopyJavaArray = %q", got)
	}
	if got := FormatBytes(data, CopyJSONArray); got != "[72, 101, 0, 255]" {
		t.Fatalf("CopyJSONArray = %q", got)
	}
	if got := FormatBytes(data, CopyPythonBytes); got != `b"\x48\x65\x00\xff"` {
		t.Fatalf("CopyPythonBytes = %q", got)
	}
	if got := FormatBytesAt(data, 0x10, "sample", CopyHexDump); !strings.Contains(got, "00000010  48 65 00 ff") || !strings.Contains(got, "|He..|") {
		t.Fatalf("CopyHexDump = %q", got)
	}

	if got := ParsePasteBytes(`\x48\x65\x00\xff`, false); !bytes.Equal(got, data) {
		t.Fatalf("ParsePasteBytes literal = %X", got)
	}
}

func TestDecodedRowEncodingsAndControlPictures(t *testing.T) {
	// Control pictures rendering.
	cells := DecodeRowCells([]byte{0x00, 0x0A, 'A', 0x7F}, DecodedASCII, true)
	if cells[0].Rune != '␀' || cells[1].Rune != '␊' || cells[2].Rune != 'A' || cells[3].Rune != '␡' {
		t.Fatalf("control pictures = %+v", cells)
	}

	// UTF-8 multi-byte character keeps column alignment.
	u8 := []byte("中A")
	u8Cells := DecodeRowCells(u8, DecodedUTF8, false)
	if len(u8Cells) != 4 || u8Cells[0].Rune != '中' || u8Cells[1].Rune != 0 || u8Cells[2].Rune != 0 || u8Cells[3].Rune != 'A' {
		t.Fatalf("UTF-8 cells = %+v", u8Cells)
	}

	// UTF-16 LE decoding.
	u16 := []byte{'H', 0x00, 'i', 0x00}
	u16Cells := DecodeRowCells(u16, DecodedUTF16LE, false)
	if u16Cells[0].Rune != 'H' || u16Cells[2].Rune != 'i' {
		t.Fatalf("UTF-16 LE cells = %+v", u16Cells)
	}
}

func TestFindNonZeroByteAndWildcardScan(t *testing.T) {
	raw := make([]byte, 128)
	raw[20] = 0xAA
	raw[95] = 0xBB
	st, err := pagedfile.OpenReaderAt(bytes.NewReader(raw), int64(len(raw)), pagedfile.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	off, found, err := FindNonZeroByte(context.Background(), st, 0, true)
	if err != nil || !found || off != 20 {
		t.Fatalf("FindNonZeroByte forward from 0 = (%d, %v, %v)", off, found, err)
	}
	off, found, err = FindNonZeroByte(context.Background(), st, 20, true)
	if err != nil || !found || off != 95 {
		t.Fatalf("FindNonZeroByte forward from 20 = (%d, %v, %v)", off, found, err)
	}
	off, found, err = FindNonZeroByte(context.Background(), st, 95, false)
	if err != nil || !found || off != 20 {
		t.Fatalf("FindNonZeroByte backward from 95 = (%d, %v, %v)", off, found, err)
	}

	pat, err := ParseHexPatternWithWildcards("AA ?? 00")
	if err != nil {
		t.Fatal(err)
	}
	matches, capped, err := ScanHexPattern(context.Background(), st, pat, 10)
	if err != nil || capped || len(matches) != 1 || matches[0].Start != 20 {
		t.Fatalf("ScanHexPattern = (%+v, capped=%v, err=%v)", matches, capped, err)
	}
}

func TestOfficialInspectorTypesAndEncodeRoundTrip(t *testing.T) {
	// ULEB128(624485) = 0xE5 0x8E 0x26
	vLeb := Inspect([]byte{0xE5, 0x8E, 0x26}, false)
	if vLeb.ULEB128 != "624485" {
		t.Fatalf("ULEB128 = %q, want 624485", vLeb.ULEB128)
	}
	// SLEB128(-123456) = 0xC0 0xBB 0x78
	vSleb := Inspect([]byte{0xC0, 0xBB, 0x78}, false)
	if vSleb.SLEB128 != "-123456" {
		t.Fatalf("SLEB128 = %q, want -123456", vSleb.SLEB128)
	}

	// float16 & bfloat16 round-trip.
	f16Bytes, err := EncodeInspectorValue(FieldFloat16, "1.5", false)
	if err != nil || Inspect(f16Bytes, false).Float16 != "1.5" {
		t.Fatalf("float16 round-trip = (%X, %q, %v)", f16Bytes, Inspect(f16Bytes, false).Float16, err)
	}
	bf16Bytes, err := EncodeInspectorValue(FieldBFloat16, "2.5", false)
	if err != nil || Inspect(bf16Bytes, false).BFloat16 != "2.5" {
		t.Fatalf("bfloat16 round-trip = (%X, %q, %v)", bf16Bytes, Inspect(bf16Bytes, false).BFloat16, err)
	}

	// GUID (16 bytes) LE vs BE.
	guidBytes := []byte{0x78, 0x56, 0x34, 0x12, 0xBC, 0x9A, 0xF0, 0xDE, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77, 0x88}
	if got := Inspect(guidBytes, false).GUID; got != "{12345678-9ABC-DEF0-1122-334455667788}" {
		t.Fatalf("GUID LE = %q", got)
	}

	// Float64 check.
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], math.Float64bits(3.5))
	if got := Inspect(buf[:], false).Float64; got != "3.5" {
		t.Fatalf("Float64 = %q, want 3.5", got)
	}
}
