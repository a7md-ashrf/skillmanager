//go:build windows

package fsx

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// writable reports whether p can be written. On Windows a reliable check is
// the read-only attribute plus an attempt to open an existing file for write;
// directories have no read-only bit in the same sense, so reachability and
// absence of the read-only attribute is the best cheap signal.
func writable(p string) bool {
	p = filepath.Clean(p)
	attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(p))
	if err != nil {
		return false
	}
	if attrs&windows.FILE_ATTRIBUTE_READONLY != 0 {
		return false
	}
	if attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return true
	}
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}
