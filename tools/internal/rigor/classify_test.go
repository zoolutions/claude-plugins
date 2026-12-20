package rigor

import (
	"os"
	"strings"
	"testing"
)

// --- path rules -----------------------------------------------------------

func TestAnEmptyChangeIsTheDefault(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	res := r.classify(Options{})
	wantTier(t, res, "standard")
	if res.Reasons[0].Kind != "default" {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestADocsOnlyChangeIsLight(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/guide.md", "changed\n")
	r.write("docs/new/page.md", "new\n")
	wantTier(t, r.classify(Options{}), "light")
}

func TestLightPlusAnUnmatchedFileIsTheDefault(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/guide.md", "changed\n")
	r.write("spec/user_spec.rb", "describe User do\nend\n")
	wantTier(t, r.classify(Options{}), "standard")
}

func TestACriticalPathAmongLightFilesIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/guide.md", "changed\n")
	r.write("app/services/payments/charge.rb", "class Charge\n  def call; end\nend\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	for _, x := range res.Reasons {
		if x.Tier == "critical" {
			if !equalReason(x, reason("critical", "path", "app/services/payments/", "app/services/payments/charge.rb")) {
				t.Fatalf("first critical reason %+v", x)
			}
			return
		}
	}
	t.Fatal("no critical reason")
}

func TestAFileMatchingTwoTiersTakesTheHigher(t *testing.T) {
	r := newRepo(t)
	r.configure(strings.Replace(config, `- "docs/**"`, "- \"docs/**\"\n    - \"app/services/payments/README.md\"", 1), agentsMD)
	r.write("app/services/payments/README.md", "notes\n")
	wantTier(t, r.classify(Options{}), "critical")

	// A path no other rule names, listed under both tiers.
	both := strings.Replace(config, `- "docs/**"`, "- \"docs/**\"\n    - \"lib/both.rb\"", 1)
	both = strings.Replace(both, `- "db/migrate/**"`, "- \"db/migrate/**\"\n    - \"lib/both.rb\"", 1)
	r = newRepo(t)
	r.configure(both, agentsMD)
	r.write("lib/both.rb", "x\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if !hasReason(res, func(x Reason) bool { return x.Tier == "critical" && x.Kind == "path" && x.Match == "lib/both.rb" }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestADeletedCriticalFileIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.git("rm", "-q", "app/models/account.rb")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestARenameOutOfACriticalPathIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	os.MkdirAll(r.path("lib"), 0o755)
	r.git("mv", "app/services/payments/charge.rb", "lib/charge.rb")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestACommittedChangeCounts(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("db/migrate/20261104_add.rb", "class Add; end\n")
	r.commit("migration")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestAnUntrackedFileCounts(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("db/migrate/20261104_add.rb", "class Add; end\n")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestGlobForms(t *testing.T) {
	for _, tc := range []struct {
		pattern, path string
		want          bool
	}{
		{"docs/", "docs/a/b.md", true}, // a trailing slash is the whole directory
		{"docs/**", "docs/a/b.md", true},
		{"docs/**", "docs/b.md", true},
		{"docs/**", "docsx/b.md", false},
		{"**/*.md", "README.md", true}, // **/ matches zero directories
		{"**/*.md", "app/models/MEMORY.md", true},
		{"app/models/{account,posting}.rb", "app/models/posting.rb", true},
		{"app/models/{account,posting}.rb", "app/models/user.rb", false},
		{".i18n-state/", ".i18n-state/a/b.json", true}, // dotfiles match
		{"config/deploy*.yml", "config/deploy.ma-staging.yml", true},
		{"config/*.yml", "config/locales/en.yml", false}, // a single star stays in its directory
		{"app/models/account.rb", "app/models/account.rb", true},
		{"**", "a/b", true},
	} {
		if got, err := globMatch(tc.pattern, tc.path); got != tc.want || err != nil {
			t.Errorf("globMatch(%q, %q) = %v, %v", tc.pattern, tc.path, got, err)
		}
	}
}

// --- signals and labels ---------------------------------------------------

func TestAnAddedLineMatchingASignalRaisesALightChange(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/guide.md", "call with_lock here\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if !hasReason(res, func(x Reason) bool { return equalReason(x, reason("critical", "signal", "with_lock", "docs/guide.md")) }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestARemovedLineMatchingASignalDoesNotRaise(t *testing.T) {
	r := newRepo(t)
	r.write("docs/old.md", "with_lock was here\n")
	r.commit("old")
	r.configure(config, agentsMD)
	r.write("docs/old.md", "gone\n")
	wantTier(t, r.classify(Options{}), "light")
}

func TestAScopedSignalOutsideItsPathsDoesNotRaise(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("spec/user_spec.rb", "let(:amount_cents) { 100 }\n")
	wantTier(t, r.classify(Options{}), "standard")
}

func TestAScopedSignalInsideItsPathsRaises(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("app/models/user.rb", "class User\n  attribute :amount_cents\nend\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if !hasReason(res, func(x Reason) bool { return x.Kind == "signal" && *x.File == "app/models/user.rb" }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestASignalInAnUntrackedFileRaises(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("app/models/wallet.rb", "class Wallet\n  def pay = with_lock { }\nend\n")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestASignalInATrackedPathWithASpaceRaises(t *testing.T) {
	r := newRepo(t)
	r.write("lib/sp ace.rb", "x\n")
	r.commit("space")
	r.configure(strings.Replace(config, "default: standard", "default: light", 1), agentsMD)
	r.write("lib/sp ace.rb", "x\nwith_lock { }\n")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestASignalInATrackedPathWithAQuoteRaises(t *testing.T) {
	r := newRepo(t)
	r.write("lib/qu\"ote.rb", "x\n")
	r.commit("quote")
	r.configure(strings.Replace(config, "default: standard", "default: light", 1), agentsMD)
	r.write("lib/qu\"ote.rb", "x\nwith_lock { }\n")
	wantTier(t, r.classify(Options{}), "critical")
}

func TestAnAddedLineThatLooksLikeADiffHeaderKeepsItsFile(t *testing.T) {
	r := newRepo(t)
	r.write("docs/notes.md", "start\n")
	r.commit("notes")
	r.configure(config, agentsMD)
	r.write("docs/notes.md", "start\n++ b/lib/other.rb\nwith_lock { }\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if !hasReason(res, func(x Reason) bool { return x.Kind == "signal" && *x.File == "docs/notes.md" }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestLatin1ContentIsReadNotAFallback(t *testing.T) {
	r := newRepo(t)
	r.write("docs/latin.md", "caf\xE9\n")
	r.commit("latin")
	r.configure(config, agentsMD)
	r.write("docs/latin.md", "caf\xE9 au lait\n")
	res := r.classify(Options{})
	wantTier(t, res, "light")
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings %q", res.Warnings)
	}
}

func TestAPathThatIsNotUTF8IsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	if err := os.WriteFile(r.path("docs/bad\xFF.md"), []byte("x\n"), 0o644); err != nil {
		t.Skip("this filesystem refuses non-UTF-8 names")
	}
	wantTier(t, r.classify(Options{}), "critical")
}

func TestARootBelowTheToplevelStillSeesEverySignal(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("app/models/user.rb", "class User\n  def pay = with_lock { }\nend\n")
	r.write("db/migrate/20261104_add.rb", "class Add; end\n")
	res := r.classify(Options{Root: r.path("docs"), Config: str(r.path(".github/review-rigor.yml"))})
	wantTier(t, res, "critical")
	if !hasReason(res, func(x Reason) bool { return x.Kind == "signal" && *x.File == "app/models/user.rb" }) ||
		!hasReason(res, func(x Reason) bool { return x.Kind == "path" && *x.File == "db/migrate/20261104_add.rb" }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestAPureRenameAddsNoLines(t *testing.T) {
	r := newRepo(t)
	r.write("docs/old.md", "uses with_lock\n")
	r.commit("old")
	r.configure(config, agentsMD)
	r.git("mv", "docs/old.md", "docs/new.md")
	wantTier(t, r.classify(Options{}), "light")
}

func TestARenameWithAnEditSeesTheAddedLine(t *testing.T) {
	r := newRepo(t)
	r.write("docs/old.md", "one\ntwo\nthree\nfour\nfive\n")
	r.commit("old")
	r.configure(config, agentsMD)
	r.git("mv", "docs/old.md", "docs/new.md")
	r.write("docs/new.md", "one\ntwo\nthree\nfour\nfive\nwith_lock\n")
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if !hasReason(res, func(x Reason) bool { return x.Kind == "signal" && *x.File == "docs/new.md" }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestAnUntrackedTextFileTooLargeToSearchIsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/huge.md", strings.Repeat("x\n", maxUntrackedBytes/2+1))
	res := r.classify(Options{})
	wantTier(t, res, "critical")
	if !hasReason(res, func(x Reason) bool { return x.Kind == "unscanned" && *x.File == "docs/huge.md" }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestALargeUntrackedBinaryIsNotSearchedAndNotRaised(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/image.png", "\x89PNG\x00"+strings.Repeat("x", maxUntrackedBytes+10))
	wantTier(t, r.classify(Options{}), "light")
}

func TestALabelRaises(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/guide.md", "changed\n")
	res := r.classify(Options{Labels: []string{"docs", "risk:high"}})
	wantTier(t, res, "critical")
	if !hasReason(res, func(x Reason) bool { return x.Kind == "label" && x.Match == "risk:high" }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestAnUnrelatedLabelDoesNotRaise(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/guide.md", "changed\n")
	wantTier(t, r.classify(Options{Labels: []string{"docs"}}), "light")
}

// --- planned files (no diff yet) -----------------------------------------

func TestFilesFromAList(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	wantTier(t, r.classify(Options{Files: []string{"docs/x.md", "app/services/payments/refund.rb"}}), "critical")
	wantTier(t, r.classify(Options{Files: []string{"docs/x.md"}}), "light")
	wantTier(t, r.classify(Options{Files: []string{}}), "standard")
}

func TestFilesFromAListCheckNoSignals(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	wantWarning(t, r.classify(Options{Files: []string{"docs/x.md"}}), "signals not checked")
}

// --- since a validated sha -----------------------------------------------

func TestSinceWithNoNewCommitsIsLight(t *testing.T) {
	r := newRepo(t)
	sha := r.validatedSHA()
	res := r.classify(Options{Since: &sha})
	wantTier(t, res, "light")
	if res.Reasons[0].Kind != "none" {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestSinceADocsCommitIsLight(t *testing.T) {
	r := newRepo(t)
	sha := r.validatedSHA()
	r.write("docs/guide.md", "changed\n")
	r.commit("docs")
	wantTier(t, r.classify(Options{Since: &sha}), "light")
}

func TestSinceASignalAddedInALightPathIsCritical(t *testing.T) {
	r := newRepo(t)
	sha := r.validatedSHA()
	r.write("docs/guide.md", "now with_lock\n")
	r.commit("docs with a signal")
	wantTier(t, r.classify(Options{Since: &sha}), "critical")
}

func TestSinceARenameOutOfACriticalPathIsCritical(t *testing.T) {
	r := newRepo(t)
	sha := r.validatedSHA()
	os.MkdirAll(r.path("lib"), 0o755)
	r.git("mv", "app/services/payments/charge.rb", "lib/charge.rb")
	r.commit("move")
	wantTier(t, r.classify(Options{Since: &sha}), "critical")
}

func TestSinceASignalInAPathWithASpaceIsCritical(t *testing.T) {
	r := newRepo(t)
	r.write("docs/sp ace.md", "x\n")
	sha := r.validatedSHA()
	r.write("docs/sp ace.md", "x\nwith_lock\n")
	r.commit("space")
	wantTier(t, r.classify(Options{Since: &sha}), "critical")
}

func TestSinceAMergeOfMainDoesNotCount(t *testing.T) {
	r := newRepo(t)
	sha := r.validatedSHA()
	r.git("switch", "-q", "main")
	r.write("db/migrate/20261104_main.rb", "class Main; end\n")
	r.commit("main moved")
	r.git("switch", "-q", "work")
	r.git("merge", "-q", "--no-ff", "--no-edit", "main")
	wantTier(t, r.classify(Options{Since: &sha}), "light")
}

func TestSinceCountsEachOwnCommitAfterAMerge(t *testing.T) {
	r := newRepo(t)
	sha := r.validatedSHA()
	r.git("switch", "-q", "main")
	r.write("README.md", "main\n")
	r.commit("main moved")
	r.git("switch", "-q", "work")
	r.git("merge", "-q", "--no-ff", "--no-edit", "main")
	r.write("app/models/account.rb", "class Account\n  def x; end\nend\n")
	r.commit("own work")
	wantTier(t, r.classify(Options{Since: &sha}), "critical")
}

func TestSinceIgnoresLabels(t *testing.T) {
	r := newRepo(t)
	sha := r.validatedSHA()
	wantTier(t, r.classify(Options{Since: &sha, Labels: []string{"risk:high"}}), "light")
	// A light commit since the sha: classified, and the label still ignored.
	r.write("docs/guide.md", "changed\n")
	r.commit("docs")
	wantTier(t, r.classify(Options{Since: &sha, Labels: []string{"risk:high"}}), "light")
	wantTier(t, r.classify(Options{Labels: []string{"risk:high"}}), "critical")
}

func TestSinceAnUnknownSHAIsCritical(t *testing.T) {
	r := newRepo(t)
	r.validatedSHA()
	res := r.classify(Options{Since: str("deadbeef")})
	wantTier(t, res, "critical")
	wantWarning(t, res, "deadbeef")
}

func TestSinceReadsTheConfigurationAtTheValidatedSHA(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write(".github/review-rigor.yml", "version: 1\ndefault: standard\ncritical:\n  paths: [\"docs/**\"]\n")
	r.commit("docs are critical now")
	sha := strings.TrimSpace(r.git("rev-parse", "HEAD"))
	r.write("docs/guide.md", "changed\n")
	r.git("add", "docs/guide.md")
	r.git("commit", "-q", "-m", "docs")
	r.write(".github/review-rigor.yml", config)
	res := r.classify(Options{Since: &sha})
	wantTier(t, res, "critical")
	if !hasReason(res, func(x Reason) bool { return x.Kind == "path" && x.Match == "docs/**" && x.Tier == "critical" }) {
		t.Fatalf("reasons %+v", res.Reasons)
	}
	wantConfigReasons(t, res)
}

func TestSinceAnEditToTheRigorFileIsCritical(t *testing.T) {
	r := newRepo(t)
	sha := r.validatedSHA()
	r.write(".github/review-rigor.yml", strings.Replace(config, "default: standard", "default: light", 1))
	r.commit("loosen")
	res := r.classify(Options{Since: &sha})
	wantTier(t, res, "critical")
	if *res.Default != "standard" {
		t.Fatalf("default %q", *res.Default)
	}
	wantConfigReasons(t, res, reason("critical", "config", "rigor file", ".github/review-rigor.yml"))
}
