package snapshot

import (
	"bytes"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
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
