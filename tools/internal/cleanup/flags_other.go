//go:build !darwin

package cleanup

import "io/fs"

// pinned knows no flag here: Linux's immutable attribute is read per open
// file, and only root can set it.
func pinned(fs.FileInfo) bool { return false }
