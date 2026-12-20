package corpus

import (
	"fmt"
	"strings"
	"time"
)

const (
	opus   = "claude-opus-5-5"
	fable  = "claude-fable-5-1"
	sonnet = "claude-sonnet-5-0"
	wt     = "projects/@SLUG@--claude-worktrees-issue-42/"
	own    = "projects/@SLUG@/"
)

type tree map[string]File

func (t tree) add(name, text string) tree {
	t[name] = File{Text: text}
	return t
}

func meta(agent, toolUse string) string {
	return JSON(O{"agentType": agent, "toolUseId": toolUse})
}

// base is the tree most cases run on: a worktree session with a validator,
// an advisor, a wait and a compaction; an orchestrator in the main
// checkout whose briefed agent commits; another clone of the repository
// and a different one; a session elsewhere named by a trailer, one too old
// for the floor; an explicit one; an unbranched one.
func base() tree {
	t := tree{}
	main := "main"
	t.add(wt+"s1.jsonl", Lines(
		User(0, "/flow:lfg 42", main),
		Asst(0, "msg_0", main, opus, Usage(1, 1000, 10)),
		User(1, "go", Branch),
		Asst(2, "msg_1", Branch, opus, Usage(2, 100, 20), Spawn("toolu_v1", "Validate issue #42")),
		Asst(2, "msg_1", Branch, opus, Usage(2, 100, 20)),
		Asst(4, "msg_2", Branch, opus, Usage(3, 200, 30, 5000, 700)),
		Asst(6, "msg_3", Branch, opus, Usage(4, 300, 40), Bash("toolu_w", "gh pr checks 5 --watch")),
		User(7, "checks passed", Branch),
		User(19, "ScheduleWakeup fired", Branch),
		Asst(20, "msg_4", Branch, opus, Usage(5, 400, 50), Bash("toolu_c", "git commit -m 'fix: the thing'")),
		O{"type": "user", "timestamp": TS(21), "gitBranch": Branch, "isCompactSummary": true, "message": O{"content": "summary"}},
		Asst(22, "msg_5", Branch, sonnet, Usage(6, 500, 60)),
		Asst(31, "msg_6", Branch, opus, Usage(7, 600, 70), Spawn("toolu_x", "unrelated")),
		Asst(33, "msg_7", Branch, "<synthetic>", Usage(1, 1, 1)),
	))
	partial := Asst(3, "msg_v1", Branch, fable, Usage(9, 900, 8))
	t.add(wt+"s1/subagents/agent-v1.jsonl", Lines(
		User(2, "Validate issue #42", Branch),
		partial,
		Asst(3, "msg_v1", Branch, fable, Usage(9, 900, 90, 300, 30), Text("**PASS WITH NOTES**\nMode: full\n\nRisks: …")),
		User(10, "Re-validate", Branch),
		Asst(12, "msg_v2", Branch, fable, Usage(9, 950, 40), Text("**BLOCK**\n**Mode:** delta since abc1234\n")),
		Asst(14, "msg_v3", Branch, fable, Usage(9, 960, 40), Text("PASS — the fix holds")),
	)).add(wt+"s1/subagents/agent-v1.meta.json", meta("flow:fable-validator", "toolu_v1"))
	t.add(wt+"s1/subagents/agent-other.jsonl", Lines(
		User(5, "Something else entirely", main),
		Asst(6, "msg_o1", main, opus, Usage(1, 1, 1)),
	)).add(wt+"s1/subagents/agent-other.meta.json", meta("Explore", "toolu_unrelated"))

	t.add(own+"o1.jsonl", Lines(
		O{"type": "bridge-session", "bridgeSessionId": "cse_01ORCH"},
		User(40, "/flow:follow-through 42", main),
		Asst(40, "msg_orch", main, opus, Usage(1, 50_000, 500), Spawn("toolu_ft", "branch "+Branch)),
		Asst(45, "msg_orch2", main, opus, Usage(1, 50_000, 500), Spawn("toolu_dry", "dry run")),
	))
	t.add(own+"o1/subagents/agent-dry.jsonl", Lines(
		User(45, "Dry-run the next epic", main),
		Asst(46, "msg_dry", main, opus, Usage(1, 1, 1)),
	)).add(own+"o1/subagents/agent-dry.meta.json", meta("general-purpose", "toolu_dry"))
	t.add(own+"o1/subagents/agent-ft.jsonl", Lines(
		User(41, "You are running issue #42.\nYour worktree: @ROOT@/repo/.claude/worktrees/follow-42 (branch "+Branch+")", main),
		Asst(42, "msg_ft1", main, opus, Usage(1, 400, 50), Spawn("toolu_nested", "Validate")),
		Asst(45, "msg_ft2", main, opus, Usage(1, 400, 50), Bash("toolu_c2", "git -C @ROOT@/repo/.claude/worktrees/follow-42 commit -m fix")),
		Asst(47, "msg_ft3", main, opus, Usage(1, 400, 50), Bash("toolu_p", "for i in 1 2 3; do\n  gh pr view 5 && break\n  sleep 60\ndone")),
		User(52, "polled", main),
		Asst(53, "msg_ft4", main, opus, Usage(1, 400, 50)),
	)).add(own+"o1/subagents/agent-ft.meta.json", meta("general-purpose", "toolu_ft"))
	t.add(own+"o1/subagents/agent-nested.jsonl", Lines(
		User(43, "Validate issue #42", main),
		Asst(44, "msg_n1", main, fable, Usage(1, 10, 5), Text("**BLOCK**\n\nBlockers: …")),
	)).add(own+"o1/subagents/agent-nested.meta.json", meta("flow:fable-validator", "toolu_nested"))

	sib := Asst(25, "msg_sib", Branch, opus, Usage(2, 20, 2))
	sib["cwd"] = "@ROOT@/clones/acme-2"
	t.add("projects/@SLUG@-2/sib.jsonl", Lines(sib))
	other := Asst(26, "msg_oth", Branch, opus, Usage(3, 30, 3))
	other["cwd"] = "@ROOT@/clones/acme2"
	t.add("projects/@SLUG@2/oth.jsonl", Lines(other))

	t.add("projects/-elsewhere/t1.jsonl", Lines(
		O{"type": "bridge-session", "bridgeSessionId": "cse_01ABC"},
		User(0, "unrelated work before", "other"),
		Asst(1, "msg_t0", "other", opus, Usage(1, 1, 1)),
		User(2, "git switch -c "+Branch, "other"),
		Asst(3, "msg_t1", "other", opus, Usage(7, 70, 700)),
	))
	t["projects/-old/t2.jsonl"] = File{Text: Lines(
		O{"type": "bridge-session", "bridgeSessionId": "cse_01ABC"},
		User(0, "git switch "+Branch, "other"),
		Asst(1, "msg_old", "other", opus, Usage(9, 9, 9)),
	), MTime: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	t.add("projects/-elsewhere/e1.jsonl", Lines(
		Asst(1, "msg_e0", "other", opus, Usage(1, 0, 1)),
		Asst(20, "msg_e1", "other", opus, Usage(2, 0, 2)),
	))
	nb := Asst(1, "msg_nb", "", opus, Usage(1, 0, 1), Bash("toolu_nb", "git switch "+Branch))
	delete(nb, "gitBranch")
	t.add(own+"nb.jsonl", Lines(nb))
	return t
}

// weird is base with lines Ruby skips or reads oddly: invalid UTF-8, no
// JSON, JSON that is no object, a timestamp that is no string, a stamp
// with an offset, ids that are numbers, a non-ASCII text around the branch,
// a .meta.json that is null, a string or unparseable.
func weird() tree {
	t := base()
	t.add(wt+"x9.jsonl", Lines(
		"\xff\xfe not json\n", "null\n", "[1,2]\n", `{"type":"user","timestamp":12345}`+"\n",
		`{"type":"assistant","timestamp":"2026-10-18T12:00:00+02:00","gitBranch":"`+Branch+`","message":{"id":7,"model":"`+opus+`","usage":{"input_tokens":"12abc","output_tokens":3.9,"cache_read_input_tokens":null},"content":"plain text"}}`+"\n",
		`{"type":"assistant","timestamp":"2026-10-18T10:05:30Z","gitBranch":"`+Branch+`","message":{"id":7.0,"model":"`+opus+`","usage":{"input_tokens":1,"output_tokens":2},"content":[{"type":"text","text":["a",["b"],null,3]}]}}`+"\n",
		User(8, "é"+Branch+"é — "+Branch+"\u2028done", Branch),
		Asst(9, "msg_x9", Branch, opus, Usage(1, 2, 3), Bash("toolu_é", "until gh pr view 5; do sleep 1m; done"),
			Bash("toolu_é2", "gh\u00e9 run watch"), Text("ok")),
		`{"type":"assistant","timestamp":"2026-10-18T10:09:30.5Z","gitBranch":"`+Branch+`","uuid":"u1","message":{"model":"`+opus+`","usage":{"input_tokens":1,"output_tokens":1}}}`+"\n",
	))
	t.add(wt+"x9/subagents/agent-null.jsonl", Lines(User(8, "Validate "+Branch, Branch), Asst(9, "msg_mn", Branch, fable, Usage(1, 1, 1))))
	t.add(wt+"x9/subagents/agent-null.meta.json", "null")
	t.add(wt+"x9/subagents/agent-str.jsonl", Lines(User(8, "Check "+Branch, Branch), Asst(9, "msg_ms", Branch, fable, Usage(1, 1, 1))))
	t.add(wt+"x9/subagents/agent-str.meta.json", `"an agentType here"`)
	t.add(wt+"x9/subagents/agent-bad.jsonl", Lines(User(8, "Look at "+Branch, Branch), Asst(9, "msg_mb", Branch, fable, Usage(1, 1, 1))))
	t.add(wt+"x9/subagents/agent-bad.meta.json", "{not json")
	return t
}

// big is base with one transcript line over a megabyte.
func big() tree {
	t := base()
	t.add(wt+"big.jsonl", Lines(Asst(8, "msg_big", Branch, opus, Usage(1, 1, 1), Text(strings.Repeat("x", 1_200_000)+" "+Branch))))
	return t
}

// metaCrash is base with a picked agent whose .meta.json Ruby cannot index.
func metaCrash(text string) func() tree {
	return func() tree {
		t := base()
		t.add(wt+"s1/subagents/agent-z.jsonl", Lines(User(8, "Validate "+Branch, Branch), Asst(9, "msg_z", Branch, fable, Usage(1, 1, 1))))
		t.add(wt+"s1/subagents/agent-z.meta.json", text)
		return t
	}
}

// infinite is base with a session line whose token count JSON reads as an
// infinite Float: Ruby's to_i raises FloatDomainError on it.
func infinite(count string) func() tree {
	return func() tree {
		t := base()
		t.add(wt+"inf.jsonl", `{"type":"assistant","timestamp":"2026-10-18T10:06:00Z","gitBranch":"`+Branch+
			`","message":{"id":"msg_inf","model":"`+opus+`","usage":{"input_tokens":1,"output_tokens":`+count+`}}}`+"\n")
		return t
	}
}

// files is base with estimate files beside it.
func files() tree {
	t := base()
	t.add("plan.md", "# Plan\n\n## Estimate\n\n| | Estimate |\n|---|---|\n| Size | S |\n| Active time | 30–90 min |\n"+
		"| Validation passes | 1–2 |\n| Review rounds | ~1 |\n| Files | 3-5 |\n")
	t.add("repo/implementation-notes.md", "Started: 2026-10-18T10:00:00Z (#42)\n\n## Estimate\n\n| | Estimate |\n|---|---|\n"+
		"| Active time | 45 min–1.5 h |\n| Size | XS |\n| Size | M |\n| Files | 8–5 |\n\n## Log\n")
	t.add("noest.md", "# Nothing here\n")
	return t
}

func empty() tree { return tree{} }

// --- git and gh ---------------------------------------------------------------

const prFields = "number,url,state,createdAt,mergedAt,closedAt,headRefName,baseRefName,additions,deletions," +
	"changedFiles,commits,closingIssuesReferences,body"

func gh(out string, code int, argv ...string) Stub {
	return Stub{Argv: append([]string{"gh"}, argv...), Out: out, Code: code}
}

func git(out string, code int, argv ...string) Stub {
	return Stub{Argv: append([]string{"git"}, argv...), Out: out, Code: code}
}

func commit(headline, body, date string) O {
	return O{"messageHeadline": headline, "messageBody": body, "authoredDate": date}
}

// dataComment is a data comment as the Ruby script writes it, carrying an
// estimate.
const dataComment = `<!-- flow:effort {"v":1,"branch":"x","pr":6,"measured_at":"2026-10-19T00:00:00Z","estimate":{"active_hours":[0.5,1.5],"size":"S","files":[4,9],"review_rounds":[1.0,2.0],"source":"plan #41"},"estimate_source":"plan #41","actual":{}} -->`

func prs() []Stub {
	body5 := "## Summary\n\nFixes it.\n\nClaude-Session: https://claude.ai/code/session_01ABC\n\n## Deviations & judgment calls\n\n- a choice\n\n" +
		"### Harness problems\n- wait: CI queue — waited\n- `rate-limit`: validator — parked\n- note: not a kind\n"
	pr5 := O{"number": 5, "url": "https://github.com/o/r/pull/5", "state": "MERGED", "createdAt": TS(15), "mergedAt": TS(50),
		"closedAt": TS(50), "headRefName": Branch, "baseRefName": "main", "additions": 120, "deletions": 7, "changedFiles": 6,
		"commits": []any{commit("fix: the thing", "why\n\nClaude-Session: https://claude.ai/code/session_01ORCH", "2026-10-18T10:20:00Z"),
			commit("Merge branch 'main' into "+Branch, "", "2026-10-18T10:30:00Z"),
			commit("Merge remote-tracking branch 'origin/main'", "", "2026-10-18T10:31:00Z")},
		"closingIssuesReferences": []any{O{"number": 42}, O{"number": 43}}, "body": body5}
	pr6 := O{"number": 6, "url": "https://github.com/o/r/pull/6", "state": "OPEN", "createdAt": TS(5), "mergedAt": nil,
		"closedAt": nil, "headRefName": Branch, "baseRefName": "dev", "additions": 0, "deletions": 0, "changedFiles": 0,
		"commits": []any{}, "closingIssuesReferences": []any{},
		"body": "## Summary\n\n## Effort & cost\n\n<!-- flow:effort:start -->\nold\n" + dataComment + "\n<!-- flow:effort:end -->\n\nprose\n"}
	pr7 := O{"number": 7, "url": "https://example.com/o/r/7", "state": "CLOSED", "createdAt": "bad", "mergedAt": "",
		"closedAt": TS(20), "headRefName": Branch, "baseRefName": nil, "additions": nil, "deletions": nil, "changedFiles": nil,
		"commits": []any{commit("one", "", "not a date")}, "closingIssuesReferences": []any{O{"number": 7}}, "body": nil}
	pr10 := O{"number": 10, "url": "https://github.com/o/r/pull/10", "headRefName": "", "body": ""}
	pr11 := O{"number": 11, "url": "https://github.com/o/r/pull/11", "headRefName": "feat/other", "baseRefName": "main",
		"createdAt": TS(1), "commits": []any{}, "additions": 1, "deletions": 1, "changedFiles": 1,
		"body": "<!-- flow:effort {\"estimate\":{\"size\":\"XXL\"}} -->"}
	// gh never sends a commit that is a string; Ruby reads one with String#[].
	pr13 := O{"number": 13, "url": "https://github.com/o/r/pull/13", "headRefName": Branch, "baseRefName": "main",
		"createdAt": TS(1), "commits": []any{"has messageBody, authoredDate and messageHeadline", "plain"}, "body": ""}
	pr14 := O{"number": 14, "url": "https://github.com/o/r/pull/14", "headRefName": Branch, "commits": "abc", "body": "",
		"closingIssuesReferences": []any{"the number", "issue 17"}}
	issue42 := O{"body": "## Plan\n\n## Estimate\n\n| | Estimate |\n|---|---|\n| Size | M |\n| Active time | 2–4 h |\n",
		"comments": []any{O{"body": "no table"}, O{"body": "## Estimate\n| Active time | 1–2 h |\n| Review rounds | 1 to 3 |\n| Size | L |"},
			O{"body": "later, no table"}}}
	issue7 := O{"body": "## Estimate\n| Validation passes | 2–3 |\n| Files | ~6 |\n", "comments": []any{}}
	var stubs []Stub
	for _, repo := range [][]string{nil, {"--repo", "o/r"}} {
		view := func(n string, out string, code int) Stub {
			return gh(out, code, append(append([]string{"pr", "view", n}, repo...), "--json", prFields)...)
		}
		stubs = append(stubs, view("5", JSON(pr5), 0), view("6", JSON(pr6), 0), view("7", JSON(pr7), 0),
			view("8", "", 1), view("9", "not json", 0), view("10", JSON(pr10), 0), view("11", JSON(pr11), 0), view("12", "[1]", 0),
			view("13", JSON(pr13), 0), view("14", JSON(pr14), 0))
		body := func(n, text string, code int) Stub {
			return gh(text, code, append(append([]string{"pr", "view", n}, repo...), "--json", "body")...)
		}
		edit := func(n string, code int) Stub {
			return gh("https://github.com/o/r/pull/"+n+"\n", code, append(append([]string{"pr", "edit", n}, repo...), "--body-file", "-")...)
		}
		stubs = append(stubs, body("5", JSON(O{"body": body5}), 0), body("6", JSON(O{"body": pr6["body"]}), 0),
			body("7", "", 1), body("11", JSON(O{"body": nil}), 0), edit("5", 0), edit("6", 1), edit("11", 0))
		issue := func(n string, out string) Stub {
			return gh(out, 0, append(append([]string{"issue", "view", n}, repo...), "--json", "body,comments")...)
		}
		stubs = append(stubs, issue("42", JSON(issue42)), issue("7", JSON(issue7)), issue("16", "{}"),
			issue("17", JSON(O{"comments": []any{O{"body": "## Estimate\n| Size | S |"}, "a body, no table"}})),
			issue("number", JSON(O{"body": "## Estimate\n| Size | L |"})))
	}
	for _, n := range []string{"5", "6", "10", "11"} {
		stubs = append(stubs, gh("abc\ndef\nabc\n", 0, "api", "--paginate", "repos/o/r/pulls/"+n+"/reviews", "--jq", ".[].commit_id"))
	}
	threads := map[string]string{"5": "7\n", "6": "null\n", "10": "0\n", "11": " 3 \n"}
	for n, out := range threads {
		stubs = append(stubs, gh(out, 0, "api", "graphql", "-f", "query="+threadsQuery, "-f", "owner=o", "-f", "name=r",
			"-F", "number="+n, "--jq", ".data.repository.pullRequest.reviewThreads.totalCount"))
	}
	return stubs
}

const threadsQuery = "query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) " +
	"{ pullRequest(number: $number) { reviewThreads { totalCount } } } }"

// gits are the repository's answers: its common dir, its branch, its
// commits and diff against origin/main and origin/dev, the origins.
func gits(branch string, rootOK bool) []Stub {
	log := "fix: one\x1fthe why\n\nClaude-Session: https://claude.ai/code/session_01ABC\x1f2026-10-18T10:20:00+02:00\x1e\n" +
		"Merge branch 'main'\x1f\x1f2026-10-18T10:40:00Z\x1e\n" + "only a headline\x1e\n"
	stubs := []Stub{
		git(branch+"\n", 0, "branch", "--show-current"),
		git(log, 0, "log", "--format=%s%x1f%b%x1f%aI%x1e", "origin/main..HEAD"),
		git("", 0, "log", "--format=%s%x1f%b%x1f%aI%x1e", "origin/dev..HEAD"),
		git(" 3 files changed, 10 insertions(+), 2 deletions(-)\n", 0, "diff", "--shortstat", "origin/main...HEAD"),
		git(" 1 file changed, 1 deletion(-)\n", 0, "diff", "--shortstat", "origin/dev...HEAD"),
		git("git@github.com:o/r.git\n", 0, "config", "--get", "remote.origin.url"),
		git("https://github.com/O/r\n", 0, "-C", "@ROOT@/clones/acme-2", "config", "--get", "remote.origin.url"),
		git("git@github.com:o/r2.git\n", 0, "-C", "@ROOT@/clones/acme2", "config", "--get", "remote.origin.url"),
	}
	if rootOK {
		stubs = append(stubs, git("@ROOT@/repo/.git\n", 0, "rev-parse", "--path-format=absolute", "--git-common-dir"))
	} else {
		stubs = append(stubs, git("", 128, "rev-parse", "--path-format=absolute", "--git-common-dir"),
			git("@ROOT@/repo\n", 0, "rev-parse", "--show-toplevel"))
	}
	return stubs
}

// --- the cases ----------------------------------------------------------------

type treeSet struct {
	name string
	make func() tree
}

var argSets = [][]string{
	{}, {"--json"}, {"--pr", "5"}, {"--pr", "5", "--json"}, {"5", "--write"}, {"#6", "--write"}, {"PR6", "--json"},
	{"7"}, {"7", "--json"}, {"8"}, {"9"}, {"10"}, {"11"}, {"11", "--write"}, {"12"}, {"13", "--json"}, {"14"}, {"--issue", "17", "--json"}, {"--pr", "5", "--repo", "o/r", "--json"},
	{"6", "--repo", "o/r", "--write"}, {"--branch", "feat/other"}, {"--branch", "", "--json"}, {"--base", "dev", "--json"},
	{"--issue", "42", "--json"}, {"--issue", "0x10"}, {"--issue", "7", "--pr", "5"},
	{"--session", "e1", "--since", "2026-10-18T10:10:00Z", "--json"}, {"--session", "e1", "--json"},
	{"--session", "e1.jsonl", "--session", "cse_01WORK"}, {"--session", "session_01ABC", "--json"},
	{"--session", "@ROOT@/projects/-elsewhere/e1.jsonl"}, {"--session", "nope"},
	{"--session", "@ROOT@/projects/-elsewhere/e1.jsonl", "--session", "/@ROOT@/projects/-elsewhere/e1.jsonl", "--json"},
	{"--since", "2026-10-18T10:03:00Z", "--until", "2026-10-18T10:30:00Z", "--json"}, {"--since", "2026-10-18", "--json"},
	{"--until", "2026-10-18 10:10", "--json"}, {"--since", "2026-10-18T12:05:00+02:00", "5", "--json"},
	{"--since", "2026-10-18T12:05:00+0200", "--json"}, {"--until", "2026-10-18 12:20+02", "--json"},
	{"--until", "2026-10-18T10:20:00.5Z"}, {"--since", "yesterday"}, {"--until", "2026-13-45"}, {"--since", "2026-10-18 25:00"},
	{"--estimate", "@ROOT@/plan.md"}, {"--estimate", "implementation-notes.md", "--json"}, {"--estimate", "@ROOT@/noest.md", "5"},
	{"--estimate", "@ROOT@/missing.md", "6"}, {"--estimate", "@ROOT@/plan.md", "6", "--write"},
	{"-h"}, {"--help"}, {"--version"}, {"-jw", "5"}, {"-wj"}, {"--json=1"}, {"-j=1"}, {"--s", "1"}, {"-s", "x"},
	{"570", "571"}, {"--pr", "x"}, {"--pr", "5", "--pr", "x"}, {"--issue", "x"}, {"--bogus"}, {"--pr"}, {"--sess=e1", "--js"},
	{"--pr=5", "--json"}, {"-p5", "-j"}, {"-j", "--", "5"}, {"--write"}, {"--since=yesterday", "-h"}, {"-h", "--since=yesterday"},
	{"-jx"}, {"--pr", "#5", "--j"}, {"--branch", Branch, "--base", "main"}, {"--branch", "feat/x-2"},
}

// All is every case.
func All() []Case {
	trees := []treeSet{{"base", base}, {"weird", weird}, {"files", files}, {"empty", empty}}
	var cases []Case
	add := func(name string, t tree, stubs []Stub, env map[string]string, dirs []string, args ...string) {
		cases = append(cases, Case{Name: name, Files: map[string]File(t), Stubs: stubs, Env: env,
			Dirs: append([]string{"clones/acme-2", "clones/acme2"}, dirs...), Args: args})
	}
	stubs := append(prs(), gits(Branch, true)...)
	for _, ts := range trees {
		for i, args := range argSets {
			add(fmt.Sprintf("%s/%02d", ts.name, i), ts.make(), stubs, nil, nil, args...)
		}
	}
	// A worktree's repo root comes from --show-toplevel when the common dir
	// is unknown; no branch to measure; another TZ for a zoneless --since.
	for i, args := range [][]string{{}, {"--json"}, {"5", "--json"}} {
		add(fmt.Sprintf("toplevel/%d", i), base(), append(prs(), gits(Branch, false)...), nil, nil, args...)
		add(fmt.Sprintf("nobranch/%d", i), base(), append(prs(), gits("", true)...), nil, nil, args...)
	}
	for i, args := range [][]string{{"--since", "2026-10-18 12:05", "--json"}, {"--until", "2026-10-18T12:20", "--json"},
		{"--since", "2026-10-18", "--until", "2026-10-19"}, {"5", "--since", "2026-10-18T12:02:00"}} {
		add(fmt.Sprintf("stockholm/%d", i), base(), stubs, map[string]string{"TZ": "Europe/Stockholm"}, nil, args...)
	}
	for i, args := range [][]string{{"--json"}, {"5"}} {
		add(fmt.Sprintf("big/%d", i), big(), stubs, nil, nil, args...)
	}
	for _, text := range []string{"false", "5", "[1]", "true", "1.5", `{"agentType":false}`, `{"agentType":7}`} {
		add("meta/"+text, metaCrash(text)(), stubs, nil, nil, "--json")
	}
	for _, count := range []string{"1e400", "-1e400"} {
		add("inf/"+count, infinite(count)(), stubs, nil, nil, "--json")
	}
	// A branch that is not ASCII: Ruby raises on a transcript that is not
	// ASCII either, and reads one that is.
	add("nonascii/0", base(), stubs, nil, nil, "--branch", "fix-é", "--json")
	ascii := tree{own + "a.jsonl": {Text: Lines(Asst(1, "m", "fix-é", opus, Usage(1, 1, 1)))}}
	ascii[own+"a.jsonl"] = File{Text: strings.ReplaceAll(ascii[own+"a.jsonl"].Text, "é", `\u00e9`)}
	add("nonascii/1", ascii, stubs, nil, nil, "--branch", "fix-é", "--json")
	// POSIXLY_CORRECT: OptionParser stops at the first argument that is no
	// option.
	for i, args := range [][]string{{"5", "--write"}, {"--json", "5", "--write"}, {"--json", "5"}, {"-h", "5"}} {
		add(fmt.Sprintf("posix/%d", i), base(), stubs, map[string]string{"POSIXLY_CORRECT": "1"}, nil, args...)
	}
	// A projects directory given with a trailing slash, and another HOME.
	add("projects-slash", base(), stubs, map[string]string{"CLAUDE_PROJECTS_DIR": "@ROOT@/projects/"}, nil, "--json")
	add("config-dir", base(), stubs, map[string]string{"CLAUDE_PROJECTS_DIR": "", "CLAUDE_CONFIG_DIR": "@ROOT@"}, nil, "--json")
	return cases
}
