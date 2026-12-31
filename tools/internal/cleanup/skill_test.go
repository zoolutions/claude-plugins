package cleanup

import (
	"os"
	"strings"
	"testing"
)

// S1: the skill's removal of an entry with a setup undo goes dry run, separate
// confirmation, undo, a new report and a new dry run, then the removal. An
// undo run before the dry run would be lost to a refusal.
func TestS1TheSkillDryRunsBeforeTheSetupUndo(t *testing.T) {
	data, err := os.ReadFile("../../../plugins/machine/skills/clean/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	_, pass, found := strings.Cut(string(data), "\n## The pass\n")
	if !found {
		t.Fatal("no `## The pass` section")
	}
	for _, step := range []string{
		"worktrees --remove <token>... --dry-run",
		"confirmation that it destroys data",
		"Run the undo",
		"worktrees --json",
		"worktrees --remove <new token> --dry-run",
		"worktrees --remove <new token>`",
	} {
		_, rest, found := strings.Cut(pass, step)
		if !found {
			t.Fatalf("%q is missing, or comes before the step ahead of it", step)
		}
		pass = rest
	}
}
