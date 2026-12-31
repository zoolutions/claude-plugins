package cleanup

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/machine"
)

const goneNote = "pruning a gone record also drops staged work and unreferenced commits held only there; " +
	"if the directory was moved, run git worktree repair first"

// pullRequest is one of `gh pr list --head <branch>`.
type pullRequest struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Head   string `json:"headRefOid"`
	Base   string `json:"baseRefName"`
}

// ignoredFile is one ignored file outside the allowlist. Same: the primary
// checkout has its own file with equal bytes.
type ignoredFile struct {
	Path    string
	Size    int64
	Mtime   time.Time
	Changed time.Time // when its content or metadata last changed
	Same    bool
}

// facts is everything the class of one worktree is decided from.
type facts struct {
	Shared, SharedReason string // internal/worktrees' verdict
	ProcessesRead        bool
	Keep                 []string // this package's reasons to keep it

	Branch         *string
	Head           string
	Default        string // the default branch, "" when unknown
	PRs            []pullRequest
	PRsOK          bool
	Idle           *int64
	Floor          int64
	AutoFolder     bool
	Setup          bool
	Ignored        []ignoredFile
	Session        session
	HiddenSessions bool
}

// keptVerdicts are the shared verdicts no flag or token overrides.
var keptVerdicts = []string{"current", "in-use", "locked", "fresh", "dirty", "unknown"}

func kept(verdict string) bool { return slices.Contains(keptVerdicts, verdict) }

// classify is the first class that matches: gone, keep, then safe when
// nothing speaks against it, else ask with every reason.
func classify(f facts) (string, []string) {
	if f.Shared == "prunable" {
		holds := "detached HEAD " + short(f.Head)
		if f.Branch != nil {
			holds = "branch " + *f.Branch
		}
		return "gone", []string{"directory is gone; record holds " + holds, goneNote}
	}
	var keep []string
	if kept(f.Shared) {
		keep = append(keep, f.SharedReason)
	}
	if !f.ProcessesRead {
		keep = append(keep, "the process list could not be read")
	}
	if keep = append(keep, f.Keep...); len(keep) > 0 {
		return "keep", keep
	}

	var against []string
	add := func(reason string) {
		if !slices.Contains(against, reason) {
			against = append(against, reason)
		}
	}
	if f.Shared == "unpushed" || f.Shared == "open-pr" {
		add(f.SharedReason)
	}
	proof, proven := proofOf(f)
	if !proven {
		add(proof)
	}
	if names := differing(f.Ignored); len(names) > 0 {
		add("ignored files: " + listed(names))
	} else if f.Shared == "ignored-files" {
		add(f.SharedReason)
	}
	switch {
	case f.Idle == nil:
		add("idle time unknown")
	case *f.Idle < f.Floor:
		add("idle less than " + machine.Age(f.Floor))
	}
	if !f.AutoFolder {
		add("outside the automatic folders")
	}
	if f.Setup {
		add("the repository declares a Worktree setup undo")
	}
	switch f.Session {
	case sessionOpen:
		add("an agent session is open in the clone")
	case sessionUnknown:
		add("where an agent session works could not be told")
	}
	if f.HiddenSessions {
		add("PID 1 is not init, so sessions may be hidden")
	}
	if len(against) == 0 && f.Shared == "removable" {
		return "safe", []string{proof}
	}
	return "ask", against
}

// proofOf is the merged PR that makes removing safe, or why there is none.
func proofOf(f facts) (string, bool) {
	switch {
	case f.Branch == nil:
		return "detached HEAD", false
	case !f.PRsOK:
		return "gh could not list the branch's PRs", false
	}
	for _, pr := range f.PRs {
		if pr.State == "OPEN" {
			return fmt.Sprintf("PR #%d is open", pr.Number), false
		}
	}
	if f.Default == "" {
		return "the default branch is unknown (git remote set-head origin --auto)", false
	}
	why := "no merged PR for this branch"
	for _, pr := range f.PRs {
		switch {
		case pr.State == "MERGED" && pr.Head == f.Head && pr.Base == f.Default:
			return fmt.Sprintf("PR #%d merged into %s; HEAD is its head", pr.Number, pr.Base), true
		case pr.State == "MERGED" && pr.Head == f.Head:
			why = fmt.Sprintf("PR #%d merged into %s, not %s", pr.Number, pr.Base, f.Default)
		case pr.State == "MERGED":
			why = fmt.Sprintf("PR #%d merged, but HEAD is not its head", pr.Number)
		case pr.State == "CLOSED":
			why = fmt.Sprintf("PR #%d was closed without merging", pr.Number)
		}
	}
	return why, false
}

func differing(files []ignoredFile) []string {
	var names []string
	for _, f := range files {
		if !f.Same {
			names = append(names, f.Path)
		}
	}
	return names
}

func listed(names []string) string {
	const shown = 5
	if len(names) <= shown {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:shown], ", "), len(names)-shown)
}

func short(head string) string { return head[:min(7, len(head))] }
