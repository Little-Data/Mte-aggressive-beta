//go:build !windows && (!darwin || ios)

package textfile

func systemEncoding() Encoding {
	enc, _ := envLocaleEncoding()
	return enc
}
