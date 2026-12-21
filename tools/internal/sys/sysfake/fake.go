// Package sysfake is a sys.System for tests: commands answer from a script
// keyed by argv, files live in memory, the clock moves only when Sleep is
// called, and every call is recorded. It is safe for concurrent use.
package sysfake

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// ErrNotScripted is the StartErr of a command the test did not script.
var ErrNotScripted = errors.New("sysfake: command not scripted")

// Call is one recorded call: the method and its arguments as text.
type Call struct {
	Name string
	Args []string
}

// Fake is the scripted machine. Set its fields before the code under test
// runs; read Calls and Runs after.
type Fake struct {
	mu sync.Mutex

	Commands map[string]sys.RunResult // keyed by Key(argv); fill it with Script
	Runs     []sys.RunOpts            // every Run, in order
	Calls    []Call                   // every call, in order

	Files map[string][]byte // absolute path → content; parent directories exist implicitly
	Dirs  map[string]bool   // directories with nothing in them
	Links map[string]string // absolute path → symlink target, relative to the link's directory or absolute
	// ReadOnly marks paths Writable refuses; any other path that exists is writable.
	ReadOnly map[string]bool

	Env   map[string]string
	Clock time.Time
	Cwd   string
	PID   int
	OS    string
	CPUs  int

	temps int
}

// New returns an empty Linux machine at a fixed time, in /.
func New() *Fake {
	return &Fake{
		Commands: map[string]sys.RunResult{},
		Files:    map[string][]byte{},
		Dirs:     map[string]bool{},
		Links:    map[string]string{},
		ReadOnly: map[string]bool{},
		Env:      map[string]string{},
		Clock:    time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Cwd:      "/",
		PID:      4242,
		OS:       "linux",
		CPUs:     8,
	}
}

// Key is the Commands key of argv; arguments keep their boundaries.
func Key(argv ...string) string {
	return strings.Join(argv, "\x00")
}

// Script makes Run(argv) answer result.
func (f *Fake) Script(result sys.RunResult, argv ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Commands[Key(argv...)] = result
}

func (f *Fake) record(name string, args ...string) {
	f.Calls = append(f.Calls, Call{Name: name, Args: append([]string(nil), args...)})
}

// Run answers from the script; an unscripted command never starts.
func (f *Fake) Run(opts sys.RunOpts) sys.RunResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	opts.Argv = append([]string(nil), opts.Argv...)
	opts.Env = append([]string(nil), opts.Env...)
	opts.Stdin = append([]byte(nil), opts.Stdin...)
	f.record("Run", opts.Argv...)
	f.Runs = append(f.Runs, opts)
	result, ok := f.Commands[Key(opts.Argv...)]
	if !ok {
		return sys.RunResult{ExitCode: -1, StartErr: ErrNotScripted}
	}
	return result
}

func (f *Fake) Getenv(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Getenv", key)
	value, ok := f.Env[key]
	return value, ok
}

func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Now")
	return f.Clock
}

// Sleep moves the clock forward by d and returns at once; like time.Sleep,
// a d of zero or less does nothing.
func (f *Fake) Sleep(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Sleep", d.String())
	if d > 0 {
		f.Clock = f.Clock.Add(d)
	}
}

func (f *Fake) Getwd() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Getwd")
	return f.Cwd, nil
}

func (f *Fake) Pid() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Pid")
	return f.PID
}

func (f *Fake) Platform() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Platform")
	return f.OS
}

func (f *Fake) NumCPU() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("NumCPU")
	return f.CPUs
}
