package rigor

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// --- fallbacks: every unknown state is critical --------------------------

func TestNoWorkflowLineIsCriticalWithAWarning(t *testing.T) {
	r := newRepo(t)
	r.configure(config, "# Project\n\n## Workflow\n\n- **Verify:** `bin/check`\n")
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if res.Reasons[0].Kind != "fallback" {
		t.Fatalf("first reason %+v", res.Reasons[0])
	}
	wantWarning(t, res, "no Rigor line")
}

func TestNoAgentsMDIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, none)
	r.write("docs/guide.md", "changed\n")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestANamedFileThatDoesNotExistIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(none, agentsMD)
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	wantWarning(t, res, "review-rigor.yml")
}

func TestBadYAMLIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure("version: 1\ndefault: [standard\n", agentsMD)
	r.write("docs/guide.md", "changed\n")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestAnUnknownTierWordIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(strings.Replace(config, "default: standard", "default: relaxed", 1), agentsMD)
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	wantWarning(t, res, "relaxed")
}

func TestAnUnknownVersionIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(strings.Replace(config, "version: 1", "version: 2", 1), agentsMD)
	r.write("docs/guide.md", "changed\n")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestABadRegexIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(strings.Replace(config, `"with_lock"`, `"with_(lock"`, 1), agentsMD)
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	wantWarning(t, res, "with_(lock")
}

func TestABadBaseIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{Base: "origin/nope"})
	wantTier(t, res, "critical")
	wantWarning(t, res, "origin/nope")
}

func TestAnExplicitConfigPathWinsOverAgentsMD(t *testing.T) {
	r := newRepo(t)
	r.configure(config, none)
	r.write("docs/guide.md", "changed\n")
	wantTier(t, r.classify(Options{Config: str(r.path(".github/review-rigor.yml"))}), "light")
}

// --- the configuration comes from the base --------------------------------

func TestARepointedRigorLineStillReadsTheBaseFile(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write(".github/loose.yml", loose)
	r.write("AGENTS.md", strings.Replace(agentsMD, ".github/review-rigor.yml", ".github/loose.yml", 1))
	r.write("app/services/payments/charge.rb", "class Charge\n  def call; end\nend\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if *res.Config != ".github/review-rigor.yml" || *res.Default != "standard" {
		t.Fatalf("config %q default %q", *res.Config, *res.Default)
	}
	if !hasReason(res, func(x Reason) bool { return x.Kind == "path" && x.Match == "app/services/payments/" }) {
		t.Fatalf("no path reason: %+v", res.Reasons)
	}
	if !hasReason(res, func(x Reason) bool { return equalReason(x, reason("critical", "config", "Rigor line", "AGENTS.md")) }) {
		t.Fatalf("no Rigor line reason: %+v", res.Reasons)
	}
}

func TestAnEditToTheRigorFileIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write(".github/review-rigor.yml", strings.Replace(config, "default: standard", "default: light", 1))
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if *res.Default != "standard" {
		t.Fatalf("default %q", *res.Default)
	}
	wantConfigReasons(t, res, reason("critical", "config", "rigor file", ".github/review-rigor.yml"))
}

func TestARenamedRigorFileIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.git("mv", ".github/review-rigor.yml", ".github/rigor.yml")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	wantConfigReasons(t, res, reason("critical", "config", "rigor file", ".github/review-rigor.yml"))
}

func TestADeletedRigorFileIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.git("rm", "-q", ".github/review-rigor.yml")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestAnEditToTheRigorLineIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("AGENTS.md", strings.Replace(agentsMD, "`.github/review-rigor.yml`", ".github/review-rigor.yml", 1))
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	wantConfigReasons(t, res, reason("critical", "config", "Rigor line", "AGENTS.md"))
}

func TestRemovingTheRigorLineIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("AGENTS.md", strings.Replace(agentsMD, "- **Rigor:** `.github/review-rigor.yml`\n", "", 1))
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if *res.Default != "standard" {
		t.Fatalf("default %q", *res.Default)
	}
	wantConfigReasons(t, res, reason("critical", "config", "Rigor line", "AGENTS.md"))
}

func TestRemovingARigorLineOutsideWorkflowIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD+"\n## Notes\n\n- **Rigor:** `.github/old.yml`\n")
	r.write("AGENTS.md", agentsMD)
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	wantConfigReasons(t, res, reason("critical", "config", "Rigor line", "AGENTS.md"))
}

func TestMovingTheRigorLineOutOfWorkflowIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("AGENTS.md", strings.Replace(agentsMD, "## Workflow", "## Flow", 1))
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	wantConfigReasons(t, res, reason("critical", "config", "Rigor line", "AGENTS.md"))
}

func TestSinceMovingTheRigorLineOutOfWorkflowIsCritical(t *testing.T) {
	r := newRepo(t)
	sha := r.validatedSHA()
	r.write("AGENTS.md", strings.Replace(agentsMD, "## Workflow", "## Flow", 1))
	r.commit("rename the heading")
	res := r.classify(Options{Since: &sha})
	wantTier(t, res, "critical")
	wantConfigReasons(t, res, reason("critical", "config", "Rigor line", "AGENTS.md"))
}

func TestAnUnrelatedAgentsMDEditIsNotAConfigChange(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("AGENTS.md", agentsMD+"- **Base:** main\n")
	res := r.classify(Options{})
	wantTier(t, res, "light")
	wantConfigReasons(t, res)
}

func TestNoRigorLineAtTheBaseReadsTheWorkingTreeWithAWarning(t *testing.T) {
	r := newRepo(t)
	r.configure(config, "# Project\n\n## Workflow\n\n- **Verify:** `bin/check`\n")
	r.write("AGENTS.md", agentsMD)
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if *res.Config != ".github/review-rigor.yml" || *res.Default != "standard" {
		t.Fatalf("config %q default %q", *res.Config, *res.Default)
	}
	if !regexp.MustCompile(`no Rigor line in AGENTS\.md at [0-9a-f]+: reading the working tree`).MatchString(strings.Join(res.Warnings, "")) {
		t.Fatalf("warnings %q", res.Warnings)
	}
	if !hasReason(res, func(x Reason) bool { return x.Kind == "config" && x.Match == "Rigor line" }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
	_, stderr, _ := cli(t, r.dir, "", nil, "--base", "origin/main")
	if !regexp.MustCompile(`flow-tools rigor: no Rigor line in AGENTS\.md at [0-9a-f]+`).MatchString(stderr) {
		t.Fatalf("stderr %q", stderr)
	}
}

func TestARigorFileMissingAtTheBaseFallsBackWithoutLowering(t *testing.T) {
	r := newRepo(t)
	r.configure(none, agentsMD)
	r.write(".github/review-rigor.yml", loose)
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if *res.Default != "light" {
		t.Fatalf("default %q", *res.Default)
	}
	if !regexp.MustCompile(`review-rigor\.yml is missing at [0-9a-f]+: reading the working tree`).MatchString(strings.Join(res.Warnings, "")) {
		t.Fatalf("warnings %q", res.Warnings)
	}
	if !hasReason(res, func(x Reason) bool { return x.Kind == "config" && x.Match == "rigor file" }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestAnIgnoredWorkingTreeRigorFileNeverLowers(t *testing.T) {
	r := newRepo(t)
	r.write(".gitignore", ".github/review-rigor.yml\n")
	r.configure(none, agentsMD)
	r.write(".github/review-rigor.yml", loose)
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if *res.Default != "light" {
		t.Fatalf("default %q", *res.Default)
	}
	if !hasReason(res, func(x Reason) bool {
		return equalReason(x, reason("critical", "config", "read from the working tree", ".github/review-rigor.yml"))
	}) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestARigorLineNamingAPathOutsideTheRepositoryIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, strings.Replace(agentsMD, "`.github/review-rigor.yml`", "`../review-rigor.yml`", 1))
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	wantWarning(t, res, "outside the repository")
}

func TestAnAbsoluteRigorPathIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, strings.Replace(agentsMD, "`.github/review-rigor.yml`", "`"+r.path(".github/review-rigor.yml")+"`", 1))
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	wantWarning(t, res, "outside the repository")
}

func TestARootBelowTheToplevelReadsItsOwnAgentsMDAtTheBase(t *testing.T) {
	r := newRepo(t)
	r.write("pkg/AGENTS.md", strings.Replace(agentsMD, ".github/review-rigor.yml", "rigor.yml", 1))
	r.write("pkg/rigor.yml", config)
	r.commit("pkg")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.write("pkg/rigor.yml", loose)
	res := r.classify(Options{Root: r.path("pkg")})
	wantTier(t, res, "critical")
	wantConfigReasons(t, res, reason("critical", "config", "rigor file", "pkg/rigor.yml"))
}

func TestPlannedFilesStillReadTheWorkingTree(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write(".github/review-rigor.yml", "version: 1\ndefault: standard\ncritical:\n  paths: [\"docs/**\"]\n")
	res := r.classify(Options{Files: []string{"docs/x.md"}})
	wantTier(t, res, "critical")
	wantConfigReasons(t, res)
}

// noCwd is a machine whose working directory is gone.
type noCwd struct{ sys.Real }

func (noCwd) Getwd() (string, error) { return "", errors.New("getwd: no such file or directory") }

// File.expand_path(path, root) needs no working directory when root and
// the rigor file's path are absolute.
func TestAnAbsoluteRootNeedsNoWorkingDirectory(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write(".github/review-rigor.yml", "version: 1\ndefault: standard\ncritical:\n  paths: [\"docs/**\"]\n")
	abs := r.dir + "/.github/review-rigor.yml"
	for _, o := range []Options{{}, {Config: &abs}} {
		o.Root, o.Base, o.Files = r.dir, "origin/main", []string{"docs/x.md"}
		res := Classify(noCwd{}, o)
		if hasReason(res, func(x Reason) bool { return x.Kind == "fallback" }) ||
			!hasReason(res, func(x Reason) bool { return x.Kind == "path" && x.Match == "docs/**" }) {
			t.Fatalf("config %v: warnings %q reasons %+v", o.Config != nil, res.Warnings, res.Reasons)
		}
	}
}

func TestAnExplicitConfigIsReadFromTheWorkingTree(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write(".github/review-rigor.yml", "version: 1\ndefault: light\n")
	r.write("spec/user_spec.rb", "describe User do\nend\n")
	res := r.classify(Options{Config: str(r.path(".github/review-rigor.yml"))})
	wantTier(t, res, "light")
	wantConfigReasons(t, res)
}

func TestAStackedBranchMeasuredAgainstItsParentSeesOnlyItsOwnCommits(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.git("switch", "-q", "-c", "parent", "origin/main")
	r.write("app/services/payments/charge.rb", "class Charge; def call; end; end\n")
	r.commit("parent")
	r.git("update-ref", "refs/remotes/origin/parent", "HEAD")
	r.git("switch", "-q", "-c", "child")
	r.write("docs/guide.md", "child\n")
	r.commit("child")
	wantTier(t, r.classify(Options{Base: "origin/parent"}), "light")
	wantTier(t, r.classify(Options{}), "critical")
}
