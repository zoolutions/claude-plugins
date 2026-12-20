package effort

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// test/effort_test.rb, one Go test per Ruby test: finding, picking and
// counting the branch's sessions.

func TestASiblingCheckoutCountsOnlyWhenItIsTheSameRepository(t *testing.T) {
	tr := newTree(t)
	for _, cwd := range []string{"/work/acme2", "/work/acme-2"} {
		row := assistant(1, "msg_"+cwd, tok{input: 1, output: 1}, ro{})
		row["cwd"] = cwd
		tr.write(slug(cwd), "sib.jsonl", []obj{row}, nil)
	}
	picked := tr.pick(pickOpts{sameRepo: func(cwd string) (bool, error) { return cwd == "/work/acme-2", nil }})
	var got []string
	for _, p := range picked {
		got = append(got, strings.TrimPrefix(p.Transcript.Path, tr.projects+"/"))
	}
	if want := []string{slug("/work/acme-2") + "/sib.jsonl"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAnOriginIsTheSameOverSSHAndHTTPS(t *testing.T) {
	seen := map[string]bool{}
	for _, url := range []string{"git@github.com:acme/app.git", "https://github.com/acme/app", "ssh://git@github.com/acme/app.git",
		"https://github.com/acme/app.git/"} {
		seen[originKey(str(url))] = true
	}
	if len(seen) != 1 || !seen["github.com/acme/app"] {
		t.Errorf("keys %v", seen)
	}
	if originKey(str("git@github.com:acme/app2.git")) == originKey(str("git@github.com:acme/app.git")) {
		t.Error("app2 is app")
	}
}

// The floor bounds only the scan for trailers across every checkout: a
// session in this repository that ended long before the first commit counts.
func TestAnOldSessionOfThisRepositoryIsNotCutByTheFloor(t *testing.T) {
	tr := newTree(t)
	tr.worktreeSession()
	old := time.Now().Add(-10 * 24 * time.Hour)
	filepath.Walk(tr.projects, func(path string, info os.FileInfo, err error) error {
		if err == nil && strings.HasSuffix(path, ".jsonl") {
			os.Chtimes(path, old, old)
		}
		return nil
	})
	now := time.Now()
	if got := roles(tr.pick(pickOpts{floor: &now})); !reflect.DeepEqual(got, []string{"main", "flow:fable-validator"}) {
		t.Errorf("roles %q", got)
	}
}

func TestCountsAMessageOnceAndTheAdvisorBesideIt(t *testing.T) {
	tr := newTree(t)
	tr.worktreeSession()
	lines := TokenLines(tr.pick(pickOpts{}))
	main := line(t, lines, "main", "claude-opus-5-5")
	if main.Calls != 3 || main.Input != 2+100+3+200+4+300 || main.CacheRead != 600 || main.Output != 90 {
		t.Errorf("main %+v", *main)
	}
	// The advisor's iteration is its own model's and adds to the total,
	// booked to whoever consulted it.
	if a := line(t, lines, "advisor:main", "claude-fable-5-1"); a.Calls != 1 || a.Input != 5000 || a.Output != 700 {
		t.Errorf("advisor:main %+v", *a)
	}
	if a := line(t, lines, "advisor:flow:fable-validator", "claude-fable-5-1"); a.Calls != 1 || a.Input != 300 || a.Output != 30 {
		t.Errorf("advisor:validator %+v", *a)
	}
}

func TestTakesAStreamedMessageAtItsLastLine(t *testing.T) {
	tr := newTree(t)
	tr.worktreeSession()
	v := line(t, TokenLines(tr.pick(pickOpts{})), "flow:fable-validator", "claude-fable-5-1")
	if v.Calls != 1 || v.Input != 909 || v.Output != 90 {
		t.Errorf("validator %+v", *v)
	}
}

func TestTakesTheBranchsRowsAndTheAgentsTheySpawned(t *testing.T) {
	tr := newTree(t)
	tr.worktreeSession()
	picked := tr.pick(pickOpts{})
	if got := roles(picked); !reflect.DeepEqual(got, []string{"main", "flow:fable-validator"}) {
		t.Errorf("roles %q", got)
	}
	for _, p := range picked {
		for _, r := range p.Rows {
			if isString(r.Branch, "main") {
				t.Errorf("a main row in %s", p.Transcript.Path)
			}
		}
	}
	if hasLine(TokenLines(picked), "Explore", "claude-opus-5-5") {
		t.Error("the unrelated agent counts")
	}
}

func TestFollowsAnAgentBriefedWithTheBranchAndTheAgentsItSpawned(t *testing.T) {
	tr := newTree(t)
	tr.orchestratorSession()
	picked := tr.pick(pickOpts{})
	got := roles(picked)
	sort.Strings(got)
	if !reflect.DeepEqual(got, []string{"flow:fable-validator", "general-purpose"}) {
		t.Errorf("roles %q", got)
	}
	if hasLine(TokenLines(picked), "main", "claude-opus-5-5") {
		t.Error("the orchestrator's own rows count")
	}
	if v := verdicts(picked); !reflect.DeepEqual(v, []string{"BLOCK"}) {
		t.Errorf("verdicts %q", v)
	}
}

// The agent's commits carry the orchestrator's session id: the trailer must
// not turn the orchestrator's own rows, or its other agents, into this work.
func TestATrailerNamingAnOrchestratorCountsOnlyItsBriefedAgent(t *testing.T) {
	tr := newTree(t)
	tr.orchestratorSession()
	var got []string
	for _, p := range tr.pick(pickOpts{bridgeIDs: []string{"session_01ORCH"}}) {
		got = append(got, filepath.Base(p.Transcript.Path))
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, []string{"agent-ft.jsonl", "agent-nested.jsonl"}) {
		t.Errorf("got %q", got)
	}
}

func TestASessionFoundOnlyByMentioningTheBranchCountsNothing(t *testing.T) {
	tr := newTree(t)
	main := "main"
	tr.write(slug(testRepo), "x1.jsonl", []obj{
		user(0, "git worktree list shows "+testBranch, "main"),
		assistant(1, "msg_x", tok{input: 1, read: 1, output: 1}, ro{branch: &main}),
	}, nil)
	if picked := tr.pick(pickOpts{}); len(picked) != 0 {
		t.Errorf("picked %v", roles(picked))
	}
}

// Work on a branch of another repository, from a session whose checkout is
// elsewhere: the commits' trailer names the session, and its rows count
// from the first that names the branch.
func TestASessionNamedByATrailerCountsFromTheFirstMention(t *testing.T) {
	tr := newTree(t)
	other := "other"
	tr.write("-elsewhere", "t1.jsonl", []obj{
		{"type": "bridge-session", "bridgeSessionId": "cse_01ABC"},
		user(0, "unrelated work before", "other"),
		assistant(1, "msg_t0", tok{input: 1, read: 1, output: 1}, ro{branch: &other}),
		user(2, "git switch -c "+testBranch, "other"),
		assistant(3, "msg_t1", tok{input: 7, read: 70, output: 700}, ro{branch: &other}),
	}, nil)
	l := line(t, TokenLines(tr.pick(pickOpts{bridgeIDs: []string{"session_01ABC"}})), "main", "claude-opus-5-5")
	if l.Calls != 1 || l.Input != 77 || l.Output != 700 {
		t.Errorf("main %+v", *l)
	}
}

func TestAnExplicitSessionCountsWholeWithinTheWindow(t *testing.T) {
	tr := newTree(t)
	other := "other"
	tr.write("-elsewhere", "e1.jsonl", []obj{
		assistant(1, "msg_e0", tok{input: 1, output: 1}, ro{branch: &other}),
		assistant(20, "msg_e1", tok{input: 2, output: 2}, ro{branch: &other}),
	}, nil)
	l := line(t, TokenLines(tr.pick(pickOpts{explicit: []string{"e1"}, since: at(t, 10)})), "main", "claude-opus-5-5")
	if l.Calls != 1 || l.Output != 2 {
		t.Errorf("main %+v", *l)
	}
}

// workerElsewhere: work on another repository's branch from this checkout's
// session, with a validator briefed with the branch: the session did the
// work (its agent never commits), so it is no orchestrator.
func (tr *tree) workerElsewhere() {
	other := "other"
	tr.write("-elsewhere", "w2.jsonl", []obj{
		{"type": "bridge-session", "bridgeSessionId": "cse_01WORK"},
		assistant(1, "msg_g0", tok{input: 1, output: 1}, ro{branch: &other}),
		assistant(5, "msg_g1", tok{input: 1, output: 2}, ro{branch: &other,
			content: bashCall("toolu_g", "git worktree add -b "+testBranch+" /tmp/x origin/main")}),
		assistant(8, "msg_g2", tok{input: 1, output: 4}, ro{branch: &other, content: spawnCall("toolu_gv", "Validate branch "+testBranch)}),
		assistant(9, "msg_g3", tok{input: 1, output: 8}, ro{branch: &other, content: bashCall("toolu_gc", "git commit -m feat")}),
	}, nil)
	tr.write("-elsewhere", "w2/subagents/agent-gv.jsonl", []obj{
		user(8, "Validate branch "+testBranch, "other"),
		assistant(9, "msg_gv", tok{input: 1, output: 16}, ro{branch: &other, model: "claude-fable-5-1", content: textBlock("**PASS**")}),
	}, obj{"agentType": "flow:fable-validator", "toolUseId": "toolu_gv"})
}

func TestASessionThatBriefedAValidatorIsNoOrchestrator(t *testing.T) {
	tr := newTree(t)
	tr.workerElsewhere()
	byTrailer := TokenLines(tr.pick(pickOpts{bridgeIDs: []string{"session_01WORK"}}))
	byHand := TokenLines(tr.pick(pickOpts{explicit: []string{"w2"}, since: at(t, 0)}))
	if l := line(t, byTrailer, "main", "claude-opus-5-5"); l.Calls != 3 || l.Output != 14 {
		t.Errorf("by trailer %+v", *l)
	}
	if l := line(t, byHand, "main", "claude-opus-5-5"); l.Calls != 4 || l.Output != 15 {
		t.Errorf("by hand %+v", *l)
	}
	if l := line(t, byHand, "flow:fable-validator", "claude-fable-5-1"); l.Output != 16 {
		t.Errorf("validator %+v", *l)
	}
}

// A session whose rows record no branch at all (an older Claude Code) is
// reported, not silently dropped.
func TestReportsATranscriptThatRecordsNoBranch(t *testing.T) {
	tr := newTree(t)
	row := assistant(1, "msg_nb", tok{input: 1, output: 1}, ro{content: bashCall("toolu_nb", "git switch "+testBranch)})
	delete(row, "gitBranch")
	tr.write(slug(testRepo), "nb.jsonl", []obj{row}, nil)
	found := tr.find(pickOpts{})
	picked, err := tr.env.Pick(found, testBranch, Window{})
	if err != nil || len(picked) != 0 {
		t.Errorf("picked %v %v", roles(picked), err)
	}
	unbranched, err := tr.env.Unbranched(found, testBranch)
	if want := []string{filepath.Join(tr.projects, slug(testRepo), "nb.jsonl")}; err != nil || !reflect.DeepEqual(unbranched, want) {
		t.Errorf("unbranched %q %v", unbranched, err)
	}
}

func TestAMentionIsTheBranchNameAsAWord(t *testing.T) {
	for _, c := range []struct {
		text, branch string
		want         bool
	}{
		{`"git switch fix\n"`, "fix", true},
		{`"git push origin/feat/x"`, "feat/x", true},
		{`"the prefix is fixture"`, "fix", false},
		{`"feat/x-2 is another"`, "feat/x", false},
	} {
		if got := mentions(c.text, c.branch); got != c.want {
			t.Errorf("mentions(%q, %q) = %v", c.text, c.branch, got)
		}
	}
}

// Named and timed by hand: the time wins over the first mention.
func TestAnExplicitSessionWithSinceCountsFromSince(t *testing.T) {
	tr := newTree(t)
	other := "other"
	tr.write("-elsewhere", "e2.jsonl", []obj{
		assistant(1, "msg_f0", tok{input: 1, output: 1}, ro{branch: &other}),
		assistant(12, "msg_f1", tok{input: 2, output: 2}, ro{branch: &other}),
		user(20, "git switch -c "+testBranch, "other"),
		assistant(21, "msg_f2", tok{input: 3, output: 4}, ro{branch: &other}),
	}, nil)
	l := line(t, TokenLines(tr.pick(pickOpts{explicit: []string{"e2"}, since: at(t, 10)})), "main", "claude-opus-5-5")
	if l.Calls != 2 || l.Output != 6 {
		t.Errorf("main %+v", *l)
	}
}

func TestLeavesOutWhatComesAfterTheMerge(t *testing.T) {
	tr := newTree(t)
	tr.worktreeSession()
	if l := line(t, TokenLines(tr.pick(pickOpts{till: at(t, 10)})), "main", "claude-opus-5-5"); l.Calls != 2 {
		t.Errorf("main %+v", *l)
	}
}

// Only a commit marks the agent that does the branch's work; a push may be
// of another ref.
func TestMarksTheCallsThatCommit(t *testing.T) {
	tr := newTree(t)
	var rows []obj
	for i, command := range []string{"git commit -m fix", "git -C /tmp/w commit --amend", "git push origin other-branch", "git log"} {
		rows = append(rows, assistant(i, fmt.Sprint("msg_c", i), tok{input: 1, output: 1}, ro{content: bashCall(fmt.Sprint("toolu_c", i), command)}))
	}
	tx, err := tr.env.transcript(tr.write(worktreeDir, "c1.jsonl", rows, nil), testBranch)
	if err != nil {
		t.Fatal(err)
	}
	var got []bool
	for _, r := range tx.Rows {
		got = append(got, r.Commits)
	}
	if want := []bool{true, true, false, false}; !reflect.DeepEqual(got, want) {
		t.Errorf("commits %v", got)
	}
}

func TestMarksTheCallsThatWait(t *testing.T) {
	tr := newTree(t)
	calls := []struct {
		name  string
		input obj
	}{
		{"ScheduleWakeup", obj{}}, {"Bash", obj{"command": "gh pr checks 12 --watch --fail-fast"}},
		{"Bash", obj{"command": "gh run watch 99 --exit-status"}}, {"Bash", obj{"command": "bundle exec rspec"}},
		{"Bash", obj{"command": "for i in 1 2 3; do gh pr view 7 --json state && break; sleep 60; done"}},
		{"Bash", obj{"command": "timeout 540 sh -c 'until ruby load.rb; do sleep 60; done'"}},
		{"Bash", obj{"command": "for f in a b; do ruby test/$f.rb; done"}},
		{"Bash", obj{"command": "until gh pr view 7 --json state; do sleep 60s; done"}},
		{"Bash", obj{"command": "git commit -m \"fix: wait for CI\n\nthe poll; sleep 60 between checks\""}},
		{"Bash", obj{"command": "until gh pr view 7 --json state\ndo\n  sleep 60\ndone"}},
		{"Bash", obj{"command": "bash <<'SH'\nfor i in 1 2 3; do\n  ruby load.rb && break\n  sleep 60\ndone\nSH"}},
		{"Bash", obj{"command": "for f in a b; do ruby $f.rb; done\nsleep 30"}},
		{"Bash", obj{"command": "while true; do gh pr view 7 && break; sleep 5m; done"}},
		{"Bash", obj{"command": "for f in a b; do ruby $f.rb; sleep 5; done"}},
	}
	var rows []obj
	for i, c := range calls {
		rows = append(rows, assistant(i, fmt.Sprint("msg_w", i), tok{input: 1, output: 1},
			ro{content: []any{obj{"type": "tool_use", "id": fmt.Sprint("toolu_w", i), "name": c.name, "input": c.input}}}))
	}
	tx, err := tr.env.transcript(tr.write(worktreeDir, "w1.jsonl", rows, nil), testBranch)
	if err != nil {
		t.Fatal(err)
	}
	var got []bool
	for _, r := range tx.Rows {
		got = append(got, r.Waits)
	}
	want := []bool{true, true, true, false, true, true, false, true, false, true, true, false, true, false}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("waits\n got %v\nwant %v", got, want)
	}
}

func TestCountsCompactions(t *testing.T) {
	tr := newTree(t)
	tr.worktreeSession()
	if n := compactions(tr.pick(pickOpts{})); n != 1 {
		t.Errorf("compactions %d", n)
	}
}

// A validator resumed for a second pass answers twice in one transcript; a
// pass after the merge is not this PR's.
func TestCountsEachAnswerOfAResumedValidatorWithinTheWindow(t *testing.T) {
	tr := newTree(t)
	tr.write(worktreeDir, "r1.jsonl", []obj{assistant(1, "msg_r0", tok{input: 1, output: 1}, ro{content: spawnCall("toolu_r", "check")})}, nil)
	answer := func(minute int, id, text string) obj {
		return assistant(minute, id, tok{input: 1, output: 1}, ro{model: "claude-fable-5-1", content: textBlock(text)})
	}
	tr.write(worktreeDir, "r1/subagents/agent-r.jsonl", []obj{
		user(1, "Validate"), answer(2, "msg_a1", "Reading the diff; the PASS criteria first."),
		answer(3, "msg_a2", "**BLOCK**\n\nBlockers: …"), user(4, "Re-validate"),
		answer(5, "msg_a3", "**PASS WITH NOTES**\n\nNotes: …"), user(30, "Again, after the merge"),
		answer(31, "msg_a4", "**PASS**"),
	}, obj{"agentType": "flow:fable-validator", "toolUseId": "toolu_r"})
	if got := verdicts(tr.pick(pickOpts{till: at(t, 10)})); !reflect.DeepEqual(got, []string{"BLOCK", "PASS WITH NOTES"}) {
		t.Errorf("verdicts %q", got)
	}
}

// A validator answers with its mode on the line after the verdict: a full
// read first, then delta re-runs; an answer without a Mode line was full.
func TestCountsFullAndDeltaPassesApart(t *testing.T) {
	tr := newTree(t)
	tr.write(worktreeDir, "m1.jsonl", []obj{assistant(1, "msg_m0", tok{input: 1, output: 1}, ro{content: spawnCall("toolu_m", "check")})}, nil)
	answer := func(minute int, id, text string) obj {
		return assistant(minute, id, tok{input: 1, output: 1}, ro{model: "claude-fable-5-1", content: textBlock(text)})
	}
	tr.write(worktreeDir, "m1/subagents/agent-m.jsonl", []obj{
		user(1, "Validate"), answer(2, "msg_b1", "**BLOCK**\nMode: full\n\nBlockers: …"),
		user(3, "Re-validate"), answer(4, "msg_b2", "**PASS WITH NOTES**\nMode: delta since abc1234\n"),
		user(5, "Again"), answer(6, "msg_b3", "**PASS**\n\nNo mode line."),
	}, obj{"agentType": "flow:fable-validator", "toolUseId": "toolu_m"})
	picked := tr.pick(pickOpts{till: at(t, 10)})
	if got := modes(picked); !reflect.DeepEqual(got, []string{"full", "delta", "full"}) {
		t.Errorf("modes %q", got)
	}
	data := report(t, tr.env, reportInput{branch: testBranch, picked: picked})
	act := asHash(data.Value("actual"))
	if n := act.Value("validation_passes"); n != int64(3) {
		t.Errorf("passes %v", n)
	}
	if m, _ := rubyJSON(act.Value("validation_modes")); m != `{"full":2,"delta":1}` {
		t.Errorf("modes %s", m)
	}
	section := render(t, data)
	if want := "| Validation passes | — | 3 (1 BLOCK · 1 PASS WITH NOTES · 1 PASS; 2 full · 1 delta) |"; !strings.Contains(section, want) {
		t.Errorf("section lacks %q:\n%s", want, section)
	}
}

func TestASessionGivenByItsFileNameOrPath(t *testing.T) {
	tr := newTree(t)
	other := "other"
	tr.write("-elsewhere", "f1.jsonl", []obj{assistant(1, "msg_f", tok{input: 1, output: 1}, ro{branch: &other})}, nil)
	for _, explicit := range [][]string{{"f1"}, {"f1.jsonl"}, {filepath.Join(tr.projects, "-elsewhere", "f1.jsonl")}} {
		tr.env = newEnv(tr.env.sys)
		calls := int64(0)
		for _, l := range TokenLines(tr.pick(pickOpts{explicit: explicit})) {
			calls += l.Calls
		}
		if calls != 1 {
			t.Errorf("%q: %d calls", explicit, calls)
		}
	}
}

func TestReportsActiveTimeAfterThePROpened(t *testing.T) {
	tr := newTree(t)
	tr.worktreeSession()
	pr := hashOf(t, `{"number":1,"createdAt":"`+ts(3)+`"}`)
	data := report(t, tr.env, reportInput{branch: testBranch, pr: pr, picked: tr.pick(pickOpts{})})
	act := asHash(data.Value("actual"))
	if b, a := act.Value("active_before_pr_hours"), act.Value("active_after_pr_hours"); b != 0.03 || a != 0.03 {
		t.Errorf("before %v after %v", b, a)
	}
	if text := timeText(act); !strings.Contains(text, "2 min of it before the PR opened and 2 min after") {
		t.Errorf("time text %q", text)
	}
}
