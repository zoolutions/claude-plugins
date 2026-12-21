package snapshot

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

// What the port adds to test/snapshot_test.rb: the places Go and Ruby
// differ by default.

// In a linked worktree the index is the worktree's own.
func TestRecordWorksFromALinkedWorktree(t *testing.T) {
	r := newRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	r.git("worktree", "add", "-q", "-b", "side", linked)
	other := &repo{t: t, dir: linked}
	other.write("app/side.rb", "side\n")
	other.git("add", "app/side.rb")
	index := other.indexBytes()

	sha := other.record()

	if got := other.revParse("refs/flow/validated/side"); got != sha {
		t.Errorf("ref = %s, want %s", got, sha)
	}
	if !contains(other.treeFiles(sha), "app/side.rb") {
		t.Errorf("tree = %q", other.treeFiles(sha))
	}
	if !bytes.Equal(other.indexBytes(), index) {
		t.Error("the worktree's index changed")
	}
	wantMode(t, other.check(), "delta")
}

// A given empty branch is no branch, not the current one.
func TestAnEmptyBranchIsNoBranch(t *testing.T) {
	r := newRepo(t)
	d := r.checkWith(Options{Base: "origin/main", Branch: str("")})
	wantMode(t, d, "full")
	wantReason(t, d, `\Agit error: no branch \(detached HEAD\)\z`)
}

func TestNameStatusPairsDefensively(t *testing.T) {
	for raw, want := range map[string][]Change{
		"":                        {},
		"M\x00a\x00":              {{"M", "a"}},
		"M\x00a\x00D\x00b\x00":    {{"M", "a"}, {"D", "b"}},
		"M\x00a\x00A":             {{"M", "a"}, {"A", ""}},
		"M\x00\x00A\x00b\x00\x00": {{"M", ""}, {"A", "b"}},
	} {
		if got := nameStatus(raw); !reflect.DeepEqual(got, want) {
			t.Errorf("nameStatus(%q) = %+v, want %+v", raw, got, want)
		}
	}
}

// Ruby's \S excludes \v: a Flow-Tier line with one is no tier line, and a
// later one counts.
func TestTheTierLineIsRubys(t *testing.T) {
	r := newRepo(t)
	tree := strings.TrimSpace(r.git("write-tree"))
	sha := strings.TrimSpace(r.git("commit-tree", tree, "-p", "HEAD", "-m", "x\nFlow-Tier: crit\vical\nFlow-Tier: critical"))
	r.git("update-ref", "refs/flow/validated/work", sha)
	if reason, err := tierReason(sys.Real{}, r.dir, sha, "critical"); err != nil || reason != "" {
		t.Errorf("tierReason = %q %v, want none", reason, err)
	}
	if reason, _ := tierReason(sys.Real{}, r.dir, strings.TrimSpace(r.git("commit-tree", tree, "-m", "Flow-Tier: extreme")), "light"); reason != "the snapshot records no tier" {
		t.Errorf("an unknown tier: %q", reason)
	}
}

// puts adds no newline to a line that ends in one: a changed path that
// ends in a newline is printed as it is.
func TestPutsKeepsATrailingNewline(t *testing.T) {
	var b bytes.Buffer
	puts(&b, "M\tname\n")
	puts(&b, "x")
	if b.String() != "M\tname\nx\n" {
		t.Errorf("puts = %q", b.String())
	}
}

func TestRenderWithNoChanges(t *testing.T) {
	since, now := strings.Repeat("a", 40), strings.Repeat("b", 40)
	want := "Validator mode: delta since aaaaaaa\nsince: " + since + "\nnow: " + now + "\nread: git diff " + since + " " + now + " -- <path>\nchanged:\n(nothing)"
	if got := Render(Decision{Mode: "delta", Since: since, Now: now}); got != want {
		t.Errorf("render = %q", got)
	}
}

// Dir.mktmpdir skips a TMPDIR that is missing, not a directory, not
// writable or world-writable without the sticky bit, for TMP, TEMP, the
// system's temporary directory, /tmp and ".".
func TestATemporaryDirectoryIsFoundAsDirTmpdirFindsIt(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o644)
	locked := filepath.Join(t.TempDir(), "locked")
	os.Mkdir(locked, 0o555)
	open := filepath.Join(t.TempDir(), "open")
	os.Mkdir(open, 0o777)
	os.Chmod(open, 0o777)
	for _, tmp := range []string{"/nonexistent/tmp", "relative/missing", file, locked, open, ""} {
		t.Setenv("TMPDIR", tmp)
		t.Setenv("TMP", "/nonexistent/too")
		sha := r.record()
		if !matches(`\A[0-9a-f]{40}\z`, sha) {
			t.Errorf("TMPDIR=%q: record = %q", tmp, sha)
		}
		if d := r.check(); d.Mode != "delta" {
			t.Errorf("TMPDIR=%q: check = %+v", tmp, d)
		}
		if entries, _ := os.ReadDir(open); len(entries) != 0 {
			t.Errorf("TMPDIR=%q: a world-writable directory was used", tmp)
		}
	}
}

// The reason names a git path that holds --branch's bytes, but does not
// carry the argument: Ruby renders it under C.
func TestAReasonThatOnlyResemblesAnArgumentRendersUnderC(t *testing.T) {
	r := newRepo(t)
	env := []string{"LC_ALL=C", "LANG=C"}
	if _, errs, code := cli(t, r.dir, env, "record", "--branch", "é"); code != 0 {
		t.Fatalf("record = %d %s", code, errs)
	}
	r.write("app/é.rb", "x\n")
	out, errs, code := cli(t, r.dir, env, "check", "--branch", "é")
	if code != 0 || out != "Validator mode: full — app/é.rb: a rigor-critical path the earlier passes did not see\n" {
		t.Errorf("check = %d %q %s", code, out, errs)
	}
	out, _, code = cli(t, r.dir, env, "check", "--branch", "é", "--base", "origin/é")
	if code != 1 || out != "" {
		t.Errorf("a base past ASCII in a git error = %d %q", code, out)
	}
}

// Dir.tmpdir asks access(W_OK), which a directory that is writable but not
// searchable passes: Ruby picks it, mkdir fails there, and the command dies.
func TestAWritableUnsearchableTemporaryDirectoryExits1(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root searches any directory")
	}
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.record() // so check reaches the working tree's tree
	for _, mode := range []os.FileMode{0o600, 0o200} {
		dir := filepath.Join(t.TempDir(), "d")
		os.Mkdir(dir, 0o755)
		os.Chmod(dir, mode)
		t.Cleanup(func() { os.Chmod(dir, 0o755) })
		for _, env := range [][]string{{"TMPDIR=" + dir}, {"TMPDIR=", "TMP=" + dir}} {
			for _, args := range [][]string{{"record"}, {"check"}} {
				out, _, code := cli(t, r.dir, env, append(args, "--root", r.dir)...)
				if code != 1 || out != "" {
					t.Errorf("%o %q %q = %d %q", mode, env, args, code, out)
				}
			}
		}
	}
}

// mktmpdir asks the System, so a fake machine decides: a missing TMPDIR and
// a read-only TMP are passed over for /tmp; with no candidate left, the
// command ends.
func TestMktmpdirAsksTheSystem(t *testing.T) {
	fake := sysfake.New()
	fake.Dirs["/tmp"] = true
	fake.Dirs["/ro"] = true
	fake.ReadOnly = map[string]bool{"/ro": true}
	fake.Env["TMPDIR"] = "/missing"
	fake.Env["TMP"] = "/ro"
	dir, err := mktmpdir(fake)
	if err != nil || !strings.HasPrefix(dir, "/tmp/") {
		t.Errorf("mktmpdir = %q, %v; want one under /tmp", dir, err)
	}
	fake.ReadOnly["/tmp"] = true
	fake.ReadOnly["/"] = true
	if dir, err := mktmpdir(fake); err == nil {
		t.Errorf("mktmpdir with nothing writable = %q", dir)
	}
}
