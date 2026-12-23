//go:build !unix

package main

import "io/fs"

// hasHardLinks reports false because the number of names of a file is unknown.
func hasHardLinks(fs.FileInfo) bool {
	return false
}
