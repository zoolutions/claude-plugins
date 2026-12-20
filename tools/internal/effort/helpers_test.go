package effort

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// The helpers of test/effort_test.rb: a fake transcript tree in a temporary
// directory, written as Claude Code writes it.

const (
	testBranch = "issue-42-fix-the-thing"
	testRepo   = "/work/acme"
)

type obj = map[string]any

type tree struct {
	t        *testing.T
	projects string
	env      *env
}

func newTree(t *testing.T) *tree {
	t.Helper()
	return &tree{t: t, projects: t.TempDir(), env: newEnv(sys.Real{})}
}

func ts(minute int) string { return fmt.Sprintf("2026-10-18T10:%02d:00.000Z", minute) }

func at(t *testing.T, minute int) *time.Time {
	t.Helper()
	v, ok := ParseISO8601(ts(minute), rubyish.Zone{})
	if !ok {
		t.Fatalf("bad stamp %d", minute)
	}
	return &v
}

type tok struct {
	input, read, output, write int
	advisor                    obj
}

func usageOf(k tok) obj {
	iterations := []any{obj{"type": "message", "input_tokens": k.input, "cache_read_input_tokens": k.read,
		"cache_creation_input_tokens": k.write, "output_tokens": k.output}}
	if k.advisor != nil {
		adv := obj{"type": "advisor_message", "model": "claude-fable-5-1", "cache_read_input_tokens": 0,
			"cache_creation_input_tokens": 0}
		for key, v := range k.advisor {
			adv[key] = v
		}
		iterations = append(iterations, adv)
	}
	return obj{"input_tokens": k.input, "cache_read_input_tokens": k.read, "cache_creation_input_tokens": k.write,
		"output_tokens": k.output, "iterations": iterations}
}

// row options: branch, model, content.
type ro struct {
	branch  *string
	model   string
	content []any
}

func str(s string) *string { return &s }

func assistant(minute int, id string, k tok, o ro) obj {
	branch := testBranch
	if o.branch != nil {
		branch = *o.branch
	}
	model := o.model
	if model == "" {
		model = "claude-opus-5-5"
	}
	content := o.content
	if content == nil {
		content = []any{}
	}
	return obj{"type": "assistant", "timestamp": ts(minute), "gitBranch": branch,
		"message": obj{"id": id, "model": model, "usage": usageOf(k), "content": content}}
}

func user(minute int, text string, branch ...string) obj {
	b := testBranch
	if len(branch) > 0 {
		b = branch[0]
	}
	return obj{"type": "user", "timestamp": ts(minute), "gitBranch": b, "message": obj{"content": text}}
}

func spawnCall(id string, prompt string) []any {
	return []any{obj{"type": "tool_use", "id": id, "name": "Agent", "input": obj{"prompt": prompt}}}
}

func bashCall(id, command string) []any {
	return []any{obj{"type": "tool_use", "id": id, "name": "Bash", "input": obj{"command": command}}}
}

func textBlock(text string) []any { return []any{obj{"type": "text", "text": text}} }

// write writes rows as JSON lines under projects/dir/name, and the meta
// beside it.
func (tr *tree) write(dir, name string, rows []obj, meta obj) string {
	tr.t.Helper()
	path := filepath.Join(tr.projects, dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		tr.t.Fatal(err)
	}
	var lines []string
	for _, r := range rows {
		lines = append(lines, marshal(tr.t, r))
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		tr.t.Fatal(err)
	}
	if meta != nil {
		if err := os.WriteFile(strings.TrimSuffix(path, ".jsonl")+".meta.json", []byte(marshal(tr.t, meta)), 0o644); err != nil {
			tr.t.Fatal(err)
		}
	}
	return path
}

// marshal is JSON.generate as far as these rows go: no HTML escaping.
func marshal(t *testing.T, v any) string {
	t.Helper()
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(sb.String(), "\n")
}

var worktreeDir = slug(testRepo) + "--claude-worktrees-issue-42"

// worktreeSession is a session in a worktree of the repository, on the
// branch: two content blocks of one message, one call with an advisor
// consultation, a validator it spawned, an unrelated agent, and rows from
// before the branch existed.
func (tr *tree) worktreeSession() {
	main := "main"
	tr.write(worktreeDir, "s1.jsonl", []obj{
		user(0, "/flow:lfg 42", "main"),
		assistant(0, "msg_0", tok{input: 1, read: 1000, output: 10}, ro{branch: &main}),
		user(1, "go"),
		assistant(2, "msg_1", tok{input: 2, read: 100, output: 20}, ro{content: spawnCall("toolu_v1", "")}),
		assistant(2, "msg_1", tok{input: 2, read: 100, output: 20}, ro{}),
		assistant(4, "msg_2", tok{input: 3, read: 200, output: 30, advisor: obj{"input_tokens": 5000, "output_tokens": 700}}, ro{}),
		assistant(30, "msg_3", tok{input: 4, read: 300, output: 40}, ro{content: spawnCall("toolu_x", "")}),
		{"type": "user", "timestamp": ts(31), "gitBranch": testBranch, "isCompactSummary": true, "message": obj{"content": "summary"}},
	}, nil)
	partial := assistant(3, "msg_v1", tok{input: 9, read: 900, output: 8}, ro{model: "claude-fable-5-1"})
	delete(partial["message"].(obj)["usage"].(obj), "iterations")
	tr.write(worktreeDir, "s1/subagents/agent-v1.jsonl", []obj{
		user(2, "Validate issue #42"),
		partial,
		assistant(3, "msg_v1", tok{input: 9, read: 900, output: 90, advisor: obj{"input_tokens": 300, "output_tokens": 30}},
			ro{model: "claude-fable-5-1", content: textBlock("**PASS WITH NOTES**\n\nRisks: …")}),
	}, obj{"agentType": "flow:fable-validator", "toolUseId": "toolu_v1"})
	tr.write(worktreeDir, "s1/subagents/agent-other.jsonl", []obj{
		user(5, "Something else entirely", "main"),
		assistant(6, "msg_o1", tok{input: 1, read: 1, output: 1}, ro{branch: &main}),
	}, obj{"agentType": "Explore", "toolUseId": "toolu_unrelated"})
}

// orchestratorSession is an orchestrator in the main checkout: its rows
// record its own branch; the agent it briefed names this branch, and that
// agent's validator follows it.
func (tr *tree) orchestratorSession() {
	dir := slug(testRepo)
	main := "main"
	brief := []any{obj{"type": "tool_use", "id": "toolu_ft", "name": "Agent", "input": obj{"prompt": "branch " + testBranch}}}
	tr.write(dir, "o1.jsonl", []obj{
		{"type": "bridge-session", "bridgeSessionId": "cse_01ORCH"},
		user(40, "/flow:follow-through 42", "main"),
		assistant(40, "msg_orch", tok{input: 1, read: 50_000, output: 500}, ro{branch: &main, content: brief}),
		assistant(45, "msg_orch2", tok{input: 1, read: 50_000, output: 500}, ro{branch: &main, content: spawnCall("toolu_dry", "")}),
	}, nil)
	tr.write(dir, "o1/subagents/agent-dry.jsonl", []obj{
		user(45, "Dry-run the next epic", "main"),
		assistant(46, "msg_dry", tok{input: 1, read: 1, output: 1}, ro{branch: &main}),
	}, obj{"agentType": "general-purpose", "toolUseId": "toolu_dry"})
	tr.write(dir, "o1/subagents/agent-ft.jsonl", []obj{
		user(41, "You are running issue #42.\nYour worktree: "+testRepo+"/.claude/worktrees/follow-42 (branch "+testBranch+")", "main"),
		assistant(42, "msg_ft1", tok{input: 1, read: 400, output: 50}, ro{branch: &main, content: spawnCall("toolu_nested", "")}),
		assistant(45, "msg_ft2", tok{input: 1, read: 400, output: 50}, ro{branch: &main,
			content: bashCall("toolu_c", "git -C "+testRepo+"/.claude/worktrees/follow-42 commit -m fix")}),
	}, obj{"agentType": "general-purpose", "toolUseId": "toolu_ft"})
	tr.write(dir, "o1/subagents/agent-nested.jsonl", []obj{
		user(43, "Validate issue #42", "main"),
		assistant(44, "msg_n1", tok{input: 1, read: 10, output: 5}, ro{branch: &main, model: "claude-fable-5-1",
			content: textBlock("**BLOCK**\n\nBlockers: …")}),
	}, obj{"agentType": "flow:fable-validator", "toolUseId": "toolu_nested"})
}

type pickOpts struct {
	bridgeIDs, explicit []string
	floor               *time.Time
	since, till         *time.Time
	sameRepo            SameRepo
}

func (tr *tree) find(o pickOpts) *Found {
	tr.t.Helper()
	same := o.sameRepo
	if same == nil {
		same = func(string) (bool, error) { return false, nil }
	}
	found, err := tr.env.FindSessions(SessionQuery{Projects: tr.projects, RepoRoot: testRepo, Branch: testBranch,
		BridgeIDs: o.bridgeIDs, Explicit: o.explicit, Floor: o.floor, SameRepo: same})
	if err != nil {
		tr.t.Fatal(err)
	}
	return found
}

func (tr *tree) pick(o pickOpts) []Picked {
	tr.t.Helper()
	picked, err := tr.env.Pick(tr.find(o), testBranch, Window{Since: o.since, Till: o.till})
	if err != nil {
		tr.t.Fatal(err)
	}
	return picked
}

func roles(picked []Picked) []string {
	var out []string
	for _, p := range picked {
		out = append(out, p.Role)
	}
	return out
}

// line is lines.fetch([role, model]).
func line(t *testing.T, lines []*TokenLine, role, model string) *TokenLine {
	t.Helper()
	for _, l := range lines {
		if l.Role == role && isString(l.Model, model) {
			return l
		}
	}
	t.Fatalf("no token line %s %s", role, model)
	return nil
}

func hasLine(lines []*TokenLine, role, model string) bool {
	for _, l := range lines {
		if l.Role == role && isString(l.Model, model) {
			return true
		}
	}
	return false
}
