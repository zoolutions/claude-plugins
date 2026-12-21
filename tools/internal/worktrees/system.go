package worktrees

import (
	"bytes"
	"io/fs"
	"strings"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// Result is what a command printed (scrubbed to UTF-8) and its exit status:
// 127 when it could not start, 124 when its time ran out, 1 when a signal
// ended it.
type Result struct {
	Out    string
	Status int
}

// OK is status zero.
func (r Result) OK() bool { return r.Status == 0 }

// RunOpts is where a command runs, what it is given and how long it has.
type RunOpts struct {
	Dir     string
	Env     []string // KEY=VALUE added to the inherited environment
	Stdin   []byte
	Timeout time.Duration
}

// System is the machine as worktrees.rb's System class sees it: the seam
// the tests replace. Names keep their bytes; only command output and file
// contents are scrubbed to UTF-8.
type System interface {
	Run(argv []string, opts RunOpts) Result
	// FilesUnder is the regular files below dir (links and folders left
	// out), in Find.find's order, at most limit + 1 of them.
	FilesUnder(dir string, limit int) []string
	SameFile(left, right string) bool
	IsDir(path string) bool
	IsFile(path string) bool
	Read(path string) (string, bool)
	Mtime(path string) (time.Time, bool)
	// Realpath is File.realpath, or path itself when that fails.
	Realpath(path string) string
	Readlink(path string) (string, bool)
	IsSymlink(path string) bool
	// Children is Dir.glob("<dir>/*") with dir taken literally: every name
	// in dir that does not start with ".", joined to dir, sorted.
	Children(dir string) []string
	// Glob is Dir.glob(pattern).sort; only /proc/[0-9]* is asked.
	Glob(pattern string) []string
	Now() time.Time
	Pid() int
	// Platform is "macos" or "linux".
	Platform() string
	Getenv(key string) (string, bool)
}

// Machine is System over a sys.System: the binary's machine.
func Machine(s sys.System) System { return machine{s} }

type machine struct{ sys sys.System }

func (m machine) Run(argv []string, opts RunOpts) Result {
	r := m.sys.Run(sys.RunOpts{Argv: argv, Dir: opts.Dir, Env: opts.Env, Stdin: opts.Stdin, Timeout: opts.Timeout})
	switch {
	case r.StartErr != nil:
		return Result{"", 127}
	case opts.Timeout > 0 && (r.TimedOut || r.Err != nil):
		return Result{"", 124}
	}
	code := r.ExitCode
	if code < 0 {
		code = 1
	}
	return Result{rubyish.Scrub(r.Stdout), code}
}

// FilesUnder walks as Find.find does: the folder itself first, then each
// entry depth first in byte order, never through a link.
func (m machine) FilesUnder(dir string, limit int) []string {
	found := []string{}
	if _, err := m.sys.Stat(dir); err != nil {
		return found
	}
	paths := []string{dir}
	for len(paths) > 0 {
		path := paths[0]
		paths = paths[1:]
		info, err := m.sys.Lstat(path)
		if err != nil {
			continue
		}
		if info.Mode().IsRegular() {
			found = append(found, path)
			if len(found) > limit {
				break
			}
		}
		if !info.IsDir() {
			continue
		}
		entries, err := m.sys.ReadDir(path)
		if err != nil {
			continue
		}
		kids := make([]string, 0, len(entries)+len(paths))
		for _, entry := range entries {
			kids = append(kids, rubyish.Join(path, entry.Name()))
		}
		paths = append(kids, paths...)
	}
	return found
}

func (m machine) SameFile(left, right string) bool {
	a, err := m.sys.Stat(left)
	if err != nil || !a.Mode().IsRegular() {
		return false
	}
	b, err := m.sys.Stat(right)
	if err != nil || !b.Mode().IsRegular() || a.Size() != b.Size() {
		return false
	}
	x, err := m.sys.ReadFile(left)
	if err != nil {
		return false
	}
	y, err := m.sys.ReadFile(right)
	return err == nil && bytes.Equal(x, y)
}

func (m machine) stat(path string) (fs.FileInfo, bool) {
	info, err := m.sys.Stat(path)
	return info, err == nil
}

func (m machine) IsDir(path string) bool {
	info, ok := m.stat(path)
	return ok && info.IsDir()
}

func (m machine) IsFile(path string) bool {
	info, ok := m.stat(path)
	return ok && info.Mode().IsRegular()
}

func (m machine) Read(path string) (string, bool) {
	data, err := m.sys.ReadFile(path)
	if err != nil {
		return "", false
	}
	return rubyish.Scrub(data), true
}

func (m machine) Mtime(path string) (time.Time, bool) {
	info, ok := m.stat(path)
	if !ok {
		return time.Time{}, false
	}
	return info.ModTime(), true
}

// Realpath composes the name on macOS, as Ruby does after realpath(3).
func (m machine) Realpath(path string) string {
	if path == "" || strings.IndexByte(path, 0) >= 0 {
		return path
	}
	real, err := m.sys.Realpath(path)
	if err != nil {
		return path
	}
	if m.Platform() == "macos" {
		return rubyish.NormalizeOSPath(real)
	}
	return real
}

func (m machine) Readlink(path string) (string, bool) {
	target, err := m.sys.Readlink(path)
	return target, err == nil
}

func (m machine) IsSymlink(path string) bool {
	info, err := m.sys.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

func (m machine) Children(dir string) []string {
	entries, err := m.sys.ReadDir(dir)
	if err != nil {
		return nil
	}
	var paths []string
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".") {
			paths = append(paths, rubyish.Join(dir, entry.Name()))
		}
	}
	return paths
}

func (m machine) Glob(pattern string) []string {
	paths, _ := m.sys.Glob(pattern)
	return paths
}

func (m machine) Now() time.Time { return m.sys.Now() }

func (m machine) Pid() int { return m.sys.Pid() }

func (m machine) Platform() string {
	if m.sys.Platform() == "darwin" {
		return "macos"
	}
	return "linux"
}

func (m machine) Getenv(key string) (string, bool) { return m.sys.Getenv(key) }
