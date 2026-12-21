package snapshot

import (
	"errors"
	"io/fs"
	"os"

	"github.com/zoolutions/claude-plugins/tools/internal/rigor"
	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// mktmpdir is Dir.mktmpdir("flow-snapshot"): a new directory in the first
// of TMPDIR, TMP, TEMP, the system's temporary directory, /tmp and "."
// (each expanded) that is a directory, writable, and not world-writable
// unless sticky, as Dir.tmpdir picks it. A candidate where the directory
// cannot be made for lack of permission is one that is not writable.
func mktmpdir(system sys.System) (string, error) {
	var candidates []string
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		if dir, _ := system.Getenv(name); dir != "" {
			candidates = append(candidates, dir)
		}
	}
	candidates = append(candidates, systmpdir(system), "/tmp", ".")
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		cwd := ""
		if dir[0] != '/' && dir[0] != '~' {
			var err error
			if cwd, err = rigor.Getwd(system); err != nil {
				return "", &crash{err.Error()}
			}
		}
		dir, err := rubyish.ExpandPath(dir, "", cwd, system.Getenv)
		if err != nil {
			return "", &crash{err.Error()}
		}
		info, err := system.Stat(dir)
		if err != nil || !info.IsDir() || info.Mode()&0o002 != 0 && info.Mode()&fs.ModeSticky == 0 {
			continue
		}
		made, err := system.MkdirTemp(dir, "flow-snapshot")
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, os.ErrPermission) || isReadOnly(err) {
			continue
		}
		if err != nil {
			return "", &crash{err.Error()}
		}
		return made, nil
	}
	return "", &crash{"could not find a temporary directory"}
}

// systmpdir is Etc.systmpdir: the per-user temporary directory confstr
// names on macOS, /tmp elsewhere.
func systmpdir(system sys.System) string {
	if system.Platform() != "darwin" {
		return "/tmp"
	}
	res := system.Run(sys.RunOpts{Argv: []string{"/usr/bin/getconf", "DARWIN_USER_TEMP_DIR"}})
	if !res.OK() {
		return ""
	}
	return rubyish.Chomp(string(res.Stdout))
}
