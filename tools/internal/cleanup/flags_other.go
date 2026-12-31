//go:build !darwin

package cleanup

import (
	"io/fs"
	"syscall"
	"time"
)

// pinned knows no flag here: Linux's immutable attribute is read per open
// file, and only root can set it.
func pinned(fs.FileInfo) bool { return false }

// changed is when the file's content or metadata last changed: unlike the
// mtime, no program can set it back.
func changed(info fs.FileInfo) time.Time {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}
	}
	return time.Unix(stat.Ctim.Unix())
}
