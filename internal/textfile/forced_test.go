package textfile

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestOpenForcedBinary(t *testing.T) {
	path := sample(t, "PNG\x00\xff\xfehello\x00world")
	text, f, err := OpenForced(path, "")
	if err != nil {
		t.Fatalf("OpenForced failed: %v", err)
	}
	if f == nil || f.Encoding() != UTF8 {
		t.Fatalf("unexpected file metadata: %+v", f)
	}
	if !utf8.ValidString(text) {
		t.Fatalf("forced text must be valid UTF-8: %q", text)
	}
	if strings.ContainsRune(text, 0) {
		t.Fatalf("forced text must not contain NUL bytes: %q", text)
	}
	if !strings.HasPrefix(text, "PNG") || !strings.Contains(text, "hello") || !strings.Contains(text, "world") {
		t.Fatalf("forced text lost readable segments: %q", text)
	}
	if !strings.ContainsRune(text, utf8.RuneError) {
		t.Fatalf("expected U+FFFD replacement runes in %q", text)
	}
}
