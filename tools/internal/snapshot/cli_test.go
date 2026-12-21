package snapshot

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// binary is flow-tools, built once by TestMain for the command-line tests.
var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "snapshot-bin")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "flow-tools")
	if out, err := exec.Command("go", "build", "-o", binary, "../../cmd/flow-tools").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// utf8Env is a UTF-8 locale the machine has: glibc builds C.UTF-8 in,
// macOS ships en_US.UTF-8.
func utf8Env() []string {
	name := "en_US.UTF-8"
	if runtime.GOOS == "linux" {
		name = "C.UTF-8"
	}
	return []string{"LC_ALL=" + name, "LANG=" + name}
}

// cli runs `flow-tools snapshot args...` in dir with env added.
func cli(t *testing.T, dir string, env []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(binary, append([]string{"snapshot"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if exit, ok := err.(*exec.ExitError); ok {
		return out.String(), errb.String(), exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errb.String(), 0
}

// --- the command line (test/snapshot_test.rb's test_cli_*) -----------------

func TestCliRecordThenCheck(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	out, errs, code := cli(t, r.dir, nil, "record", "--root", r.dir)
	if code != 0 {
		t.Fatalf("record = %d %s", code, errs)
	}
	if !matches(`\ARecorded [0-9a-f]{7} as refs/flow/validated/work\n\z`, out) {
		t.Errorf("record printed %q", out)
	}

	r.write("app/new.rb", "fixed\n")
	out, errs, code = cli(t, r.dir, nil, "check", "--root", r.dir, "--base", "origin/main")
	if code != 0 || !matches(`\AValidator mode: delta since`, out) {
		t.Errorf("check = %d %q %s", code, out, errs)
	}

	if _, errs, code = cli(t, r.dir, nil, "check", "--root", r.dir, "--base", "origin/main", "--labels", "a,b"); code != 0 {
		t.Errorf("check --labels a,b = %d %s", code, errs)
	}
}

// The skills call the command line: labels and the tier reach the decision.
func TestCliLabelsAndTierReachTheCheck(t *testing.T) {
	r := newRepo(t)
	r.configureRigorWithLabel()
	r.write("app/total.rb", "def total(xs) = xs.sum + 1\n")
	if _, errs, code := cli(t, r.dir, nil, "record", "--root", r.dir, "--tier", "standard"); code != 0 {
		t.Fatalf("record = %d %s", code, errs)
	}
	r.write("docs/guide.md", "changed\n")
	check := func(args ...string) string {
		out, _, _ := cli(t, r.dir, nil, append([]string{"check", "--root", r.dir, "--base", "origin/main"}, args...)...)
		return out
	}

	if out := check("--tier", "standard", "--labels", ""); !matches(`\AValidator mode: delta`, out) {
		t.Errorf("no labels: %q", out)
	}
	if out := check("--tier", "standard", "--labels", "risk:high"); !matches(`\AValidator mode: full — docs/guide\.md`, out) {
		t.Errorf("risk:high: %q", out)
	}
	if out := check("--tier", "critical"); !matches(`\AValidator mode: full — the tier rose`, out) {
		t.Errorf("critical: %q", out)
	}
}

func TestCliRejectsAnUnknownTier(t *testing.T) {
	r := newRepo(t)
	if _, _, code := cli(t, r.dir, nil, "record", "--root", r.dir, "--tier", "extreme"); code != 2 {
		t.Errorf("--tier extreme = %d, want 2", code)
	}
}

func TestCliUsageError(t *testing.T) {
	r := newRepo(t)
	if _, _, code := cli(t, r.dir, nil, "bogus"); code != 2 {
		t.Errorf("bogus = %d, want 2", code)
	}
}

// --- OptionParser's behaviour, as Ruby 3.4 showed it ------------------------

func TestCliParsesAsOptionParserDoes(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	if _, errs, code := cli(t, r.dir, nil, "record", "--tier", "s"); code != 0 {
		t.Fatalf("record --tier s = %d %s", code, errs)
	}
	help := banner + "\n        --branch NAME\n        --base REF\n        --root DIR\n        --tier TIER\n        --labels LIST\n"
	for _, tc := range []struct {
		args []string
		code int
		out  string // a regexp; "" is empty stdout
	}{
		{[]string{"check", "--tier", "crit"}, 0, `\AValidator mode: full — the tier rose to critical since the snapshot \(standard\)\n\z`},
		{[]string{"check", "--tier", "s"}, 0, `\AValidator mode: delta since`},
		{[]string{"check", "--tier=st"}, 0, `\AValidator mode: delta since`},
		{[]string{"check", "-t", "l"}, 0, `\AValidator mode: delta since`},
		{[]string{"check", "--tier", "ST"}, 2, ""},
		{[]string{"check", "--tier", "CRIT"}, 2, ""},
		{[]string{"check", "--tier=extreme"}, 2, ""},
		{[]string{"check", "--tier", ""}, 2, ""},
		{[]string{"check", "--tier"}, 2, ""},
		{[]string{"check", "--lab", "risk:high", "--tier", "standard"}, 0, `\AValidator mode: delta since`},
		{[]string{"check", "--labels", ""}, 0, `\AValidator mode: delta since`},
		{[]string{"check", "--b", "x"}, 2, ""},
		{[]string{"check", "-b", "x"}, 2, ""},
		{[]string{"check", "-x"}, 2, ""},
		{[]string{"check", "--root"}, 2, ""},
		{[]string{"check", "extra"}, 2, ""},
		{[]string{"check", "--help"}, 0, `\A` + regexp.QuoteMeta(help) + `\z`},
		{[]string{"bogus", "--help"}, 0, `\A` + regexp.QuoteMeta(help) + `\z`},
		{[]string{"check", "-h"}, 0, `\A` + regexp.QuoteMeta(help) + `\z`},
		{[]string{"--help"}, 2, ""},
		{[]string{"check", "--version"}, 1, ""},
		{[]string{}, 2, ""},
		{[]string{""}, 2, ""},
		{[]string{"check", "--branch", "nope"}, 0, `\AValidator mode: full — no validated snapshot at refs/flow/validated/nope\n\z`},
		{[]string{"check", "--branch", ""}, 0, `\AValidator mode: full — git error: no branch \(detached HEAD\)\n\z`},
		{[]string{"record", "--branch", ""}, 1, ""},
		{[]string{"check", "--base", "origin/nope"}, 0, `\AValidator mode: full — git error: git merge-base origin/nope: `},
		{[]string{"prune"}, 0, ""},
	} {
		out, errs, code := cli(t, r.dir, nil, tc.args...)
		if code != tc.code {
			t.Errorf("%q: exit %d, want %d (%s)", tc.args, code, tc.code, errs)
		}
		if tc.out == "" && out != "" || tc.out != "" && !matches(tc.out, out) {
			t.Errorf("%q: stdout %q, want %s", tc.args, out, tc.out)
		}
	}
}

// The usage error and the git failure keep stdout empty and say why on
// stderr.
func TestCliUsageErrorPrintsTheBannerOnStderr(t *testing.T) {
	r := newRepo(t)
	out, errs, code := cli(t, r.dir, nil, "bogus")
	if code != 2 || out != "" || errs != warnPrefix+"invalid argument: command must be record, check or prune\n"+banner+"\n" {
		t.Errorf("bogus = %d %q %q", code, out, errs)
	}
	out, errs, code = cli(t, r.dir, nil, "record", "--root", filepath.Join(r.dir, "nope"))
	if code != 1 || out != "" || !strings.HasPrefix(errs, warnPrefix+"git rev-parse --show-toplevel: fatal: ") {
		t.Errorf("record in no repository = %d %q %q", code, out, errs)
	}
}

func TestCliPrintsDeletedRefsInOrder(t *testing.T) {
	r := newRepo(t)
	for _, name := range []string{"b", "a", "c"} {
		r.git("branch", name)
		r.recordWith(Options{Branch: str(name)})
	}
	r.git("branch", "-D", "b", "a", "c")
	out, errs, code := cli(t, r.dir, nil, "prune", "--root", r.dir)
	if code != 0 || out != "Deleted refs/flow/validated/a\nDeleted refs/flow/validated/b\nDeleted refs/flow/validated/c\n" {
		t.Errorf("prune = %d %q %s", code, out, errs)
	}
}

// --- what Ruby ends with a backtrace: exit 1, nothing on stdout ---------------

func TestCliWithoutGitExits1(t *testing.T) {
	r := newRepo(t)
	out, _, code := cli(t, r.dir, []string{"PATH=" + t.TempDir()}, "check", "--root", r.dir)
	if code != 1 || out != "" {
		t.Errorf("check without git = %d %q", code, out)
	}
}

// git's message names a directory that is not ASCII: Ruby strips it in the
// locale's encoding, which under C is US-ASCII and raises.
func TestCliAGitMessageBrokenInTheLocaleExits1(t *testing.T) {
	r := newRepo(t)
	gone := filepath.Join(r.dir, "café")
	out, _, code := cli(t, r.dir, []string{"LC_ALL=C", "LANG=C"}, "check", "--root", gone)
	if code != 1 || out != "" {
		t.Errorf("under C = %d %q", code, out)
	}
	out, _, code = cli(t, r.dir, utf8Env(), "check", "--root", gone)
	if code != 0 || !strings.HasPrefix(out, "Validator mode: full — git error: git rev-parse --show-toplevel: fatal: ") {
		t.Errorf("under UTF-8 = %d %q", code, out)
	}
}

// Under C a --branch past ASCII is BINARY in Ruby, which the rendered
// line's "—" does not join; under UTF-8 it is printed.
func TestCliABranchPastASCIIUnderC(t *testing.T) {
	r := newRepo(t)
	out, _, code := cli(t, r.dir, []string{"LC_ALL=C", "LANG=C"}, "check", "--branch", "café")
	if code != 1 || out != "" {
		t.Errorf("under C = %d %q", code, out)
	}
	out, _, code = cli(t, r.dir, utf8Env(), "check", "--branch", "café")
	if code != 0 || out != "Validator mode: full — no validated snapshot at refs/flow/validated/café\n" {
		t.Errorf("under UTF-8 = %d %q", code, out)
	}
	out, _, code = cli(t, r.dir, utf8Env(), "check", "--branch", "caf\xe9")
	if code != 1 || out != "" {
		t.Errorf("an argument that is not UTF-8 = %d %q", code, out)
	}
}

func TestCliInARemovedDirectoryExits1(t *testing.T) {
	r := newRepo(t)
	gone := filepath.Join(r.dir, "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", `cd "$1" && rmdir "$1" && exec "$2" snapshot check --root "$3"`, "sh", gone, binary, r.dir)
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 || len(out) != 0 {
		t.Errorf("in a removed directory = %v %q", err, out)
	}
}
