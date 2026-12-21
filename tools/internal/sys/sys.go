// Package sys is the machine a tool runs on: commands, files, the clock and
// the environment. Every tool takes a System, so its tests pass a
// sysfake.Fake and the binary passes Real. It mirrors the seams the Ruby
// scripts inject (worktrees.rb's System, machine.rb's runner and readlink).
//
// The interface is meant to be complete for the six flow tools: a port adds
// an implementation, not a method. A port that finds one missing adds it
// here, to Real and to the fake, with a test, and says so in its PR.
package sys

import (
	"io/fs"
	"time"
)

// RunOpts is one command to run, without a shell.
type RunOpts struct {
	Argv    []string      // the program and its arguments
	Dir     string        // the working directory; "" is the caller's
	Env     []string      // KEY=VALUE added to the inherited environment; a later entry wins
	Stdin   []byte        // nil gives the command an empty stdin
	Timeout time.Duration // 0 waits forever, for the output too; past it the process is killed
}

// RunResult is what a command did. A command that could not start (not
// found, not executable, a missing Dir) has StartErr set, unlike one that
// started and exited non-zero.
type RunResult struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int   // -1 when it never started or did not exit by itself (a signal, the timeout)
	StartErr error // why it could not start
	TimedOut bool  // killed after RunOpts.Timeout
	Err      error // it ran, but its output may be incomplete (a timed run's grandchild held the pipes)
}

// OK is true when the command started, exited 0 and its output is whole.
func (r RunResult) OK() bool {
	return r.StartErr == nil && !r.TimedOut && r.Err == nil && r.ExitCode == 0
}

// System is everything a tool asks of the machine.
type System interface {
	Run(opts RunOpts) RunResult

	ReadFile(path string) ([]byte, error)
	ReadFileHead(path string, n int64) ([]byte, error) // at most the first n bytes
	WriteFile(path string, data []byte, perm fs.FileMode) error
	ReadDir(path string) ([]fs.DirEntry, error) // sorted by name
	Glob(pattern string) ([]string, error)      // filepath.Match patterns, sorted
	Readlink(path string) (string, error)
	Lstat(path string) (fs.FileInfo, error)
	Stat(path string) (fs.FileInfo, error) // follows symlinks, as Ruby's File.file? does
	Realpath(path string) (string, error)  // absolute, every symlink resolved; the path must exist
	Writable(path string) bool             // access(2) W_OK, as Ruby's File.writable? asks
	MkdirTemp(dir, pattern string) (string, error)
	RemoveAll(path string) error
	Getwd() (string, error)

	Getenv(key string) (value string, ok bool) // ok tells an unset variable from an empty one
	Now() time.Time                            // Real's carries a monotonic reading
	Sleep(d time.Duration)
	Pid() int
	Platform() string // runtime.GOOS: "darwin", "linux" (also "windows", where nothing runs yet)
	NumCPU() int
}
