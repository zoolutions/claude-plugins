package cleanup

import (
	"io/fs"
	"syscall"
	"testing"
)

type flagged struct {
	fs.FileInfo
	flags uint32
}

func (f flagged) Sys() any { return &syscall.Stat_t{Flags: f.flags} }

// Root's flags too, which no test can set.
func TestFlagsThatStopADeletion(t *testing.T) {
	for flags, want := range map[uint32]bool{
		0x2: true, 0x4: true, 0x20000: true, 0x40000: true, 0x80000: true, 0x100000: true, // uchg uappnd schg sappnd restricted sunlnk
		0: false, 0x1: false, 0x20: false, 0x8000: false, // nodump, compressed, hidden
	} {
		if got := pinned(flagged{flags: flags}); got != want {
			t.Errorf("%#x: %v", flags, got)
		}
	}
}
