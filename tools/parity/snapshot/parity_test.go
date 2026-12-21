//go:build parity

// Package snapshot runs plugins/flow/skills/lfg/snapshot.rb and
// `flow-tools snapshot` on the same repository states with the same
// arguments and compares stdout and the exit code byte for byte.
//
//	cd tools && go test -tags parity ./parity/snapshot -v -count=1
//
// Each scenario builds its repository twice, one copy per side, with the
// commit dates fixed (GIT_AUTHOR_DATE, GIT_COMMITTER_DATE) for the fixture
// and for both tools, so a snapshot recorded on either side has the same
// sha and nothing is normalised but the repository's own path.
package snapshot

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

const rigorFile = `version: 1
default: standard
critical:
  paths: ["app/payments/**"]
  labels: ["risk:high"]
light:
  paths: ["docs/**"]
`

const agents = "# Project\n\n## Workflow\n\n- **Rigor:** `.github/review-rigor.yml`\n"

var dates = []string{"GIT_AUTHOR_DATE=2026-01-02T03:04:05Z", "GIT_COMMITTER_DATE=2026-01-02T03:04:05Z"}

type fixture struct {
	t   *testing.T
	dir string
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.dir}, args...)...)
	cmd.Env = append(os.Environ(), dates...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return string(out)
}

func (f *fixture) write(path, text string) {
	f.t.Helper()
	full := filepath.Join(f.dir, path)
	os.MkdirAll(filepath.Dir(full), 0o755)
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) commit(msg string) { f.git("add", "-A"); f.git("commit", "-q", "-m", msg) }

// configure is snapshot_test.rb's configure_rigor (with a label rule).
func (f *fixture) configure() {
	f.write(".github/review-rigor.yml", rigorFile)
	f.write("AGENTS.md", agents)
	f.git("switch", "-q", "main")
	f.commit("configure")
	f.git("update-ref", "refs/remotes/origin/main", "HEAD")
	f.git("switch", "-q", "work")
	f.git("merge", "-q", "--ff-only", "main")
}

// newFixture is snapshot_test.rb's setup.
func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, dir: t.TempDir()}
	f.git("init", "-q", "-b", "main")
	f.git("config", "user.email", "test@example.com")
	f.git("config", "user.name", "Test")
	f.git("config", "commit.gpgsign", "false")
	f.write("app/total.rb", "def total(xs) = xs.sum\n")
	f.write("app/payments/charge.rb", "class Charge; end\n")
	f.write("docs/guide.md", "guide\n")
	f.write(".gitignore", "tmp/\n")
	f.commit("base")
	f.git("update-ref", "refs/remotes/origin/main", "HEAD")
	f.git("switch", "-q", "-c", "work")
	return f
}

// step is a command both sides run and compare, or an edit made to both
// copies. dir is where the command runs, relative to the repository; root
// adds --root <repository>.
type step struct {
	args []string
	env  []string
	dir  string
	root bool
	edit func(f *fixture)
}

func cmd(args ...string) step      { return step{args: args, root: true} }
func edit(e func(f *fixture)) step { return step{edit: e} }

type scenario struct {
	name  string
	setup func(f *fixture)
	steps []step
	linux bool // a name macOS's filesystem refuses
	bare  bool // no repository at all
}

func write(path, text string) step { return edit(func(f *fixture) { f.write(path, text) }) }

// probes are the check arguments every scenario runs once its state is set.
func probes() []step {
	var out []step
	for _, tier := range []string{"", "light", "standard", "critical", "crit", "ST"} {
		for _, labels := range []*string{nil, ptr(""), ptr("a,b"), ptr("risk:high")} {
			args := []string{"check", "--base", "origin/main"}
			if tier != "" {
				args = append(args, "--tier", tier)
			}
			if labels != nil {
				args = append(args, "--labels", *labels)
			}
			out = append(out, cmd(args...))
		}
	}
	for _, args := range [][]string{
		{"check"},
		{"check", "--base", "origin/nope"},
		{"check", "--base", "origin/parent"},
		{"check", "--base", "HEAD"},
		{"check", "--branch", "work"},
		{"check", "--branch", "nope"},
		{"check", "--branch", ""},
		{"check", "--branch", "bad..name"},
		{"check", "--lab", "risk:high"},
		{"check", "--labels", " risk:high , ,x"},
		{"check", "--b", "x"},
		{"check", "-b", "x"},
		{"check", "-x"},
		{"check", "--tier"},
		{"check", "--tier", ""},
		{"check", "--tier=extreme"},
		{"check", "-tcrit"},
		{"check", "extra"},
		{"check", "--help"},
		{"bogus", "--help"},
		{"check", "--version"},
		{"bogus"},
		{"--help"},
		{"--tier", "crit", "check"},
		{"check", "--", "--tier"},
	} {
		out = append(out, cmd(args...))
	}
	out = append(out,
		step{args: []string{"check"}},
		step{args: []string{"check", "--tier", "standard"}, dir: "app"},
		step{args: []string{}},
		step{args: []string{""}},
		step{args: []string{"check", "--root", ""}},
		step{args: []string{"check", "--root", "/nonexistent/dir"}},
	)
	return out
}

func ptr(s string) *string { return &s }

// tail ends every scenario: prune and record mutate, so they come last.
var tail = []step{cmd("prune"), cmd("record", "--tier", "standard"), cmd("check", "--tier", "standard"), cmd("record"), cmd("check"), cmd("prune")}

var cLocale = []string{"LC_ALL=C", "LANG=C"}

// tmpDirs are TMPDIR values Dir.tmpdir passes over, made by TestParity: a
// file, a directory that is not writable, one world-writable without the
// sticky bit; and directories it picks where mkdir then fails.
var tmpDirs []string

func makeTmpDirs(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	locked := filepath.Join(root, "locked")
	open := filepath.Join(root, "open")
	os.WriteFile(file, nil, 0o644)
	os.Mkdir(locked, 0o555)
	os.Mkdir(open, 0o755)
	os.Chmod(open, 0o777)
	tmpDirs = []string{"/nonexistent/tmp", "relative/missing", "~/nonexistent", file, locked, open, ""}
	if os.Geteuid() != 0 {
		// Writable but not searchable: Ruby picks it and dies at mkdir.
		for _, mode := range []os.FileMode{0o600, 0o200} {
			dir := filepath.Join(root, "mode"+mode.String())
			os.Mkdir(dir, 0o755)
			os.Chmod(dir, mode)
			t.Cleanup(func() { os.Chmod(dir, 0o755) })
			tmpDirs = append(tmpDirs, dir)
		}
	}
}

func tmpdirSteps() []step {
	steps := []step{write("app/new.rb", "seen\n")}
	for _, dir := range tmpDirs {
		env := []string{"TMPDIR=" + dir, "TMP=/nonexistent/too", "TEMP="}
		steps = append(steps,
			step{args: []string{"record", "--tier", "standard"}, root: true, env: env},
			step{args: []string{"check", "--tier", "standard"}, root: true, env: env},
			step{args: []string{"check"}, env: env})
	}
	return steps
}

func scenarios() []scenario {
	seen := write("app/new.rb", "seen\n")
	fixed := write("app/new.rb", "fixed\n")
	return []scenario{
		{name: "no snapshot"},
		{name: "a fix to a seen file", steps: []step{seen, cmd("record"), fixed}},
		{name: "a fix after a tiered snapshot", steps: []step{seen, cmd("record", "--tier", "standard"), fixed}},
		{name: "no change since the snapshot", steps: []step{seen, cmd("record", "--tier", "critical")}},
		{name: "an unseen path without a rigor file", steps: []step{write("app/total.rb", "x\n"), cmd("record"), write("docs/guide.md", "changed\n")}},
		{name: "an unseen light path", setup: (*fixture).configure,
			steps: []step{write("app/total.rb", "x\n"), cmd("record", "--tier", "standard"), write("docs/guide.md", "changed\n")}},
		{name: "an unseen critical path", setup: (*fixture).configure,
			steps: []step{write("app/total.rb", "x\n"), cmd("record", "--tier", "standard"), write("app/payments/charge.rb", "class Charge; def refund; end; end\n")}},
		{name: "the change brings its own rigor file",
			steps: []step{write(".github/review-rigor.yml", rigorFile), write("AGENTS.md", agents), cmd("record"), write("docs/guide.md", "changed\n")}},
		{name: "a merge in progress", steps: []step{seen, edit(func(f *fixture) {
			f.commit("work")
		}), cmd("record", "--tier", "standard"), edit(func(f *fixture) {
			f.git("switch", "-q", "main")
			f.write("README.md", "main moved\n")
			f.commit("main moved")
			f.git("switch", "-q", "work")
			f.git("merge", "-q", "--no-commit", "--no-ff", "main")
		})}},
		{name: "the base merged in", steps: []step{seen, edit(func(f *fixture) { f.commit("work") }), cmd("record"), edit(func(f *fixture) {
			f.git("switch", "-q", "main")
			f.write("README.md", "main moved\n")
			f.commit("main moved")
			f.git("update-ref", "refs/remotes/origin/main", "HEAD")
			f.git("switch", "-q", "work")
			f.git("merge", "-q", "--no-edit", "main")
		})}},
		{name: "rewritten history", steps: []step{seen, edit(func(f *fixture) { f.commit("work") }), cmd("record", "--tier", "light"),
			edit(func(f *fixture) { f.git("commit", "-q", "--amend", "-m", "reworded") })}},
		{name: "a stale ref and feature/again", steps: []step{edit(func(f *fixture) {
			f.git("branch", "feature")
			f.git("branch", "kept")
		}), cmd("record", "--branch", "feature"), cmd("record", "--branch", "kept"), edit(func(f *fixture) {
			f.git("branch", "-D", "feature")
			f.git("switch", "-q", "-c", "feature/again")
		}), cmd("check", "--branch", "feature"), seen}},
		{name: "Latin-1 content", steps: []step{write("docs/latin.md", "caf\xe9\n"), cmd("record"), write("docs/latin.md", "caf\xe9 au lait\n"),
			write("app/ünï cödé.rb", "x\n"), write("app/tab\there.rb", "x\n"), write("app/new\nline.rb", "x\n"), write("app/sp ace\".rb", "x\n")}},
		{name: "a name that is not UTF-8", linux: true, steps: []step{write("docs/bad\xff.md", "x\n"), cmd("record"), write("docs/bad\xff.md", "y\n"), write("app/caf\xe9.rb", "x\n")}},
		{name: "a stacked branch retargeted", setup: (*fixture).configure, steps: []step{edit(func(f *fixture) {
			f.git("switch", "-q", "-c", "parent", "main")
			f.write("app/parent.rb", "parent\n")
			f.commit("parent")
			f.git("update-ref", "refs/remotes/origin/parent", "HEAD")
			f.git("switch", "-q", "-c", "child")
			f.write("app/child.rb", "seen\n")
			f.commit("child")
		}), cmd("record"), edit(func(f *fixture) {
			f.write("app/child.rb", "fixed\n")
			f.commit("child fix")
		}), cmd("check", "--base", "origin/parent"), edit(func(f *fixture) {
			f.git("switch", "-q", "main")
			f.git("merge", "-q", "--squash", "parent")
			f.commit("parent squashed")
			f.git("update-ref", "refs/remotes/origin/main", "HEAD")
			f.git("switch", "-q", "child")
			f.git("merge", "-q", "--no-edit", "main")
		})}},
		{name: "a detached head", steps: []step{seen, cmd("record"), edit(func(f *fixture) { f.git("switch", "-q", "--detach") }), cmd("record"), cmd("record", "--branch", "work")}},
		{name: "a ref that is not a commit", steps: []step{edit(func(f *fixture) {
			f.git("update-ref", "refs/flow/validated/work", strings.TrimSpace(f.git("hash-object", "-w", "app/total.rb")))
		})}},
		{name: "a snapshot without a parent", setup: func(f *fixture) {
			f.git("switch", "-q", "--orphan", "fresh")
			f.write("app/first.rb", "first\n")
		}, steps: []step{cmd("record", "--tier", "standard"), edit(func(f *fixture) { f.commit("first") })}},
		{name: "a tier line the script did not write", steps: []step{edit(func(f *fixture) {
			tree := strings.TrimSpace(f.git("write-tree"))
			sha := strings.TrimSpace(f.git("commit-tree", tree, "-p", "HEAD", "-m", "x\nFlow-Tier: crit\vical\nFlow-Tier: standard\nFlow-Tier: critical"))
			f.git("update-ref", "refs/flow/validated/work", sha)
		})}},
		{name: "outside a repository", bare: true},
		{name: "temporary directories", steps: tmpdirSteps()},
		{name: "a path that holds the branch's bytes", steps: []step{
			{args: []string{"record", "--branch", "é"}, root: true, env: cLocale},
			write("app/é.rb", "x\n"),
			{args: []string{"check", "--branch", "é"}, root: true, env: cLocale},
			{args: []string{"check", "--branch", "é", "--base", "origin/é"}, root: true, env: cLocale},
			{args: []string{"check", "--branch", "é"}, root: true},
		}},
		{name: "locales", steps: []step{seen, cmd("record"), fixed,
			{args: []string{"check", "--branch", "café"}, root: true, env: []string{"LC_ALL=C", "LANG=C"}},
			{args: []string{"check", "--branch", "café"}, root: true},
			{args: []string{"check", "--branch", "caf\xe9"}, root: true},
			{args: []string{"check", "--branch", "caf\xe9"}, root: true, env: []string{"LC_ALL=C", "LANG=C"}},
			{args: []string{"check", "--base", "café"}, root: true, env: []string{"LC_ALL=C", "LANG=C"}},
			{args: []string{"check", "--base", "café"}, root: true},
			{args: []string{"check", "--labels", "café,risk:high"}, root: true, env: []string{"LC_ALL=C", "LANG=C"}},
			{args: []string{"check", "--root", "/nonexistent/café"}, env: []string{"LC_ALL=C", "LANG=C"}},
			{args: []string{"check", "--root", "/nonexistent/café"}},
			{args: []string{"record", "--root", "/nonexistent/café"}, env: []string{"LC_ALL=C", "LANG=C"}},
			{args: []string{"check", "--tier", "crit"}, root: true, env: []string{"LC_ALL=C", "LANG=C"}},
			{args: []string{"check"}, root: true, env: []string{"POSIXLY_CORRECT=1"}},
			{args: []string{"check", "extra", "--tier", "x"}, root: true, env: []string{"POSIXLY_CORRECT=1"}},
		}},
	}
}

type outcome struct {
	stdout string
	code   int
}

func run(t *testing.T, argv []string, dir string, env []string) outcome {
	t.Helper()
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir, c.Env = dir, env
	var out bytes.Buffer
	c.Stdout = &out
	err := c.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return outcome{out.String(), code}
}

// normal replaces the repository's path, as given and as resolved.
func normal(o outcome, dir string) outcome {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		o.stdout = strings.ReplaceAll(o.stdout, real, "<repo>")
	}
	o.stdout = strings.ReplaceAll(o.stdout, dir, "<repo>")
	return o
}

func baseEnv(t *testing.T) []string {
	env := append([]string{"LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8"}, dates...)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "LANG=") && !strings.HasPrefix(kv, "LC_") && !strings.HasPrefix(kv, "RUBYOPT=") && !strings.HasPrefix(kv, "RUBYLIB=") &&
			!strings.HasPrefix(kv, "POSIXLY_CORRECT=") && !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}

func TestParity(t *testing.T) {
	repoRoot, _ := filepath.Abs("../../..")
	script := filepath.Join(repoRoot, "plugins/flow/skills/lfg/snapshot.rb")
	ruby, err := exec.LookPath("ruby")
	if err != nil {
		t.Fatalf("parity needs ruby on PATH: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "flow-tools")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/flow-tools").CombinedOutput(); err != nil {
		t.Fatalf("build: %s", out)
	}
	env := baseEnv(t)
	makeTmpDirs(t)
	var cases atomic.Int64

	for _, s := range scenarios() {
		if s.linux && runtime.GOOS != "linux" {
			continue
		}
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			var sides [2]*fixture
			for i := range sides {
				if s.bare {
					sides[i] = &fixture{t: t, dir: t.TempDir()}
					os.Mkdir(filepath.Join(sides[i].dir, "app"), 0o755)
					continue
				}
				sides[i] = newFixture(t)
				if s.setup != nil {
					s.setup(sides[i])
				}
			}
			steps := append(append(append([]step{}, s.steps...), probes()...), tail...)
			for _, st := range steps {
				if st.edit != nil {
					st.edit(sides[0])
					st.edit(sides[1])
					continue
				}
				var got [2]outcome
				for i, argv := range [][]string{{ruby, script}, {bin, "snapshot"}} {
					f := sides[i]
					args := append([]string{}, st.args...)
					if st.root {
						args = append(args, "--root", f.dir)
					}
					got[i] = normal(run(t, append(argv, args...), filepath.Join(f.dir, st.dir), append(append([]string{}, env...), st.env...)), f.dir)
				}
				cases.Add(1)
				if got[0] != got[1] {
					t.Errorf("%q %q\n  ruby: %d %q\n  go:   %d %q", st.args, st.env, got[0].code, got[0].stdout, got[1].code, got[1].stdout)
				}
			}
		})
	}
	t.Run("the edges of the machine", func(t *testing.T) {
		f := newFixture(t)
		empty := t.TempDir()
		for _, c := range []struct {
			name string
			sh   string
		}{
			{"git missing", `PATH="$4" exec "$@" check --root "$3"`},
			{"a removed working directory", `mkdir "$3/gone" && cd "$3/gone" && rmdir "$3/gone" && exec "$@" check --root "$3"`},
		} {
			var got [2]outcome
			for i, argv := range [][]string{{ruby, script}, {bin, "snapshot"}} {
				// sh -c script $0 $1 $2 $3 $4: the command, its first word, then the repository and the empty PATH.
				shArgs := []string{"sh", "-c", strings.Replace(c.sh, `"$@"`, `"$1" "$2"`, 1), "sh", argv[0], argv[1], f.dir, empty}
				got[i] = run(t, shArgs, f.dir, env)
			}
			cases.Add(1)
			if got[0] != got[1] {
				t.Errorf("%s\n  ruby: %d %q\n  go:   %d %q", c.name, got[0].code, got[0].stdout, got[1].code, got[1].stdout)
			}
		}
	})
	t.Cleanup(func() {
		t.Logf("%d cases", cases.Load())
		if flag.Lookup("test.run").Value.String() == "" && cases.Load() < 1000 {
			t.Errorf("only %d cases", cases.Load())
		}
	})
}
