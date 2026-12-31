package cleanup

import (
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

const (
	commandTimeout = time.Minute
	// removeTimeout: killing git in the middle of deleting leaves half a tree.
	removeTimeout = 10 * time.Minute
)

// guard gives every command a time limit and no terminal prompt, and
// remembers what could not be asked: a git or gh that timed out, a gh that
// failed, a clone whose worktrees could not be listed.
type guard struct {
	sys.System

	mu       sync.Mutex
	timedOut []string
	ghFailed map[string]bool // by the clone it ran in
	unlisted []string
}

func newGuard(system sys.System) *guard {
	return &guard{System: system, ghFailed: map[string]bool{}}
}

func (g *guard) Run(opts sys.RunOpts) sys.RunResult {
	if opts.Timeout == 0 {
		opts.Timeout = commandTimeout
		if slices.Contains(opts.Argv, "worktree") && (slices.Contains(opts.Argv, "move") || slices.Contains(opts.Argv, "remove")) {
			opts.Timeout = removeTimeout
		}
	}
	opts.Env = append(append([]string(nil), opts.Env...), "GIT_TERMINAL_PROMPT=0")
	result := g.System.Run(opts)

	g.mu.Lock()
	defer g.mu.Unlock()
	name := opts.Argv[0]
	if result.TimedOut || result.Err != nil {
		if name == "git" || name == "gh" {
			g.timedOut = append(g.timedOut, strings.Join(opts.Argv, " "))
		}
		// Partial output is no answer.
		result = sys.RunResult{ExitCode: 124, TimedOut: true}
	}
	if name == "gh" && !result.OK() {
		g.ghFailed[opts.Dir] = true
	}
	// The listing without -z is the last try.
	if name == "git" && len(opts.Argv) == 6 && opts.Argv[3] == "worktree" && opts.Argv[4] == "list" && !result.OK() {
		g.unlisted = append(g.unlisted, opts.Argv[2])
	}
	return result
}

func (g *guard) timeouts() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.timedOut...)
}

// notes is one line for each thing that could not be asked.
func (g *guard) notes() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var notes []string
	for repo := range g.ghFailed {
		notes = append(notes, "gh unavailable for "+visible(repo)+": nothing there is automatic")
	}
	for _, repo := range g.unlisted {
		notes = append(notes, "could not list the worktrees of "+visible(repo))
	}
	for _, command := range g.timedOut {
		notes = append(notes, "timed out: "+visible(command))
	}
	sort.Strings(notes)
	return notes
}

// git runs git in dir.
func git(s sys.System, dir string, args ...string) sys.RunResult {
	return s.Run(sys.RunOpts{Argv: append([]string{"git", "-C", dir}, args...)})
}
