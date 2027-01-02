package osutil

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var (
	ErrNotRegularFile = errors.New("not a regular file")
	ErrFileTooLarge   = errors.New("file exceeds size limit")
)

// ReadRegularFileLimited verifies via Stat (before Open, preventing blocking on
// FIFOs or device nodes) and via f.Stat + io.LimitReader that path is a regular
// file no larger than maxBytes, then returns its contents.
func ReadRegularFileLimited(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), ErrNotRegularFile)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%s: %w (%d bytes)", filepath.Base(path), ErrFileTooLarge, maxBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), ErrNotRegularFile)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%s: %w (%d bytes)", filepath.Base(path), ErrFileTooLarge, maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s: %w (%d bytes)", filepath.Base(path), ErrFileTooLarge, maxBytes)
	}
	return data, nil
}
