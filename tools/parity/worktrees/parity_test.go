//go:build parity

// Package worktrees runs plugins/flow/skills/worktrees/worktrees.rb and
// `flow-tools worktrees` on the same repositories with the same arguments
// and compares stdout and the exit code byte for byte.
//
//	cd tools && go test -tags parity ./parity/worktrees -v -count=1
//
// The tool is read-only, so both sides read one fixture: a root of clones,
// one with a worktree in every state. gh and (on macOS) lsof are stubs on
// PATH that print canned answers; lsof prints its parent, the tool, first,
// or every removable worktree would turn unknown. du is the real one. Every
// time the report shows is fixed: commit dates in the past, each
// worktree's .git file older than an hour, and its index in the future, so
// the idle time clamps to 0 on both sides. FLOW_TOOLS_LAUNCHER is set to one
// value for both, so nothing is normalised.
package worktrees

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var dates = []string{"GIT_AUTHOR_DATE=2026-01-02T03:04:05Z", "GIT_COMMITTER_DATE=2026-01-02T03:04:05Z"}

type fixture struct {
	t     *testing.T
	root  string // the --all root
	other string // origins and stubs, outside the root
	app   string // the clone with every kind of worktree
	trees string
	heads map[string]string
	bares map[string]string // clone → its bare origin, since the origin URL is a GitHub one
}

func (f *fixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), append(dates, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *fixture) tryGit(dir string, args ...string) bool {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), append(dates, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t",
		"GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")...)
	return cmd.Run() == nil
}

func (f *fixture) write(path, text string) {
	f.t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) commit(dir, file, text, msg string) {
	f.write(filepath.Join(dir, file), text)
	f.git(dir, "add", "-A")
	f.git(dir, "commit", "-q", "-m", msg)
}

// clone makes a repository at path whose origin is a bare repository named
// url's last part, outside the root; the remote URL is set to url.
func (f *fixture) clone(path, url string) {
	bare := filepath.Join(f.other, "origins", strings.NewReplacer("/", "_", ":", "_").Replace(url)+".git")
	if _, err := os.Stat(bare); err != nil {
		f.git(f.other, "init", "-q", "--bare", "-b", "main", bare)
		seed := filepath.Join(f.other, "seed-"+filepath.Base(bare))
		f.git(f.other, "clone", "-q", bare, seed)
		f.git(seed, "checkout", "-q", "-b", "main")
		f.commit(seed, "README", "readme\n", "base")
		f.git(seed, "push", "-q", "origin", "main")
	}
	f.git(f.other, "clone", "-q", bare, path)
	f.git(path, "remote", "set-url", "origin", url)
	f.bares[path] = bare
	f.git(path, "update-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	f.git(path, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
}

// sync pushes main to the clone's bare origin and fetches it back.
func (f *fixture) sync(path string) {
	f.git(path, "push", "-q", f.bares[path], "main")
	f.git(path, "fetch", "-q", f.bares[path], "+refs/heads/*:refs/remotes/origin/*")
}

func (f *fixture) worktree(name string, args ...string) string {
	path := filepath.Join(f.trees, name)
	// git worktree add [options] <path> <commit-ish>: the last argument is the commit.
	argv := append([]string{"worktree", "add", "-q"}, args[:len(args)-1]...)
	f.git(f.app, append(argv, path, args[len(args)-1])...)
	return path
}

func newFixture(t *testing.T) *fixture {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	f := &fixture{t: t, root: filepath.Join(base, "Code"), other: filepath.Join(base, "other"), heads: map[string]string{}, bares: map[string]string{}}
	os.MkdirAll(f.root, 0o755)
	os.MkdirAll(f.other, 0o755)
	f.app = filepath.Join(f.root, "acme", "app")
	f.trees = filepath.Join(f.app, ".claude", "worktrees")
	f.clone(f.app, "git@github.com:acme/app.git")
	f.write(filepath.Join(f.app, ".gitignore"), ".env\nnode_modules/\n")
	f.write(filepath.Join(f.app, "AGENTS.md"), "# App\n\n## Workflow\n\n- **Worktree setup:** `bin/setup <N>`; undo `bin/drop <N>`\r\n")
	f.git(f.app, "add", "-A")
	f.git(f.app, "commit", "-q", "-m", "setup")
	f.sync(f.app)
	main := f.git(f.app, "rev-parse", "HEAD")

	f.worktree("merged", "-b", "merged", "main")
	f.worktree("detached", "--detach", "main")
	f.worktree("with space", "-b", "spaced", "main")
	dirty := f.worktree("dirty", "-b", "dirty", "main")
	f.write(filepath.Join(dirty, "notes.md"), "x\n")
	f.write(filepath.Join(dirty, "newdir", "a.txt"), "x\n")
	f.worktree("locked", "-b", "locked", "main")
	f.git(f.app, "worktree", "lock", filepath.Join(f.trees, "locked"))
	f.worktree("held", "-b", "held", "main")
	f.git(f.app, "worktree", "lock", "--reason", " two\tspaced reason", filepath.Join(f.trees, "held"))
	gone := f.worktree("gone", "-b", "gone", "main")
	os.RemoveAll(gone)
	ahead := f.worktree("ahead", "-b", "ahead", "main")
	f.commit(ahead, "ahead.txt", "ahead\n", "ahead")
	f.heads["ahead"] = f.git(ahead, "rev-parse", "HEAD")
	open := f.worktree("open", "-b", "open", "main")
	f.commit(open, "open.txt", "open\n", "open")
	f.heads["open"] = f.git(open, "rev-parse", "HEAD")
	squash := f.worktree("squashed", "-b", "squashed", "main")
	f.commit(squash, "sq.txt", "squash\n", "squash")
	f.heads["squashed"] = f.git(squash, "rev-parse", "HEAD")
	env := f.worktree("env", "-b", "env", "main")
	f.write(filepath.Join(env, ".env"), "SECRET=1\n")
	f.write(filepath.Join(env, "node_modules", "x"), "junk")
	merging := f.worktree("merging", "-b", "merging", "main")
	gitdir := f.git(merging, "rev-parse", "--absolute-git-dir")
	f.write(filepath.Join(gitdir, "MERGE_HEAD"), main+"\n")
	f.worktree("grp/inner", "-b", "inner", "main")
	f.worktree("caf\u00e9", "-b", "cafe", "main")
	if f.tryGit(f.app, "worktree", "add", "-q", "-b", "newline", filepath.Join(f.trees, "new\nline"), "main") {
		t.Log("a worktree named with a newline")
	}
	if runtime.GOOS == "linux" {
		f.worktree("caf\xe9", "-b", "latin1", "main")
		os.MkdirAll(filepath.Join(f.trees, "stray\xff"), 0o755)
	}
	f.worktree("[g]{x}*", "-b", "globby", "main")
	// The squash lands on main under another hash.
	f.commit(f.app, "sq.txt", "squash\n", "squashed")
	f.commit(f.app, "later.txt", "later\n", "later")
	f.sync(f.app)
	// A detached worktree outside .claude/worktrees.
	f.git(f.app, "worktree", "add", "-q", "--detach", filepath.Join(f.root, "acme", "app-hand"), main)

	// What git does not know.
	os.MkdirAll(filepath.Join(f.trees, "stray"), 0o755)
	os.MkdirAll(filepath.Join(f.trees, ".hidden"), 0o755)
	os.MkdirAll(filepath.Join(f.trees, "grp", "lost"), 0o755)
	f.write(filepath.Join(f.trees, "orphan", ".git"), "gitdir: "+f.app+"/.git/worktrees/orphan\n")
	f.write(filepath.Join(f.trees, "tilde", ".git"), "gitdir: ~/nowhere\n")
	os.Symlink(f.app, filepath.Join(f.trees, "loop"))
	os.Symlink("/nonexistent/target", filepath.Join(f.trees, "dead"))
	f.git(f.other, "init", "-q", filepath.Join(f.trees, "copy"))

	// More clones for --all.
	f.clone(filepath.Join(f.root, "acme", "app-2"), "https://github.com/acme/app.git")
	f.clone(filepath.Join(f.root, "old", "app"), "ssh://git@github.com/Acme/App.git")
	f.clone(filepath.Join(f.root, "acme", "renamed"), "git@github.com:acme/real-name.git")
	f.clone(filepath.Join(f.root, "solo"), "https://gitlab.com/Me/Solo.git")
	f.clone(filepath.Join(f.root, "zoo", "lib"), "git@github.com:zoolutions/lib.git")
	f.clone(filepath.Join(f.root, "zoo", "kit"), "git@github.com:zoolutions/kit.git")
	f.clone(filepath.Join(f.root, ".hidden", "x"), "git@github.com:h/x.git")
	f.clone(filepath.Join(f.root, "[odd]"), "git@github.com:odd/odd.git")
	os.MkdirAll(filepath.Join(f.root, "acme", "notgit"), 0o755)
	os.MkdirAll(filepath.Join(f.root, "broken", ".git"), 0o755)

	f.fixTimes()
	return f
}

// fixTimes makes every time the report reads the same on both runs: each
// .git file older than an hour (never fresh), every index and listed file
// in the future, so the idle time is 0.
func (f *fixture) fixTimes() {
	past := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	future := time.Date(2099, 1, 2, 3, 4, 5, 0, time.UTC)
	filepath.Walk(f.root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		switch {
		case info.Name() == ".git" && !info.IsDir():
			os.Chtimes(path, past, past)
		case info.Name() == "index" && strings.Contains(path, "/.git/"):
			os.Chtimes(path, future, future)
		case !info.IsDir() && !strings.Contains(path, "/.git/"):
			os.Chtimes(path, past, past)
		}
		return nil
	})
}

// stubs writes gh and lsof: gh prints $WT_GH and exits $WT_GH_STATUS;
// lsof prints its parent first, then $WT_LSOF, and exits $WT_LSOF_STATUS.
func (f *fixture) stubs() string {
	dir := filepath.Join(f.other, "bin")
	f.write(filepath.Join(dir, "gh"), "#!/bin/sh\nprintf '%s' \"$WT_GH\"\nexit \"${WT_GH_STATUS:-0}\"\n")
	f.write(filepath.Join(dir, "lsof"), "#!/bin/sh\n[ -n \"$WT_LSOF_NOSELF\" ] || printf 'p%s\\nfcwd\\nn/\\n' \"$PPID\"\nprintf '%s' \"$WT_LSOF\"\nexit \"${WT_LSOF_STATUS:-0}\"\n")
	os.Chmod(filepath.Join(dir, "gh"), 0o755)
	os.Chmod(filepath.Join(dir, "lsof"), 0o755)
	return dir
}

type outcome struct {
	stdout string
	code   int
}

func run(t *testing.T, argv []string, dir string, env []string) outcome {
	t.Helper()
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir, c.Env = dir, env
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	err := c.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return outcome{out.String(), code}
}

func baseEnv(stubs string) []string {
	env := []string{"LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8", "FLOW_TOOLS_LAUNCHER=/opt/flow tools/bin/flow-tools"}
	for _, kv := range os.Environ() {
		switch {
		case strings.HasPrefix(kv, "PATH="):
			env = append(env, "PATH="+stubs+":"+kv[5:])
		case strings.HasPrefix(kv, "LANG="), strings.HasPrefix(kv, "LC_"), strings.HasPrefix(kv, "RUBYOPT="),
			strings.HasPrefix(kv, "RUBYLIB="), strings.HasPrefix(kv, "GIT_"), strings.HasPrefix(kv, "FLOW_TOOLS_"),
			strings.HasPrefix(kv, "HOME="), strings.HasPrefix(kv, "POSIXLY_CORRECT="):
		default:
			env = append(env, kv)
		}
	}
	return env
}

type probe struct {
	args []string
	env  []string
	dir  string // "" is the root's parent
	// unset: FLOW_TOOLS_LAUNCHER is empty, so the script names its own
	// launcher where the port names flow-tools (a documented gap).
	unset bool
}

func ghList(f *fixture) string {
	return fmt.Sprintf(`[{"number":31,"state":"MERGED","headRefName":"merged","headRefOid":"0000000000000000000000000000000000000000"},`+
		`{"number":40,"state":"OPEN","headRefName":"open","headRefOid":%q},`+
		`{"number":7,"state":"CLOSED","headRefName":"ahead","headRefOid":"1111111111111111111111111111111111111111"},`+
		`{"number":"8","state":"MERGED","headRefName":"squashed","headRefOid":%q},`+
		`{"number":2.5,"state":"MERGED","headRefName":"spaced","headRefOid":"x"}]`, f.heads["open"], f.heads["squashed"])
}

func TestParity(t *testing.T) {
	repoRoot, _ := filepath.Abs("../../..")
	script := filepath.Join(repoRoot, "plugins/flow/skills/worktrees/worktrees.rb")
	ruby, err := exec.LookPath("ruby")
	if err != nil {
		t.Fatalf("parity needs ruby on PATH: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "flow-tools")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/flow-tools").CombinedOutput(); err != nil {
		t.Fatalf("build: %s", out)
	}
	f := newFixture(t)
	env := append(baseEnv(f.stubs()), "HOME="+filepath.Dir(f.root))
	if runtime.GOOS == "linux" {
		// A process working in a worktree, the same pid for both sides.
		sleeper := exec.Command("sleep", "600")
		sleeper.Dir = filepath.Join(f.trees, "grp", "inner")
		if err := sleeper.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sleeper.Process.Kill(); sleeper.Wait() })
	}
	inUse := "p999999\nfcwd\nn" + f.trees + "/detached/sub\np999998\nfcwd\nn" + strings.ReplaceAll(f.trees, "/", "/") + "/caf\\xc3\\xa9\n"
	ghEnvs := map[string][]string{
		"gh answers":        {"WT_GH=" + ghList(f), "WT_LSOF=" + inUse},
		"gh fails":          {"WT_GH=", "WT_GH_STATUS=1"},
		"gh not json":       {"WT_GH=oops"},
		"gh not an array":   {"WT_GH={}"},
		"gh empty":          {"WT_GH=[]"},
		"lsof fails":        {"WT_GH=[]", "WT_LSOF_STATUS=1"},
		"lsof without self": {"WT_GH=[]", "WT_LSOF_NOSELF=1"},
		"gh odd elements":   {`WT_GH=["headRefName state merged", {"number":[1,{"a":null}],"state":"OPEN","headRefName":"merged"}]`},
		"gh a nil element":  {`WT_GH=[null]`},
		"gh a bool number":  {`WT_GH=[{"number":true,"state":"CLOSED","headRefName":"ahead","headRefOid":"x"}]`},
	}
	cLocale := []string{"LC_ALL=C", "LANG=C"}
	var probes []probe
	for name, ghEnv := range ghEnvs {
		_ = name
		for _, args := range [][]string{{"--repo", f.app}, {"--repo", f.app, "--json"}, {"--repo", f.app, "--no-size", "--json"},
			{"--all", "--root", f.root}, {"--all", "--root", f.root, "--json"}} {
			probes = append(probes, probe{args: args, env: ghEnv})
		}
	}
	gh := []string{"WT_GH=" + ghList(f)}
	more := []probe{
		{args: []string{"--repo", f.app, "--cwd", filepath.Join(f.trees, "merged", "sub")}},
		{args: []string{"--repo", f.app, "--cwd", "acme/app/.claude/worktrees/dirty"}, dir: f.root},
		{args: []string{"--repo", "./acme/app"}, dir: f.root},
		{args: []string{"--repo", "~/Code/acme/app", "--json"}},
		{args: []string{"--json"}, dir: filepath.Join(f.trees, "merged")},
		{args: []string{}, dir: f.app},
		{args: []string{"--all"}},
		{args: []string{"--all", "--json", "--no-size"}},
		{args: []string{"--all", "--root", "~"}},
		{args: []string{"--all", "--root", "Code/acme"}, dir: filepath.Dir(f.root)},
		{args: []string{"--all", "--root", f.root + "/[odd]"}},
		{args: []string{"--all", "--root", "/nonexistent"}},
		{args: []string{"--repo", "/nonexistent"}},
		{args: []string{"--repo", f.other}},
		{args: []string{}, dir: f.other},
		{args: []string{"--repo", f.app}, env: cLocale},
		{args: []string{"--repo", f.app, "--json"}, env: append(cLocale, "FLOW_TOOLS_LAUNCHER=/opt/zo\u00eb/flow-tools")},
		{args: []string{"--all", "--root", f.root}, env: append(cLocale, "FLOW_TOOLS_LAUNCHER=/opt/zo\u00eb/flow-tools")},
		{args: []string{"--repo", f.app}, env: []string{"FLOW_TOOLS_LAUNCHER="}, unset: true},
		{args: []string{"--all", "--root", f.root, "--json"}, env: []string{"FLOW_TOOLS_LAUNCHER="}, unset: true},
		{args: []string{"--repo", f.app}, env: []string{"FLOW_TOOLS_LAUNCHER=/opt/z\xff"}},
		{args: []string{"--all"}, env: []string{"HOME=rel"}},
		{args: []string{"--all"}, env: []string{"HOME="}},
		{args: []string{"--all", "--root", "~nouser-here/x"}},
	}
	if data := "/System/Volumes/Data"; runtime.GOOS == "darwin" {
		if _, err := os.Stat(data + f.app); err == nil {
			// A firmlink keeps the path it was asked by, as realpath(3) walks it.
			more = append(more, probe{args: []string{"--repo", f.app, "--cwd", data + filepath.Join(f.trees, "merged")}},
				probe{args: []string{"--repo", data + f.app, "--json"}},
				probe{args: []string{"--all", "--root", data + f.root}})
		}
	}
	for _, p := range more {
		p.env = append(append([]string{}, gh...), p.env...)
		probes = append(probes, p)
	}
	for _, args := range [][]string{{"--help"}, {"-h"}, {"--version"}, {"--bogus"}, {"--root", "/x"}, {"stray"},
		{"--repo", f.app, "--all"}, {"--size"}, {"--no-s", "--repo", f.app}, {"--no", "--js", "--rep", f.app}, {"--r", "x"},
		{"--json=x"}, {"--no-size=x"}, {"--repo"}, {"--all", "--root"}, {"--cwd", "caf\xe9"}, {"caf\xe9"}, {"--", "caf\xe9"},
		{"--", "--json"}, {"--repo=" + f.app, "-j"}, {"-a", "--ro", f.root, "-n"}, {"--NO_SIZE", "--repo", f.app},
		{"--all", "--root", "/tmp/caf\xe9"}, {"-c", "/", "--repo", f.app}, {"-r", "x"}, {"--rep", f.app, "--", "x"}} {
		probes = append(probes, probe{args: args, env: gh})
	}

	cases := 0
	for _, p := range probes {
		dir := p.dir
		if dir == "" {
			dir = filepath.Dir(f.root)
		}
		var got [2]outcome
		for i, argv := range [][]string{{ruby, script}, {bin, "worktrees"}} {
			got[i] = run(t, append(argv, p.args...), dir, append(append([]string{}, env...), p.env...))
		}
		if p.unset {
			own := filepath.Join(repoRoot, "plugins/flow/bin/flow-tools")
			if !strings.Contains(got[0].stdout, own+" snapshot prune") {
				t.Errorf("%q: the script's prune line does not name %s:\n%s", p.args, own, got[0].stdout)
			}
			got[0].stdout = strings.ReplaceAll(got[0].stdout, own+" snapshot prune", "flow-tools snapshot prune")
		}
		cases++
		if got[0] != got[1] {
			t.Errorf("%q %q in %s\n  ruby: %d %q\n  go:   %d %q", p.args, p.env, dir, got[0].code, got[0].stdout, got[1].code, got[1].stdout)
		}
	}
	t.Run("a removed working directory", func(t *testing.T) {
		var got [2]outcome
		for i, argv := range [][]string{{ruby, script}, {bin, "worktrees"}} {
			sh := []string{"sh", "-c", `mkdir "$3/gone" && cd "$3/gone" && rmdir "$3/gone" && exec "$1" "$2" --json`, "sh", argv[0], argv[1], f.other}
			got[i] = run(t, sh, f.other, env)
		}
		cases++
		if got[0] != got[1] {
			t.Errorf("ruby: %d %q\n  go:   %d %q", got[0].code, got[0].stdout, got[1].code, got[1].stdout)
		}
	})
	t.Logf("%d cases", cases)
	if cases < len(probes)+1 {
		t.Errorf("only %d cases of %d", cases, len(probes)+1)
	}
}
