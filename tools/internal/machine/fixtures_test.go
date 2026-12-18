package machine

// The fixtures of test/machine_test.rb, verbatim: a fixed macOS process
// table, the working directories lsof would give, and the clock. Each Go
// test carries the name of the Ruby test it ports.

import (
	"fmt"
	"os"
	"os/user"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	fxUID   = 501
	fxSelf  = 900
	snapFmt = "/bin/zsh -c source /Users/me/.claude/shell-snapshots/snapshot-zsh-17-abc.sh 2>/dev/null || true && " +
		"setopt NO_EXTENDED_GLOB 2>/dev/null || true && eval '%s' < /dev/null && pwd -P >| /tmp/claude-1-cwd"
	scratch   = "/private/tmp/claude-501/-Users-me-repo/abc/scratchpad"
	worktree3 = "/Users/me/repo/.claude/worktrees/follow-3"
	goneDir   = "/Users/me/repo/.claude/worktrees/removed"
)

func snap(cmd string) string { return fmt.Sprintf(snapFmt, cmd) }

// pid ppid pgid uid etime tdev command — `ps -axww -o pid=,ppid=,pgid=,uid=,etime=,tdev=,command=` on macOS.
var fxPS = strings.Join([]string{
	"1     0     1     0 12-00:58:29   ?? /sbin/launchd",
	"100   1   100   501 05-00:00:00   ?? /System/Library/CoreServices/Finder.app/Contents/MacOS/Finder",
	"101   1    50   501 05-00:00:00   ?? ruby busy_loop.rb",
	"60    1    50   501 05-00:00:00   ?? ruby unrelated_daemon.rb",
	"102   1   102   501       30:00   ?? ruby young.rb",
	"103   1   103   501    03:00:00   ?? puma 6.4 (tcp://0.0.0.0:3000)",
	"104   1   104   502 05-00:00:00   ?? ruby someone_elses.rb",
	"105   1   105   501    02:00:00   ?? node node_modules/.bin/vite",
	"106   1   106   501 05-00:00:00   ?? /opt/homebrew/bin/tmux new -s work",
	"200  46   200   501 01-00:00:00   ?? " + snap("until gh pr checks 5 | grep -q pass; do sleep 15; done"),
	"201 200   200   501       00:05   ?? sleep 15",
	"202  46   202   501 01-00:00:00   ?? " + snap("bundle exec rspec spec/models"),
	"203  46   203   501    02:00:00   ?? " + snap("while true; do sleep 60; done"),
	"204 403   204   501 01-00:00:00   ?? " + snap("until curl -sf localhost:3000/up; do sleep 30; done"),
	"300 202   202   501 01-00:00:00   ?? ruby bin/rspec spec/models",
	"400   1   400   501 02-00:00:00   ?? /Users/me/.local/bin/claude -p summarize",
	"410   1   410   501 02-00:00:00   ?? /Applications/Claude.app/Contents/MacOS/Claude",
	"401 410   401   501 02-00:00:00   ?? /Users/me/Library/Application Support/Claude/claude-code/2.1.0/claude --output-format stream-json",
	"402 700   402   501 03-00:00:00 16/3 /Users/me/.local/bin/claude --resume",
	"403 700   403   501 01-00:00:00 16/4 /Users/me/.local/bin/claude",
	"500 403   500   501    00:10:00   ?? /Users/me/.cache/ms-playwright/chromium_headless_shell-1/chrome-headless-shell --headless",
	"405 700   405   501    03:00:00 16/5 tail -f log/rspec.log",
	"406 600   406   501    03:00:00   ?? /Users/me/.local/bin/claude -p fix the rspec failures",
	"501   1   501   502    00:10:00   ?? python -m pytest",
	"600   1   600   501 03-00:00:00   ?? /Applications/Ghostty.app/Contents/MacOS/ghostty",
	"700 600   700   501 03-00:00:00 16/2 -/opt/homebrew/bin/fish",
	"800 700   800   501 03-00:00:00 16/2 /Users/me/.local/bin/claude --dangerously-skip-permissions",
	"899 800   899   501    07:00:00   ?? " + snap("until false; do sleep 15; done"),
	"900 899   899   501       00:01   ?? ruby machine.rb report",
}, "\n") + "\n"

var fxCwds = map[int]string{
	100: scratch, 101: scratch, 60: "/", 102: scratch, 103: "/Users/me/app", 104: scratch,
	105: worktree3, 106: worktree3, 300: goneDir, 405: goneDir, 406: goneDir, 400: "/Users/me/app", 500: "/Users/me/app", 501: scratch,
}

var fxNow = time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)

func fxRows(text string) []Row { return parsePS(text) }

func fxTmpRoots() []string { return tmpRoots("", "/tmp") }

func notGone(path string) bool { return path != goneDir }

func fxClassifier(older *int64, text string) *Classifier {
	return NewClassifier(fxRows(text), fxUID, fxSelf, older, notGone, fxTmpRoots)
}

func pick(m map[int]string, pids []int) map[int]string {
	out := map[int]string{}
	for _, p := range pids {
		if v, ok := m[p]; ok {
			out[p] = v
		}
	}
	return out
}

func fxFindings(older *int64, text string) []Finding {
	c := fxClassifier(older, text)
	return c.Findings(pick(fxCwds, c.CwdPids()))
}

func zero() *int64 { z := int64(0); return &z }

type pidClass struct {
	pid   int
	class string
}

func classesOf(found []Finding) []pidClass {
	out := make([]pidClass, len(found))
	for i, f := range found {
		out[i] = pidClass{f.Row.PID, f.Class}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].pid != out[j].pid {
			return out[i].pid < out[j].pid
		}
		return out[i].class < out[j].class
	})
	return out
}

func pidsOf(found []Finding) []int {
	out := make([]int, len(found))
	for i, f := range found {
		out[i] = f.Row.PID
	}
	return out
}

func hasPid(pids []int, pid int) bool {
	for _, p := range pids {
		if p == pid {
			return true
		}
	}
	return false
}

func hasPair(list []pidClass, pid int, class string) bool {
	for _, p := range list {
		if p.pid == pid && p.class == class {
			return true
		}
	}
	return false
}

// fakeSignals records what it sends; Alive answers from the survivors.
type fakeSignals struct {
	sent      [][2]any
	survivors map[int]bool
	killErr   error
}

func newFakeSignals(survivors ...int) *fakeSignals {
	s := &fakeSignals{survivors: map[int]bool{}}
	for _, p := range survivors {
		s.survivors[p] = true
	}
	return s
}

func (s *fakeSignals) Kill(signal string, target int) error {
	if s.killErr != nil {
		return s.killErr
	}
	s.sent = append(s.sent, [2]any{signal, target})
	return nil
}

func (s *fakeSignals) Alive(target int) (bool, error) { return s.survivors[target], nil }

// fakeTable is the CLI's table: fixed rows, the cwds asked for.
type fakeTable struct {
	rows []Row
	cwds map[int]string
}

func (t fakeTable) Rows() []Row                    { return t.rows }
func (t fakeTable) Cwds(pids []int) map[int]string { return pick(t.cwds, pids) }

// recorder is a runner that records each call and answers "" (ok).
type recorder struct{ calls [][]string }

func (r *recorder) run(argv ...string) (string, bool) {
	r.calls = append(r.calls, append([]string(nil), argv...))
	return "", true
}

func linesOf(s string) []string {
	if s == "" {
		return nil
	}
	return strings.SplitAfter(strings.TrimSuffix(s, "\n"), "\n")
}

func countPrefix(text, prefix string) int {
	n := 0
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

func assertEqual(t *testing.T, want, got any) {
	t.Helper()
	if fmt.Sprintf("%#v", want) != fmt.Sprintf("%#v", got) {
		t.Errorf("want %#v\n got %#v", want, got)
	}
}

// The home directory is $HOME when set, even empty, as Dir.home reads it;
// unset, the user's entry in the password database.
func Test_the_home_directory_is_home_or_the_password_entry(t *testing.T) {
	t.Setenv("HOME", "/somewhere")
	assertEqual(t, "/somewhere", homeDir())
	t.Setenv("HOME", "")
	assertEqual(t, "", homeDir())
	os.Unsetenv("HOME")
	u, err := user.Current()
	if err != nil {
		t.Skipf("no password entry for this uid: %v", err)
	}
	assertEqual(t, u.HomeDir, homeDir())
}
