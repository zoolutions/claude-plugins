package cleanup

// Real git in a temporary folder, with gh, lsof, ps and the clock answered
// by the test. Every run has a --root inside that folder, and HOME and
// XDG_* point there too.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

type world struct {
	sys.Real
	t                     *testing.T
	base, code, app, home string

	mu     sync.Mutex
	uid    int
	clock  func() time.Time
	prs    []map[string]any
	rows   []string       // extra ps lines
	cwds   map[int]string // extra lsof working directories
	argvs  [][]string
	before func(argv []string)                       // runs before the command
	after  func(argv []string)                       // runs after it
	answer func(argv []string) (sys.RunResult, bool) // replaces it
}

func newWorld(t *testing.T) *world {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, base: base, code: base + "/code", home: base + "/home", uid: os.Getuid(), cwds: map[int]string{}}
	w.app = w.code + "/acme/app"
	for key, value := range map[string]string{"HOME": w.home, "XDG_CONFIG_HOME": base + "/config", "XDG_STATE_HOME": base + "/state",
		"XDG_CACHE_HOME": base + "/cache", "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": "/dev/null",
		"GIT_AUTHOR_NAME": "A", "GIT_AUTHOR_EMAIL": "a@example.com", "GIT_COMMITTER_NAME": "A", "GIT_COMMITTER_EMAIL": "a@example.com"} {
		t.Setenv(key, value)
	}
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE"} {
		if old, ok := os.LookupEnv(name); ok {
			os.Unsetenv(name)
			t.Cleanup(func() { os.Setenv(name, old) })
		}
	}
	w.mkdir(w.home)
	w.mkdir(w.app)
	w.git(w.app, "init", "-q", "-b", "main")
	w.write(w.app+"/.gitignore", ".env*\ntmp/\nbuild/\nnode_modules/\n.claude/\n*.log\n")
	w.write(w.app+"/README", "app\n")
	w.commit(w.app, "start")
	w.git(w.app, "update-ref", "refs/remotes/origin/main", "HEAD")
	w.git(w.app, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	t.Cleanup(w.neverForces)
	return w
}

func (w *world) mkdir(dir string) {
	w.t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) write(path, text string) {
	w.t.Helper()
	w.mkdir(filepath.Dir(path))
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) git(dir string, args ...string) string {
	w.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		w.t.Errorf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w *world) commit(dir, message string) string {
	w.t.Helper()
	w.git(dir, "add", "-A")
	w.git(dir, "commit", "-q", "--allow-empty", "-m", message)
	return w.git(dir, "rev-parse", "HEAD")
}

// worktree adds .claude/worktrees/<name> on branch <name>, one commit ahead.
func (w *world) worktree(name string) string {
	w.t.Helper()
	path := w.app + "/.claude/worktrees/" + name
	w.git(w.app, "worktree", "add", "-q", "-b", name, path)
	w.write(path+"/"+name+".txt", name+"\n")
	w.commit(path, name)
	return path
}

// pr records a PR for the branch at the worktree's HEAD.
func (w *world) pr(path, state string) {
	w.t.Helper()
	w.prs = append(w.prs, map[string]any{"number": 12 + len(w.prs), "state": state,
		"headRefName": w.git(path, "rev-parse", "--abbrev-ref", "HEAD"), "headRefOid": w.git(path, "rev-parse", "HEAD"), "baseRefName": "main"})
}

// merged is a worktree every condition of `safe` holds for.
func (w *world) merged(name string) string {
	w.t.Helper()
	path := w.worktree(name)
	w.pr(path, "MERGED")
	return path
}

// Now is days ahead, so nothing just made is fresh, unless a test sets the
// clock.
func (w *world) Now() time.Time {
	if w.clock != nil {
		return w.clock()
	}
	return time.Now().Add(10 * 24 * time.Hour)
}
func (w *world) Platform() string       { return "darwin" }
func (w *world) Getwd() (string, error) { return w.base, nil }

func (w *world) Run(opts sys.RunOpts) sys.RunResult {
	argv := opts.Argv
	w.mu.Lock()
	w.argvs = append(w.argvs, append([]string(nil), argv...))
	before, after, answer := w.before, w.after, w.answer
	w.mu.Unlock()
	if before != nil {
		before(argv)
	}
	var result sys.RunResult
	replaced := false
	if answer != nil {
		result, replaced = answer(argv)
	}
	if !replaced {
		switch argv[0] {
		case "git", "du":
			result = w.Real.Run(opts)
		case "gh":
			result = w.gh(argv)
		case "ps":
			result = okResult(w.ps())
		case "lsof":
			result = okResult(w.lsof())
		default:
			w.t.Errorf("a command the test does not stub: %q", argv)
			result = sys.RunResult{ExitCode: 1}
		}
	}
	if after != nil {
		after(argv)
	}
	return result
}

func (w *world) gh(argv []string) sys.RunResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	line := strings.Join(argv, " ")
	found := []map[string]any{}
	switch {
	case line == "gh pr list --state all --limit 1000 --json number,state,headRefName,headRefOid":
		found = append(found, w.prs...)
	case len(argv) == 9 && line == "gh pr list --head "+argv[4]+" --state all --json number,state,headRefOid,baseRefName":
		for _, pr := range w.prs {
			if pr["headRefName"] == argv[4] {
				found = append(found, pr)
			}
		}
	default:
		w.t.Errorf("an unexpected gh: %q", line)
	}
	body, _ := json.Marshal(found)
	return okResult(string(body))
}

func (w *world) ps() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	lines := []string{"1 0 1 0 01:00 ?? /sbin/launchd", fmt.Sprintf("%d 1 %d %d 00:01 ?? machine-tools", os.Getpid(), os.Getpid(), os.Getuid())}
	return strings.Join(append(lines, w.rows...), "\n") + "\n"
}

func (w *world) lsof() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := fmt.Sprintf("p%d\nfcwd\nn%s\n", os.Getpid(), w.base)
	for pid, cwd := range w.cwds {
		out += fmt.Sprintf("p%d\nfcwd\nn%s\n", pid, cwd)
	}
	return out
}

// run is one invocation, always against the world's own root.
func (w *world) run(args ...string) (int, string, string) {
	var out, errw bytes.Buffer
	e := newEnv(w, &out, &errw)
	e.uid, e.isAgent = w.uid, func(command string) bool { return command == "agent" }
	code := e.run(append(args, "--root", w.code))
	return code, out.String(), errw.String()
}

func (w *world) items() map[string]map[string]any {
	w.t.Helper()
	_, out, _ := w.run("--json")
	var list []map[string]any
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		w.t.Fatalf("%v in %q", err, out)
	}
	byPath := map[string]map[string]any{}
	for _, it := range list {
		byPath[it["path"].(string)] = it
	}
	return byPath
}

// is checks one entry's class and that its reasons hold the text.
func (w *world) is(path, class, reason string) map[string]any {
	w.t.Helper()
	it := w.items()[path]
	if it == nil {
		w.t.Fatalf("no entry for %s", path)
	}
	why := fmt.Sprint(it["reasons"])
	if it["class"] != class || !strings.Contains(why, reason) {
		w.t.Errorf("%s is %v %s, want %s %q", path, it["class"], why, class, reason)
	}
	return it
}

func (w *world) token(path string) string {
	w.t.Helper()
	token, _ := w.items()[path]["token"].(string)
	if token == "" {
		w.t.Fatalf("no token for %s: %v", path, w.items()[path])
	}
	return token
}

func (w *world) exists(path string, want bool) {
	w.t.Helper()
	if _, err := os.Lstat(path); (err == nil) != want {
		w.t.Errorf("%s: exists = %v, want %v", path, err == nil, want)
	}
}

func mutates(argv []string) bool {
	line := " " + strings.Join(argv, " ") + " "
	return argv[0] == "git" && (strings.Contains(line, " worktree move ") || strings.Contains(line, " worktree remove ") ||
		strings.Contains(line, " update-ref "))
}

func (w *world) mutations() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var found []string
	for _, argv := range w.argvs {
		if mutates(argv) {
			found = append(found, strings.Join(argv, " "))
		}
	}
	sort.Strings(found)
	return found
}

// neverForces is U5, over every command every test ran through the tool.
func (w *world) neverForces() {
	for _, argv := range w.argvs {
		line := " " + strings.Join(argv, " ") + " "
		for _, banned := range []string{" --force ", " -f ", " prune ", " branch -D ", " branch -d ", " stash ", " rm "} {
			if strings.Contains(line, banned) || argv[0] == "rm" {
				w.t.Errorf("U5: ran %q", line)
			}
		}
	}
}
