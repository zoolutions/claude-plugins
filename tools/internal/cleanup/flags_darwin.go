package cleanup

import (
	"io/fs"
	"syscall"
)

// unremovable is UF_IMMUTABLE, UF_APPEND, SF_IMMUTABLE and SF_APPEND.
const unremovable = 0x2 | 0x4 | 0x20000 | 0x40000

// pinned is a file nothing can delete until its flag is cleared: git would
// stop halfway and drop its record of the worktree anyway.
func pinned(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Flags&unremovable != 0
}
