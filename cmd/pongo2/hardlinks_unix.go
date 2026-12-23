//go:build unix

package main

import (
	"io/fs"
	"syscall"
)

// hasHardLinks reports whether the file has more than one name.
func hasHardLinks(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Nlink > 1
}
