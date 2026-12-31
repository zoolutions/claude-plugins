package cleanup

import (
	"io/fs"
	"syscall"
	"time"
)

// unremovable is UF_IMMUTABLE, UF_APPEND, SF_IMMUTABLE, SF_APPEND,
// SF_RESTRICTED and SF_NOUNLINK. macOS has no UF_NOUNLINK.
const unremovable = 0x2 | 0x4 | 0x20000 | 0x40000 | 0x80000 | 0x100000

// pinned is a file nothing can delete until its flag is cleared: git would
// stop halfway and drop its record of the worktree anyway.
func pinned(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Flags&unremovable != 0
}

// changed is when the file's content or metadata last changed: unlike the
// mtime, no program can set it back.
func changed(info fs.FileInfo) time.Time {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}
	}
	return time.Unix(stat.Ctimespec.Unix())
}
