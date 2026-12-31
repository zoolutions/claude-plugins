package cleanup

import (
	"testing"
	"time"
)

func str(s string) *string { return &s }
func num(n int64) *int64   { return &n }

func golden() []*item {
	trees := "/code/acme/app/.claude/worktrees/"
	return []*item{
		{Class: "unregistered", Path: trees + "old", Repo: "/code/acme/app", Reasons: []string{"git does not know it"}},
		{Class: "keep", Path: trees + "fix-d", Idle: num(7200), Reasons: []string{"3 uncommitted or untracked files"}},
		{Class: "ask", Token: "90ad3e11c4b8", Path: "/code/acme/app-spike", Idle: num(5 * 86400),
			Reasons: []string{"no merged PR", "outside the automatic folders"}},
		{Class: "gone", Path: "/cache/scratch/1/fix-c", Reasons: []string{"directory is gone; record holds branch fix-c", goneNote}},
		{Class: "safe", Path: trees + "fix-a", Repo: "/code/acme/app", Branch: str("fix-a"), Head: str(head), Idle: num(3 * 86400),
			SizeKB: num(2048), PR: &prInfo{Number: 12, State: "MERGED", Base: "main"},
			Reasons: []string{"PR #12 merged into main; HEAD is its head"}},
		{Class: "ask", Token: "4f1c09ab77d2", Path: trees + "fix-b", Idle: num(23 * 3600), Reasons: []string{"ignored files: .env.local, tmp/a\nb"},
			Ignored: []ignoredFile{{Path: ".env.local", Size: 3, Mtime: time.Date(2026, 12, 1, 1, 2, 3, 0, time.UTC)}}, Setup: str("bin/teardown")},
	}
}

const goldenText = `safe  -             3d   2M  /code/acme/app/.claude/worktrees/fix-a   PR #12 merged into main; HEAD is its head
ask   90ad3e11c4b8  5d   -   /code/acme/app-spike                     no merged PR; outside the automatic folders
ask   4f1c09ab77d2  23h  -   /code/acme/app/.claude/worktrees/fix-b   ignored files: .env.local, tmp/a\nb
keep  -             2h   -   /code/acme/app/.claude/worktrees/fix-d   3 uncommitted or untracked files
gone  -             -    -   /cache/scratch/1/fix-c                   directory is gone; record holds branch fix-c
      pruning a gone record also drops staged work and unreferenced commits held only there; if the directory was moved, run git worktree repair first
unregistered        -    -   /code/acme/app/.claude/worktrees/old     git does not know it
1 safe · 2 to ask · 1 kept · 1 gone · 1 unregistered
other users' sessions are not visible to this check
`

func TestU7GoldenText(t *testing.T) {
	items := golden()
	sortItems(items)
	if got := formatText(items); got != goldenText {
		t.Errorf("text:\n%s", got)
	}
	if got := formatText(nil); got != "no worktrees\n" {
		t.Errorf("empty = %q", got)
	}
}

const goldenJSON = `[
  {
    "class": "ask",
    "token": "4f1c09ab77d2",
    "reasons": [
      "ignored files: <.env>"
    ],
    "repo": "/code/acme/app",
    "path": "/code/acme/app-spike",
    "branch": "spike",
    "head": "1111111111111111111111111111111111111111",
    "pr": {
      "number": 12,
      "state": "CLOSED",
      "base": "main"
    },
    "idle_seconds": 90,
    "size_kb": null,
    "ignored": [
      {
        "path": ".env",
        "size": 3,
        "mtime": "2026-12-01T01:02:03Z"
      }
    ],
    "setup": null
  },
  {
    "class": "gone",
    "token": null,
    "reasons": [],
    "repo": "/code/acme/app",
    "path": "/x",
    "branch": null,
    "head": null,
    "pr": null,
    "idle_seconds": null,
    "size_kb": null,
    "ignored": [],
    "setup": null
  }
]
`

func TestU7GoldenJSON(t *testing.T) {
	items := []*item{
		{Class: "ask", Token: "4f1c09ab77d2", Reasons: []string{"ignored files: <.env>"}, Repo: "/code/acme/app", Path: "/code/acme/app-spike",
			Branch: str("spike"), Head: str(head), PR: &prInfo{Number: 12, State: "CLOSED", Base: "main"}, Idle: num(90),
			Ignored: []ignoredFile{{Path: ".env", Size: 3, Mtime: time.Date(2026, 12, 1, 1, 2, 3, 500, time.UTC), Same: true}}},
		{Class: "gone", Repo: "/code/acme/app", Path: "/x"},
	}
	if got := formatJSON(items); got != goldenJSON {
		t.Errorf("json:\n%s", got)
	}
	if got := formatJSON(nil); got != "[]\n" {
		t.Errorf("empty = %q", got)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{"/code/acme/app": "/code/acme/app", "/a b": "'/a b'", "/it's": `'/it'\''s'`} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q", in, got)
		}
	}
}
