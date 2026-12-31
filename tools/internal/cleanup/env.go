package cleanup

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/zoolutions/claude-plugins/tools/internal/machine"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// env is what a run takes from the machine; tests replace the parts.
type env struct {
	system    sys.System
	uid       int
	isAgent   func(command string) bool
	owner     func(fs.FileInfo) (int, bool)
	out, errw io.Writer
}

func newEnv(system sys.System, out, errw io.Writer) *env {
	return &env{system: system, uid: os.Getuid(), isAgent: machine.IsAgentCommand, owner: ownerOf, out: out, errw: errw}
}

func ownerOf(info fs.FileInfo) (int, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(stat.Uid), true
}

func (e *env) getenv(key string) string {
	value, _ := e.system.Getenv(key)
	return value
}

// xdg is $<key>, else HOME/<fallback>. A value that is not absolute counts as
// unset, as the XDG specification says; "" when neither is absolute.
func xdg(system sys.System, key, fallback string) string {
	if v, _ := system.Getenv(key); filepath.IsAbs(v) {
		return v
	}
	if home, _ := system.Getenv("HOME"); filepath.IsAbs(home) {
		return filepath.Clean(home) + "/" + fallback
	}
	return ""
}

// realpath is path with every link resolved, or path when that fails.
func (e *env) realpath(path string) string {
	real, err := e.system.Realpath(path)
	if err != nil {
		return path
	}
	return real
}
