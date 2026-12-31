package textfile

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

func withSystemFallback(t *testing.T, sys Encoding, appLocale string) {
	t.Helper()
	prevSys := detectSystemEncoding
	prevLocale := detectAppLocale
	detectSystemEncoding = func() Encoding { return sys }
	detectAppLocale = func() string { return appLocale }
	t.Cleanup(func() {
		detectSystemEncoding = prevSys
		detectAppLocale = prevLocale
	})
}

func mustEncode(t *testing.T, text string, enc Encoding) string {
	t.Helper()
	var sb strings.Builder
	if err := encode(&sb, strings.NewReader(text), enc); err != nil {
		t.Fatalf("encode %s: %v", enc, err)
	}
	return sb.String()
}

func TestAutoDetectChardetAcrossLocales(t *testing.T) {
	// Disable all system/app locale hints so detection relies purely on chardet
	// plus strict full-file decode verification.
	withSystemFallback(t, "", "")

	gbkText := "这是一份使用系统记事本以ANSI格式保存的简体中文测试文档。\r\n第二行包含常见汉字与标点符号，用来验证自动编码识别是否准确。\r\n"
	gb18030Text := gbkText + "扩展字符与表情符号：😀🚀🎉\r\n"
	big5Text := "這是一份使用繁體中文大五碼編碼保存的測試文件，包含台灣與香港常見用字與標點符號。\r\n用來確認跨語系自動偵測能夠正確辨識編碼。\r\n"
	win1252Text := "Les élèves ont étudié à l'école française avec du café et de la crème brûlée, coût total : 20 €.\r\nÀ bientôt pour la réunion d'été.\r\n"

	for _, tc := range []struct {
		name string
		enc  Encoding
		text string
	}{
		{"GBK", GBK, gbkText},
		{"GB18030", GB18030, gb18030Text},
		{"Big5", Big5, big5Text},
		{"Windows1252", Windows1252, win1252Text},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := mustEncode(t, tc.text, tc.enc)
			path := sample(t, raw)
			got, f, err := Open(path)
			if err != nil {
				t.Fatalf("Open(%s) failed: %v", tc.name, err)
			}
			if f.Encoding() != tc.enc {
				t.Fatalf("detected encoding = %s, want %s", f.Encoding(), tc.enc)
			}
			if got != tc.text {
				t.Fatalf("decoded text mismatch: got %q, want %q", got, tc.text)
			}
			if !SameDigest(path, f.Fingerprint()) {
				t.Fatal("fingerprint did not match file on disk")
			}
		})
	}
}

func TestAutoDetectShortTextPlatformFallback(t *testing.T) {
	shortGBK := mustEncode(t, "中文\r\n", GBK)
	shortGB18030 := mustEncode(t, "中:😀\n", GB18030)
	shortBig5 := mustEncode(t, "中文\n", Big5)
	shortWin1252 := mustEncode(t, "café €", Windows1252)

	t.Run("SimplifiedChineseSystem", func(t *testing.T) {
		withSystemFallback(t, GBK, "")

		for _, text := range []string{
			"中文\r\n",
			"测试",
			"你好",
			"记事本保存为ANSI",
			"Hello world, this is a test file.\r\n你好\r\n",
			"// TODO: 修复这个bug\r\nserver=localhost\r\nport=8080\r\n",
		} {
			raw := mustEncode(t, text, GBK)
			got, f, err := Open(sample(t, raw))
			if err != nil || f.Encoding() != GBK || got != text {
				t.Fatalf("short/mixed GBK %q = (%q, %v, %v)", text, got, f, err)
			}
		}
		got, f, err := Open(sample(t, shortGB18030))
		if err != nil || f.Encoding() != GB18030 || got != "中:😀\n" {
			t.Fatalf("short GB18030 = (%q, %v, %v)", got, f, err)
		}
	})

	t.Run("TraditionalChineseSystem", func(t *testing.T) {
		withSystemFallback(t, Big5, "")

		got, f, err := Open(sample(t, shortBig5))
		if err != nil || f.Encoding() != Big5 || got != "中文\n" {
			t.Fatalf("short Big5 = (%q, %v, %v)", got, f, err)
		}
	})

	t.Run("WesternSystemDoesNotMangleShortCJK", func(t *testing.T) {
		withSystemFallback(t, Windows1252, "en")

		for _, text := range []string{"café €", "mot «é»", "note “À”", "¡Órale!", "créé"} {
			raw := mustEncode(t, text, Windows1252)
			got, f, err := Open(sample(t, raw))
			if err != nil || f.Encoding() != Windows1252 || got != text {
				t.Fatalf("short Windows-1252 %q = (%q, %v, %v)", text, got, f, err)
			}
		}
		// Short GBK bytes (including fullwidth punctuation like ，。！) must NOT
		// be silently opened as mojibake Windows-1252 ("ÖÐÎÄ", "£¬", "¡£").
		for _, gbkText := range []string{"中文\r\n", "Hello，world！", "Hello。world"} {
			raw := mustEncode(t, gbkText, GBK)
			if text, f, err := Open(sample(t, raw)); !errors.Is(err, ErrEncoding) {
				t.Fatalf("short GBK %q on Western system: got (%q, %v, %v), want ErrEncoding", gbkText, text, f, err)
			}
		}
	})

	t.Run("WesternSystemWithChineseAppLocale", func(t *testing.T) {
		withSystemFallback(t, Windows1252, "zh-Hans")

		got, f, err := Open(sample(t, shortWin1252))
		if err != nil || f.Encoding() != Windows1252 || got != "café €" {
			t.Fatalf("short Windows-1252 = (%q, %v, %v)", got, f, err)
		}
		got, f, err = Open(sample(t, shortGBK))
		if err != nil || f.Encoding() != GBK || got != "中文\r\n" {
			t.Fatalf("short GBK with zh-Hans app locale = (%q, %v, %v)", got, f, err)
		}
	})

	t.Run("NoLocaleHintAsksUser", func(t *testing.T) {
		withSystemFallback(t, "", "")

		if _, _, err := Open(sample(t, shortGBK)); !errors.Is(err, ErrEncoding) {
			t.Fatalf("short GBK without locale hint: got %v, want ErrEncoding", err)
		}
	})
}

func TestAutoDetectRejectsUnsupportedAndUndecodable(t *testing.T) {
	sjisBytes, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte("これは日本語のシフトJISで保存されたテキストファイルです。文字コードの自動判別をテストします。\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	win1251Bytes, err := charmap.Windows1251.NewEncoder().Bytes([]byte("Это тестовый файл на русском языке в кодировке Windows-1251 для проверки определения кодировки.\r\n"))
	if err != nil {
		t.Fatal(err)
	}

	for _, sys := range []Encoding{"", GBK, Big5, Windows1252} {
		t.Run("sys="+string(sys), func(t *testing.T) {
			withSystemFallback(t, sys, "")

			if _, f, err := Open(sample(t, string(sjisBytes))); !errors.Is(err, ErrEncoding) {
				t.Fatalf("Shift_JIS accepted as %v (err=%v)", f, err)
			}
			if _, f, err := Open(sample(t, string(win1251Bytes))); !errors.Is(err, ErrEncoding) {
				t.Fatalf("Windows-1251 accepted as %v (err=%v)", f, err)
			}
			for _, bad := range []string{"\x81", "\x81\x20", "\x81\x8d\x8f"} {
				if _, f, err := Open(sample(t, bad)); !errors.Is(err, ErrEncoding) {
					t.Fatalf("invalid bytes %x accepted as %v (err=%v)", bad, f, err)
				}
			}
		})
	}
}

func TestAutoDetectLargeFilesAndLateNonASCII(t *testing.T) {
	withSystemFallback(t, "", "")

	// Case 1: >64 KiB pure ASCII prefix followed by GBK text (chunkIndex > 0 rewind).
	asciiPrefix := strings.Repeat("// ascii header line\n", streamChunkSize/21+100)
	gbkTail := "前面全部是英文注释，超过六十四千字节之后才出现简体中文内容，用来验证跨分块回卷和采样自动识别。\n"
	lateRaw, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(asciiPrefix + gbkTail))
	if err != nil {
		t.Fatal(err)
	}
	latePath := sample(t, string(lateRaw))
	got, f, err := Open(latePath)
	if err != nil || f.Encoding() != GBK || got != asciiPrefix+gbkTail {
		t.Fatalf("late GBK open: enc=%v err=%v len=%d", f, err, len(got))
	}
	if !SameDigest(latePath, f.Fingerprint()) {
		t.Fatal("late GBK fingerprint mismatch")
	}

	// Case 2: >1 MiB GBK file (asyncChunkHasher + chunkIndex == 0 continuation).
	bigGBKText := strings.Repeat("这是一段用于大文件异步哈希与自动编码检测验证的简体中文文本。\n", (asyncDigestMinBytes/60)+200)
	bigRaw, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(bigGBKText))
	if err != nil {
		t.Fatal(err)
	}
	if len(bigRaw) < asyncDigestMinBytes {
		t.Fatalf("expected >= %d bytes, got %d", asyncDigestMinBytes, len(bigRaw))
	}
	bigPath := sample(t, string(bigRaw))
	got, f, err = Open(bigPath)
	if err != nil || f.Encoding() != GBK || got != bigGBKText {
		t.Fatalf("large GBK open: enc=%v err=%v len=%d", f, err, len(got))
	}
	if !SameDigest(bigPath, f.Fingerprint()) {
		t.Fatal("large GBK async fingerprint mismatch")
	}

	// Case 3: >64 KiB Big5 text with embedded NUL in later chunk must be rejected as binary.
	big5Chunk, err := traditionalchinese.Big5.NewEncoder().Bytes([]byte(strings.Repeat("繁體中文測試內容。\n", 4000)))
	if err != nil {
		t.Fatal(err)
	}
	big5Chunk = append(big5Chunk, 0)
	if _, _, err := Open(sample(t, string(big5Chunk))); !errors.Is(err, ErrBinary) {
		t.Fatalf("legacy file with later NUL: got %v, want ErrBinary", err)
	}
}

func TestExplicitUTF8PreferenceNeverGuesses(t *testing.T) {
	withSystemFallback(t, GBK, "zh-Hans")

	raw := mustEncode(t, "这是一份简体中文测试文件，显式指定UTF-8时不应自动猜测。\r\n", GBK)
	if _, _, err := OpenPreferred(sample(t, raw), "", UTF8); !errors.Is(err, ErrEncoding) {
		t.Fatalf("OpenPreferred(..., \"\", UTF8) = %v, want ErrEncoding", err)
	}
}

func TestLocaleMappings(t *testing.T) {
	for _, tc := range []struct {
		cp   uint32
		want Encoding
	}{
		{936, GBK},
		{54936, GB18030},
		{950, Big5},
		{1252, Windows1252},
		{65001, ""},
		{932, ""},
		{1251, ""},
		{0, ""},
	} {
		if got := encodingForWindowsCodePage(tc.cp); got != tc.want {
			t.Errorf("codepage %d = %q, want %q", tc.cp, got, tc.want)
		}
	}

	for _, tc := range []struct {
		langID uint16
		want   Encoding
	}{
		{0x0804, GBK},         // zh-CN
		{0x1004, GBK},         // zh-SG
		{0x7804, GBK},         // zh-Hans (neutral)
		{0x0404, Big5},        // zh-TW
		{0x0C04, Big5},        // zh-HK
		{0x1404, Big5},        // zh-MO
		{0x7C04, Big5},        // zh-Hant (neutral)
		{0x0409, Windows1252}, // en-US
		{0x0407, Windows1252}, // de-DE
		{0x040C, Windows1252}, // fr-FR
		{0x0411, ""},          // ja-JP
		{0x0419, ""},          // ru-RU
		{0, ""},
	} {
		if got := encodingForWindowsLangID(tc.langID); got != tc.want {
			t.Errorf("langID 0x%04x = %q, want %q", tc.langID, got, tc.want)
		}
	}

	for _, tc := range []struct {
		tag  string
		want Encoding
	}{
		{"zh_CN.UTF-8", GBK},
		{"zh_CN.GB18030", GB18030},
		{"zh_CN.GBK", GBK},
		{"zh_CN.gb2312", GBK},
		{"zh_Hans_CN", GBK},
		{"zh-Hans", GBK},
		{"zh", GBK},
		{"zh_TW.UTF-8", Big5},
		{"zh_HK.Big5", Big5},
		{"zh_Hant_TW", Big5},
		{"zh-Hant", Big5},
		{"en_US.UTF-8", Windows1252},
		{"de_DE.ISO-8859-1@euro", Windows1252},
		{"fr_FR.UTF-8", Windows1252},
		{"ja_JP.UTF-8", ""},
		{"ja_JP.EUC-JP", ""},
		{"ru_RU.UTF-8", ""},
		{"C", ""},
		{"C.UTF-8", ""},
		{"POSIX", ""},
		{"", ""},
	} {
		if got := encodingForLocaleTag(tc.tag); got != tc.want {
			t.Errorf("locale %q = %q, want %q", tc.tag, got, tc.want)
		}
	}

	t.Setenv("LC_ALL", "zh_CN.UTF-8")
	t.Setenv("LC_CTYPE", "en_US.UTF-8")
	t.Setenv("LANG", "en_US.UTF-8")
	t.Setenv("LANGUAGE", "")
	if got, set := envLocaleEncoding(); !set || got != GBK {
		t.Fatalf("envLocaleEncoding(LC_ALL=zh_CN.UTF-8) = (%q, %v)", got, set)
	}

	t.Setenv("LC_ALL", "C")
	if got, set := envLocaleEncoding(); !set || got != "" {
		t.Fatalf("envLocaleEncoding(LC_ALL=C) = (%q, %v)", got, set)
	}

	t.Setenv("LC_ALL", "")
	t.Setenv("LC_CTYPE", "UTF-8")
	t.Setenv("LANG", "zh_CN.UTF-8")
	t.Setenv("LANGUAGE", "")
	if got, set := envLocaleEncoding(); !set || got != GBK {
		t.Fatalf("envLocaleEncoding(LC_CTYPE=UTF-8, LANG=zh_CN.UTF-8) = (%q, %v)", got, set)
	}

	t.Setenv("LANG", "")
	if got, set := envLocaleEncoding(); set || got != "" {
		t.Fatalf("envLocaleEncoding(LC_CTYPE=UTF-8 only) = (%q, %v), want (\"\", false)", got, set)
	}

	t.Setenv("LC_CTYPE", "")
	t.Setenv("LANGUAGE", "zh_TW:en_US")
	if got, set := envLocaleEncoding(); !set || got != Big5 {
		t.Fatalf("envLocaleEncoding(LANGUAGE=zh_TW:en_US) = (%q, %v)", got, set)
	}
}
