package snapshot

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// test/snapshot_test.rb, one Go test per Ruby test under the same name.

func matches(pattern, s string) bool { return regexp.MustCompile(pattern).MatchString(s) }

// --- record ---------------------------------------------------------------

func TestRecordCapturesTrackedStagedAndUntrackedWorkWithoutTouchingGitState(t *testing.T) {
	r := newRepo(t)
	r.write("app/total.rb", "def total(xs) = xs.sum + 1\n")
	r.write("app/staged.rb", "staged\n")
	r.git("add", "app/staged.rb")
	r.write("app/staged.rb", "staged, then edited\n")
	r.write("app/new.rb", "untracked\n")
	r.write("tmp/cache", "ignored\n")
	status := r.git("status", "--porcelain=v2", "--untracked-files=all")
	index := r.indexBytes()

	sha := r.record()

	if got := r.git("status", "--porcelain=v2", "--untracked-files=all"); got != status {
		t.Errorf("status changed:\n%s\nwas\n%s", got, status)
	}
	if !bytes.Equal(r.indexBytes(), index) {
		t.Error("the index changed")
	}
	if got := r.revParse("refs/flow/validated/work"); got != sha {
		t.Errorf("ref = %s, want %s", got, sha)
	}
	if r.revParse("HEAD") != r.revParse(sha+"^1") {
		t.Error("the snapshot's parent is not HEAD")
	}
	for path, want := range map[string]string{"app/total.rb": "def total(xs) = xs.sum + 1\n", "app/staged.rb": "staged, then edited\n", "app/new.rb": "untracked\n"} {
		if got := r.git("show", sha+":"+path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
	if contains(r.treeFiles(sha), "tmp/cache") {
		t.Error("the ignored file was recorded")
	}
}

func TestTheSnapshotSurvivesGc(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "untracked\n")
	sha := r.record()
	r.git("gc", "-q", "--prune=now")

	if got := r.revParse("refs/flow/validated/work"); got != sha {
		t.Errorf("ref = %s, want %s", got, sha)
	}
	if got := r.git("show", "refs/flow/validated/work:app/new.rb"); got != "untracked\n" {
		t.Errorf("app/new.rb = %q", got)
	}
}

// No identity anywhere: not in the repository, the user's global config or
// the system's, and none guessed from the host name (useConfigOnly), as on
// a fresh CI runner.
func TestRecordNeedsNoIdentity(t *testing.T) {
	r := newRepo(t)
	r.git("config", "--unset", "user.email")
	r.git("config", "--unset", "user.name")
	r.git("config", "user.useConfigOnly", "true")
	r.git("config", "commit.gpgsign", "true")
	r.git("config", "gpg.program", "/nonexistent/gpg")
	r.write("app/new.rb", "untracked\n")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("EMAIL", "")
	os.Unsetenv("EMAIL")
	for _, key := range []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}

	if sha := r.record(); !matches(`\A[0-9a-f]{40}\z`, sha) {
		t.Errorf("record = %q", sha)
	}
}

// A snapshot ref of a branch that no longer exists pins its history and
// blocks a branch under the same name (refs/flow/validated/feature vs
// .../feature/again). record removes those; a live branch's ref stays.
func TestRecordPrunesRefsOfDeletedBranches(t *testing.T) {
	r := newRepo(t)
	r.git("branch", "feature")
	r.git("branch", "kept")
	r.recordWith(Options{Branch: str("feature")})
	kept := r.recordWith(Options{Branch: str("kept")})
	r.git("branch", "-D", "feature")
	r.git("switch", "-q", "-c", "feature/again")

	sha := r.record()

	if got := r.revParse("refs/flow/validated/feature/again"); got != sha {
		t.Errorf("feature/again = %s, want %s", got, sha)
	}
	if got := r.revParse("refs/flow/validated/kept"); got != kept {
		t.Errorf("kept = %s, want %s", got, kept)
	}
	refs := strings.Fields(r.git("for-each-ref", "--format=%(refname)", "refs/flow/validated/"))
	sort.Strings(refs)
	if want := []string{"refs/flow/validated/feature/again", "refs/flow/validated/kept"}; !reflect.DeepEqual(refs, want) {
		t.Errorf("refs = %q, want %q", refs, want)
	}
}

func TestPruneAlone(t *testing.T) {
	r := newRepo(t)
	r.git("branch", "gone")
	r.recordWith(Options{Branch: str("gone")})
	r.git("branch", "-D", "gone")

	if got := r.prune(); !reflect.DeepEqual(got, []string{"refs/flow/validated/gone"}) {
		t.Errorf("prune = %q", got)
	}
	if got := r.git("for-each-ref", "refs/flow/validated/"); got != "" {
		t.Errorf("refs left: %q", got)
	}
}

func TestRecordAgainMovesTheRef(t *testing.T) {
	r := newRepo(t)
	first := r.record()
	r.write("app/new.rb", "untracked\n")
	second := r.record()

	if first == second {
		t.Error("the second record made the same snapshot")
	}
	if got := r.revParse("refs/flow/validated/work"); got != second {
		t.Errorf("ref = %s, want %s", got, second)
	}
}

func TestRecordOnADetachedHeadRaises(t *testing.T) {
	r := newRepo(t)
	r.git("switch", "-q", "--detach")
	_, err := Record(sys.Real{}, Options{Root: r.dir})
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("record = %v, want an Error", err)
	}
}

func TestRecordWorksFromASubdirectory(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "untracked\n")
	sha := r.recordWith(Options{Root: filepath.Join(r.dir, "app")})

	if !contains(r.treeFiles(sha), "app/new.rb") {
		t.Errorf("tree = %q", r.treeFiles(sha))
	}
}

// --- check: delta ---------------------------------------------------------

func TestAFixToASeenFileIsADeltaNamingOnlyThatFile(t *testing.T) {
	r := newRepo(t)
	r.write("app/total.rb", "def total(xs) = xs.sum + 1\n")
	r.write("app/new.rb", "seeded defect\n")
	since := r.record()
	r.write("app/new.rb", "fixed\n")

	d := r.check()

	wantMode(t, d, "delta")
	if d.Since != since {
		t.Errorf("since = %s, want %s", d.Since, since)
	}
	if want := []Change{{Status: "M", Path: "app/new.rb"}}; !reflect.DeepEqual(d.Changes, want) {
		t.Errorf("changes = %+v, want %+v", d.Changes, want)
	}
	if got := r.git("show", d.Now+":app/new.rb"); got != "fixed\n" {
		t.Errorf("now:app/new.rb = %q", got)
	}
}

func TestNoChangeSinceTheSnapshotIsAnEmptyDelta(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.record()
	d := r.check()

	wantMode(t, d, "delta")
	if len(d.Changes) != 0 {
		t.Errorf("changes = %+v", d.Changes)
	}
}

func TestACommittedFixIsStillADelta(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seeded defect\n")
	r.record()
	r.write("app/new.rb", "fixed\n")
	r.commit("fix")

	wantMode(t, r.check(), "delta")
}

func TestTheRenderedDeltaNamesTheReadCommandAndTheFiles(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	since := r.record()
	r.write("app/new.rb", "fixed\n")
	text := Render(r.check())

	if !matches(`\AValidator mode: delta since `+since[:7]+`\n`, text) {
		t.Errorf("first line: %q", text)
	}
	if !strings.Contains(text, "since: "+since+"\n") {
		t.Errorf("no since line: %q", text)
	}
	if !matches(`(?m)^read: git diff `+since+` [0-9a-f]{40} -- <path>$`, text) {
		t.Errorf("no read line: %q", text)
	}
	if !strings.Contains(text, "M\tapp/new.rb") {
		t.Errorf("no change line: %q", text)
	}
}

func TestAnUnseenLightPathStaysDeltaWithARigorFile(t *testing.T) {
	r := newRepo(t)
	r.configureRigor()
	r.write("app/total.rb", "def total(xs) = xs.sum + 1\n")
	r.record()
	r.write("docs/guide.md", "changed\n")

	wantMode(t, r.check(), "delta")
}

// --- check: full, failing closed -------------------------------------------

func TestNoSnapshotIsFull(t *testing.T) {
	r := newRepo(t)
	d := r.check()

	wantMode(t, d, "full")
	wantReason(t, d, `no validated snapshot`)
}

func TestADeletedRefIsFull(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.record()
	r.git("update-ref", "-d", "refs/flow/validated/work")

	wantMode(t, r.check(), "full")
}

func TestARefThatIsNotACommitIsFull(t *testing.T) {
	r := newRepo(t)
	blob := strings.TrimSpace(r.git("hash-object", "-w", "app/total.rb"))
	r.git("update-ref", "refs/flow/validated/work", blob)
	d := r.check()

	wantMode(t, d, "full")
	wantReason(t, d, `not a readable commit`)
}

func TestADetachedHeadIsFull(t *testing.T) {
	r := newRepo(t)
	r.git("switch", "-q", "--detach")
	wantMode(t, r.check(), "full")
}

func TestAnUnseenPathWithoutARigorFileIsFull(t *testing.T) {
	r := newRepo(t)
	r.write("app/total.rb", "def total(xs) = xs.sum + 1\n")
	r.record()
	r.write("docs/guide.md", "changed\n")
	d := r.check()

	wantMode(t, d, "full")
	wantReason(t, d, `docs/guide\.md`)
}

func TestAnUnseenCriticalPathIsFull(t *testing.T) {
	r := newRepo(t)
	r.configureRigor()
	r.write("app/total.rb", "def total(xs) = xs.sum + 1\n")
	r.record()
	r.write("app/payments/charge.rb", "class Charge; def refund; end; end\n")
	d := r.check()

	wantMode(t, d, "full")
	wantReason(t, d, `app/payments/charge\.rb`)
}

// First adoption: the change adds the Rigor line and its file, so rigor
// reads them from the working tree. A path that file calls light is no
// reason to trust it: the change wrote its own gate.
func TestAnUnseenPathIsFullWhenTheChangeBringsItsOwnRigorFile(t *testing.T) {
	r := newRepo(t)
	r.write(".github/review-rigor.yml", rigorFile)
	r.write("AGENTS.md", agentsMD)
	r.record()
	r.write("docs/guide.md", "changed\n")
	d := r.check()

	wantMode(t, d, "full")
	wantReason(t, d, `docs/guide\.md`)
}

// A label that raises the change to critical (risk:high) makes every path
// critical: the light docs path no longer stays delta when it is unseen.
func TestAnUnseenPathIsFullUnderACriticalLabel(t *testing.T) {
	r := newRepo(t)
	r.configureRigorWithLabel()
	r.write("app/total.rb", "def total(xs) = xs.sum + 1\n")
	r.record()
	r.write("docs/guide.md", "changed\n")

	wantMode(t, r.check(), "delta")
	d := r.checkWith(Options{Base: "origin/main", Labels: []string{"risk:high"}})
	wantMode(t, d, "full")
	wantReason(t, d, `docs/guide\.md`)
}

// The tier in force can rise between two passes (a critical signal, a
// label, a --rigor override, a higher Rigor: line): the rest of the change
// was read only at the lower depth, so the next pass is full.
func TestATierThatRoseSinceTheSnapshotIsFull(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.recordWith(Options{Tier: "standard"})
	r.write("app/new.rb", "fixed\n")
	d := r.checkWith(Options{Base: "origin/main", Tier: "critical"})

	wantMode(t, d, "full")
	wantReason(t, d, `tier rose to critical since the snapshot \(standard\)`)
}

func TestTheSameOrALowerTierStaysDelta(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.recordWith(Options{Tier: "critical"})
	r.write("app/new.rb", "fixed\n")

	wantMode(t, r.checkWith(Options{Base: "origin/main", Tier: "critical"}), "delta")
	wantMode(t, r.checkWith(Options{Base: "origin/main", Tier: "standard"}), "delta")
}

func TestASnapshotWithoutATierIsFullWhenATierIsAsked(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.record()
	d := r.checkWith(Options{Base: "origin/main", Tier: "standard"})

	wantMode(t, d, "full")
	wantReason(t, d, `no tier`)
}

func TestTheBaseMergedInSinceTheSnapshotIsFull(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.commit("work")
	r.record()
	r.git("switch", "-q", "main")
	r.write("README.md", "main moved\n")
	r.commit("main moved")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.git("switch", "-q", "work")
	r.git("merge", "-q", "--no-edit", "main")
	d := r.check()

	wantMode(t, d, "full")
	wantReason(t, d, `base`)
}

func TestTheBaseMovingWithoutAMergeStaysDelta(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.commit("work")
	r.record()
	r.git("switch", "-q", "main")
	r.write("README.md", "main moved\n")
	r.commit("main moved")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.git("switch", "-q", "work")

	wantMode(t, r.check(), "delta")
}

func TestAMergeInProgressIsFull(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.commit("work")
	r.record()
	r.git("switch", "-q", "main")
	r.write("README.md", "main moved\n")
	r.commit("main moved")
	r.git("switch", "-q", "work")
	r.git("merge", "-q", "--no-commit", "--no-ff", "main")
	d := r.check()

	wantMode(t, d, "full")
	wantReason(t, d, `merge`)
}

func TestRewrittenHistoryIsFull(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.commit("work")
	r.record()
	r.git("commit", "-q", "--amend", "-m", "reworded")
	d := r.check()

	wantMode(t, d, "full")
	wantReason(t, d, `rewritten`)
}

func TestAMissingBaseIsFull(t *testing.T) {
	r := newRepo(t)
	r.write("app/new.rb", "seen\n")
	r.record()
	d := r.checkWith(Options{Base: "origin/nope"})

	wantMode(t, d, "full")
}

func TestTheRenderedFullNamesTheReason(t *testing.T) {
	r := newRepo(t)
	if text := Render(r.check()); !matches(`\AValidator mode: full — no validated snapshot`, text) {
		t.Errorf("render = %q", text)
	}
}

// --- a stacked branch (#54) -------------------------------------------------

// Checked against its parent's branch, a stacked branch's own fix is a delta.
// Once the parent squash-merges, the PR is retargeted to main and main is
// merged in: the next check is full once, and the one after is a delta again.
func TestAStackedBranchRetargetedAfterItsParentMergedIsFullOnce(t *testing.T) {
	r := newRepo(t)
	r.configureRigor()
	r.git("switch", "-q", "-c", "parent", "main")
	r.write("app/parent.rb", "parent\n")
	r.commit("parent")
	r.git("update-ref", "refs/remotes/origin/parent", "HEAD")
	r.git("switch", "-q", "-c", "child")
	r.write("app/child.rb", "seen\n")
	r.commit("child")
	r.record()
	r.write("app/child.rb", "fixed\n")
	r.commit("child fix")

	wantMode(t, r.checkWith(Options{Base: "origin/parent"}), "delta")

	r.git("switch", "-q", "main")
	r.git("merge", "-q", "--squash", "parent")
	r.commit("parent squashed")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.git("switch", "-q", "child")
	r.git("merge", "-q", "--no-edit", "main")
	retargeted := r.check()

	wantMode(t, retargeted, "full")
	wantReason(t, retargeted, `base was merged in`)

	r.record()
	r.write("app/child.rb", "fixed again\n")

	wantMode(t, r.check(), "delta")
}
