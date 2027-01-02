package loc

import "io/fs"

// BuiltinFS returns the embedded catalog JSON files (zh-Hans.json, en.json)
// compiled into MTE so external localization packs can compute coverage,
// perform fallback/patch merging, and restore built-in languages cleanly.
func BuiltinFS() fs.FS {
	return files
}
