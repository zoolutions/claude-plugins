// Package snapshot is skills/lfg/snapshot.rb in Go: the state
// flow:fable-validator last judged, so its next pass reads only what changed
// since. `record` snapshots the working tree (tracked, staged and untracked
// files; ignored ones not) as a commit whose parent is HEAD, through a
// throw-away index, under refs/flow/validated/<branch>; `check` prints how
// the next pass reads the change (a delta since the snapshot, or full and
// why); `prune` deletes the snapshots of branches that are gone. The
// script's header comment is the specification.
//
// Each Ruby function is one Go function of the same name in camel case.
// It differs from the script on stderr only: messages start with
// `flow-tools snapshot:`, and where Ruby dies with a backtrace (git cannot
// start, the working directory is gone, an argument or a git message that
// is not valid in the locale's encoding) the port prints one line; both
// exit 1 with nothing on stdout. A locale whose codeset is neither UTF-8
// nor ASCII is read as C.
package snapshot

import (
	"regexp"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rigor"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

const refPrefix = "refs/flow/validated/"

// tierLine is /^Flow-Tier: (\S+)$/ with Ruby's \S, which, unlike Go's,
// excludes \v.
var tierLine = regexp.MustCompile(`(?m)^Flow-Tier: ([^ \t\n\v\f\r]+)$`)

// identity: a snapshot is bookkeeping, not authorship, so no configured
// identity is needed; the emails are empty, and reach git as empty.
var identity = []string{"GIT_AUTHOR_NAME=flow", "GIT_AUTHOR_EMAIL=", "GIT_COMMITTER_NAME=flow", "GIT_COMMITTER_EMAIL="}

// Error is FlowSnapshot::Error: check turns it into a full decision,
// record and prune let it reach the command line (exit 1). args are the
// first two arguments of the git command that failed, which its message
// names.
type Error struct {
	Msg  string
	args []string
}

func (e *Error) Error() string { return e.Msg }

// crash is an exception the script does not rescue anywhere: git that
// cannot start, a temporary index that cannot be made, a git message Ruby
// cannot strip. It ends the command with exit 1, in check too.
type crash struct{ msg string }

func (e *crash) Error() string { return e.msg }

// Options are the keywords of record and check. Branch nil is the current
// branch; a given empty one is no branch. Tier "" is none.
type Options struct {
	Root   string
	Branch *string
	Base   string
	Labels []string
	Tier   string
}

// Change is one `git diff --name-status` entry.
type Change struct{ Status, Path string }

// Decision is how the next validator pass reads the change.
type Decision struct {
	Mode, Reason, Since, Now string
	Changes                  []Change
	// argv: the reason carries the bytes of --branch or --base (the
	// snapshot ref, or a git command naming one), past ASCII, which Ruby
	// cannot render under a locale that is not UTF-8.
	argv bool
}

// Record snapshots the working tree under the branch's ref, after pruning
// the refs of deleted branches, and returns the snapshot's sha.
func Record(system sys.System, o Options) (string, error) {
	top, err := toplevel(system, o.Root)
	if err != nil {
		return "", err
	}
	ref, err := refFor(system, top, o.Branch)
	if err != nil {
		return "", err
	}
	if _, err := Prune(system, top); err != nil {
		return "", err
	}
	treeSHA, err := tree(system, top)
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", "--no-gpg-sign", treeSHA, "-m", "flow: validated snapshot (" + ref + ")"}
	if o.Tier != "" {
		args = append(args, "-m", "Flow-Tier: "+o.Tier)
	}
	head, ok, err := try(system, top, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	if ok {
		args = append(args, "-p", head)
	}
	out, err := gitEnv(system, top, identity, args...)
	if err != nil {
		return "", err
	}
	sha := strip(out)
	if _, err := git(system, top, "update-ref", ref, sha); err != nil {
		return "", err
	}
	return sha, nil
}

// Prune deletes the snapshot of every branch that no longer exists and
// returns the refs it deleted, in for-each-ref order.
func Prune(system sys.System, root string) ([]string, error) {
	top, err := toplevel(system, root)
	if err != nil {
		return nil, err
	}
	out, err := git(system, top, "for-each-ref", "--format=%(refname)", refPrefix)
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, ref := range splitLines(out) {
		_, ok, err := try(system, top, "rev-parse", "--verify", "--quiet", "refs/heads/"+strings.TrimPrefix(ref, refPrefix))
		if err != nil {
			return nil, err
		}
		if !ok {
			stale = append(stale, ref)
		}
	}
	for _, ref := range stale {
		if _, err := git(system, top, "update-ref", "-d", ref); err != nil {
			return nil, err
		}
	}
	return stale, nil
}

// Check decides how the next validator pass reads the change. Any Error is
// a full decision; the error it returns is a crash.
func Check(system sys.System, o Options) (Decision, error) {
	d, err := check(system, o)
	if e, ok := err.(*Error); ok {
		d = full("git error: " + e.Msg)
		d.argv = namesArgument(e.args, o)
		return d, nil
	}
	return d, err
}

// namesArgument is whether a git command's first two arguments, which its
// error names, hold --base or a ref built from --branch, past ASCII.
func namesArgument(args []string, o Options) bool {
	if len(args) < 2 {
		return false
	}
	switch args[0] {
	case "merge-base":
		return highBytes(o.Base)
	case "check-ref-format":
		return o.Branch != nil && highBytes(*o.Branch)
	}
	return false
}

func check(system sys.System, o Options) (Decision, error) {
	top, err := toplevel(system, o.Root)
	if err != nil {
		return Decision{}, err
	}
	ref, err := refFor(system, top, o.Branch)
	if err != nil {
		return Decision{}, err
	}
	refArg := o.Branch != nil && highBytes(*o.Branch)
	if _, ok, err := try(system, top, "rev-parse", "--verify", "--quiet", ref); err != nil || !ok {
		d := full("no validated snapshot at " + ref)
		d.argv = refArg
		return d, err
	}
	since, ok, err := try(system, top, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil || !ok {
		d := full(ref + " is not a readable commit")
		d.argv = refArg
		return d, err
	}
	reason, err := historyReason(system, top, since, o.Base)
	if err == nil && reason == "" {
		reason, err = tierReason(system, top, since, o.Tier)
	}
	if err != nil || reason != "" {
		return full(reason), err
	}
	now, err := tree(system, top)
	if err != nil {
		return Decision{}, err
	}
	raw, err := git(system, top, "diff", "--no-renames", "--name-status", "-z", since, now)
	if err != nil {
		return Decision{}, err
	}
	changes := nameStatus(raw)
	paths := make([]string, len(changes))
	for i, c := range changes {
		paths[i] = c.Path
	}
	hit, err := unseenCritical(system, top, o.Base, since, paths, o.Labels)
	if err != nil || hit != "" {
		return full(hit + ": a rigor-critical path the earlier passes did not see"), err
	}
	return Decision{Mode: "delta", Since: since, Now: now, Changes: changes}, nil
}

// Full is a decision to read the whole change, and why.
func full(reason string) Decision {
	return Decision{Mode: "full", Reason: reason, Changes: []Change{}}
}

// historyReason is why the snapshot cannot stand for what the validator
// read, or "".
func historyReason(system sys.System, top, since, base string) (string, error) {
	parent, ok, err := try(system, top, "rev-parse", "--verify", "--quiet", since+"^1")
	if err != nil || !ok {
		return "the snapshot has no parent commit", err
	}
	if is, err := ancestor(system, top, parent, "HEAD"); err != nil || !is {
		return "history rewritten since the snapshot", err
	}
	if _, merging, err := try(system, top, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); err != nil || merging {
		return "a merge is in progress", err
	}
	thenBase, err := git(system, top, "merge-base", base, parent)
	if err != nil {
		return "", err
	}
	nowBase, err := git(system, top, "merge-base", base, "HEAD")
	if err != nil {
		return "", err
	}
	if strip(thenBase) != strip(nowBase) {
		return "the base was merged in since the snapshot", nil
	}
	return "", nil
}

// tierReason is why the tier in force asks for more than the snapshot was
// judged at, or "".
func tierReason(system sys.System, top, since, tier string) (string, error) {
	if tier == "" {
		return "", nil
	}
	message, err := git(system, top, "log", "-1", "--format=%B", since)
	if err != nil {
		return "", err
	}
	m := tierLine.FindStringSubmatch(message)
	if m == nil || tierIndex(m[1]) < 0 {
		return "the snapshot records no tier", nil
	}
	if tierIndex(tier) > tierIndex(m[1]) {
		return "the tier rose to " + tier + " since the snapshot (" + m[1] + ")", nil
	}
	return "", nil
}

func tierIndex(tier string) int {
	for i, t := range rigor.Tiers {
		if t == tier {
			return i
		}
	}
	return -1
}

// unseenCritical is the first delta path that rigor calls critical and the
// snapshot had not changed against the merge base, or "".
func unseenCritical(system sys.System, top, base, since string, paths, labels []string) (string, error) {
	if len(paths) == 0 {
		return "", nil
	}
	out, err := git(system, top, "merge-base", base, "HEAD")
	if err != nil {
		return "", err
	}
	raw, err := git(system, top, "diff", "--no-renames", "--name-only", "-z", strip(out), since)
	if err != nil {
		return "", err
	}
	seen := nameList(raw)
	var unseen []string
	for _, path := range paths {
		if !contains(seen, path) {
			unseen = append(unseen, path)
		}
	}
	if len(unseen) == 0 {
		return "", nil
	}
	if labels == nil {
		labels = []string{}
	}
	result := rigor.Classify(system, rigor.Options{Root: top, Base: base, Labels: labels})
	var critical []string
	for _, r := range result.Reasons {
		if r.Kind == "fallback" || r.Kind == "config" || (r.Kind == "label" && r.Tier == "critical") {
			return unseen[0], nil
		}
		if r.Tier == "critical" && r.File != nil {
			critical = append(critical, *r.File)
		}
	}
	for _, path := range unseen {
		if contains(critical, path) {
			return path, nil
		}
	}
	return "", nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Render is the decision as `check` prints it.
func Render(d Decision) string {
	if d.Mode == "full" {
		return "Validator mode: full — " + d.Reason
	}
	lines := []string{
		"Validator mode: delta since " + prefix(d.Since, 7),
		"since: " + d.Since,
		"now: " + d.Now,
		"read: git diff " + d.Since + " " + d.Now + " -- <path>",
		"changed:",
	}
	if len(d.Changes) == 0 {
		lines = append(lines, "(nothing)")
	}
	for _, c := range d.Changes {
		lines = append(lines, c.Status+"\t"+c.Path)
	}
	return strings.Join(lines, "\n")
}

// prefix is s[0, n] on an ASCII string (a sha).
func prefix(s string, n int) string {
	if len(s) < n {
		return s
	}
	return s[:n]
}
