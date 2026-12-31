package worktrees

import (
	"strings"
	"testing"
)

// The fields `machine-tools worktrees` reads and no output carries.
func TestUnserialisedFields(t *testing.T) {
	f := repo(t, []wt{tree("fix", h(1))}, repoOpts{agents: "- **Worktree setup:** `bin/setup`\n"})
	scan, err := ScanRepo(f, ptr(main_), scanOpts("/elsewhere"))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, scan.ProcessesRead, true)
	eq(t, *scan.Repos[0].Setup, "`bin/setup`")
	eq(t, *scan.Repos[0].Worktrees[0].Head, h(1))
	out, err := JSON(scan)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"head"`, `"setup"`, `"processes_read"`} {
		if strings.Contains(out, key) {
			t.Errorf("JSON carries %s", key)
		}
	}

	unread := repo(t, []wt{tree("fix", h(1))}, repoOpts{lsofStatus: 1})
	eq(t, ScanAll(unread, root, scanOpts("/elsewhere")).ProcessesRead, false)
	eq(t, all(machineOf(t, map[string]string{main_: "git@github.com:acme/app.git"})).ProcessesRead, true)
}
