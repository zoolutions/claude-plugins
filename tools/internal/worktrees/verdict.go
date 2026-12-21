package worktrees

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// verdict is the first that matches: kept, then by PR or by ancestry; a
// removable worktree is then checked for ignored work and for a process
// list that could not be read.
func (r *repository) verdict(tree Tree, e *Entry, exists bool, status *Result) (string, string) {
	if v, why, ok := r.kept(tree, e, exists, status); ok {
		return v, why
	}
	v, why, ok := r.byPullRequest(tree, e)
	if !ok {
		v, why = r.byAncestry(tree)
	}
	if v != "removable" {
		return v, why
	}
	if iv, iwhy, ok := r.holdsIgnoredWork(tree, e); ok {
		v, why = iv, iwhy
	}
	if v == "removable" && !r.processes.Readable() {
		return "unknown", "the process list could not be read"
	}
	return v, why
}

func (r *repository) kept(tree Tree, e *Entry, exists bool, status *Result) (string, string, bool) {
	path := *tree.Path
	if inside(r.cwd, r.sys.Realpath(path)) {
		return "current", "the directory this runs from", true
	}
	if len(e.Pids) > 0 {
		pids := make([]string, len(e.Pids))
		for i, pid := range e.Pids {
			pids[i] = fmt.Sprint(pid)
		}
		return "in-use", "process " + strings.Join(pids, ", ") + " works in it", true
	}
	if tree.Prunable.Set || !exists {
		return "prunable", "its directory is gone; `git worktree prune` drops the record", true
	}
	if tree.Locked.Set {
		if tree.Locked.Reason != nil {
			return "locked", "locked: " + *tree.Locked.Reason, true
		}
		return "locked", "locked", true
	}
	if made, ok := r.sys.Mtime(rubyish.Join(path, ".git")); ok {
		if age := seconds(r.sys.Now(), made); age < fresh {
			return "fresh", fmt.Sprintf("made %d min ago; an agent may be starting in it", floorInt(age/60)), true
		}
	}
	if !status.OK() {
		return "dirty", "git status failed", true
	}
	changed := 0
	for _, line := range rubyish.Lines(status.Out) {
		if rubyish.Strip(line) != "" {
			changed++
		}
	}
	if changed > 0 {
		noun := "files"
		if changed == 1 {
			noun = "file"
		}
		return "dirty", fmt.Sprintf("%d uncommitted or untracked %s", changed, noun), true
	}
	if stopped := r.operation(path); stopped != "" {
		return "dirty", stopped, true
	}
	return "", "", false
}

// byPullRequest matches a branch's PRs by name and a detached worktree's
// (pr-<N>, review-<N>) by head. An open PR wins; then a merged or closed one
// whose head is HEAD (merged first, the newest first), one whose head holds
// HEAD, and the newest when HEAD is on the default branch or its changes
// are.
func (r *repository) byPullRequest(tree Tree, e *Entry) (string, string, bool) {
	if !r.prsOK {
		return "", "", false
	}
	key, value := "headRefOid", tree.Head
	if tree.Branch != nil {
		key, value = "headRefName", tree.Branch
	}
	var mine []any
	for _, pr := range r.prs {
		if equals(field(pr, key), value) {
			mine = append(mine, pr)
		}
	}
	open := "OPEN"
	for _, pr := range mine {
		if equals(field(pr, "state"), &open) {
			return r.record(e, pr, "open-pr", "PR #"+toS(field(pr, "number"))+" is open")
		}
	}
	var done []any
	for _, pr := range mine {
		state, ok := field(pr, "state").(string)
		if ok && (state == "MERGED" || state == "CLOSED") {
			done = append(done, pr)
		}
	}
	state := func(pr any) string { return field(pr, "state").(string) }
	label := func(pr any) string {
		return "PR #" + toS(field(pr, "number")) + " " + rubyish.Downcase(state(pr))
	}

	sorted := append([]any(nil), done...)
	keys := make([]*big.Int, len(sorted))
	for i, pr := range sorted {
		keys[i] = toInt(field(pr, "number"))
	}
	idx := make([]int, len(sorted))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		ma, mb := state(sorted[idx[a]]) == "MERGED", state(sorted[idx[b]]) == "MERGED"
		if ma != mb {
			return ma
		}
		return keys[idx[a]].Cmp(keys[idx[b]]) > 0
	})
	for _, i := range idx {
		if pr := sorted[i]; equals(field(pr, "headRefOid"), tree.Head) {
			return r.record(e, pr, "removable", label(pr)+"; HEAD is its head")
		}
	}
	for _, pr := range done {
		if r.contains(field(pr, "headRefOid"), tree.Head) {
			n := toS(field(pr, "number"))
			return r.record(e, pr, "removable", label(pr)+"; HEAD is behind PR #"+n+"'s head")
		}
	}
	var latest any
	var best *big.Int
	for i, pr := range done {
		if best == nil || keys[i].Cmp(best) > 0 {
			latest, best = pr, keys[i]
		}
	}
	if latest == nil {
		return "", "", false
	}
	if a := r.ancestor(tree.Head); a != nil && *a {
		return r.record(e, latest, "removable", label(latest)+"; nothing ahead of origin/"+*r.def)
	}
	if merged := r.squashed(tree); merged != nil {
		return r.record(e, latest, "removable", label(latest)+"; "+*merged)
	}
	return r.record(e, latest, "unpushed", label(latest)+" at "+firstChars(toS(field(latest, "headRefOid")), 7)+
		", but HEAD is "+firstChars(deref(tree.Head), 7))
}

func (r *repository) record(e *Entry, pr any, verdict, reason string) (string, string, bool) {
	e.PR = &PR{Number: field(pr, "number"), State: field(pr, "state")}
	return verdict, reason, true
}

func (r *repository) byAncestry(tree Tree) (string, string) {
	on := "origin/" + *r.def
	a := r.ancestor(tree.Head)
	switch {
	case a == nil:
		return "unknown", "git could not compare HEAD with " + on
	case *a:
		if tree.Branch != nil {
			return "removable", "no PR; nothing ahead of " + on
		}
		return "removable", "detached at a commit already on " + on
	}
	if merged := r.squashed(tree); merged != nil {
		if tree.Branch != nil {
			return "removable", "no PR; " + *merged
		}
		return "removable", *merged
	}
	if !r.prsOK {
		return "unknown", "gh pr list failed and HEAD is not on " + on
	}
	if tree.Branch != nil {
		return "unpushed", "no PR, and HEAD is not on " + on
	}
	return "unpushed", "HEAD is not on " + on
}

// ancestor is whether HEAD is on origin/<default>: nil when git cannot
// tell. Each head is asked once, its unknown answer included.
func (r *repository) ancestor(head *string) *bool {
	if head == nil {
		return nil
	}
	r.mu.Lock()
	cached, ok := r.ancestry[*head]
	r.mu.Unlock()
	if ok {
		return cached
	}
	status := r.git(r.main, "merge-base", "--is-ancestor", *head, "origin/"+*r.def).Status
	var answer *bool
	switch status {
	case 0:
		answer = ptr(true)
	case 1:
		answer = ptr(false)
	}
	r.mu.Lock()
	r.ancestry[*head] = answer
	r.mu.Unlock()
	return answer
}

func ptr[T any](v T) *T { return &v }

// contains is whether commit head is in target's history; false when git
// cannot tell (a head never fetched here).
func (r *repository) contains(target any, head *string) bool {
	if !truthy(target) || head == nil {
		return false
	}
	return r.git(r.main, "merge-base", "--is-ancestor", *head, argument(target)).Status == 0
}

// squashed is "merged by squash" or "merged by rebase" when HEAD's changes
// are on origin/<default> under other hashes, found without gh.
func (r *repository) squashed(tree Tree) *string {
	if tree.Head == nil {
		return nil
	}
	head := *tree.Head
	if cached, ok := r.patched[head]; ok {
		return cached
	}
	var answer *string
	if how := r.mergedByPatch(head); how != "" {
		answer = ptr("merged by " + how + ": its changes are on origin/" + *r.def)
	}
	r.patched[head] = answer
	return answer
}

func (r *repository) mergedByPatch(head string) string {
	on := "origin/" + *r.def
	base := r.git(r.main, "merge-base", on, head)
	if !base.OK() || rubyish.Strip(base.Out) == "" {
		return ""
	}
	cherry := r.git(r.main, "cherry", on, head)
	if cherry.OK() {
		lines := rubyish.Lines(cherry.Out)
		all := len(lines) > 0
		for _, line := range lines {
			if line[0] != '-' {
				all = false
			}
		}
		if all {
			return "rebase"
		}
	}
	mine := r.patchIDs(r.git(r.main, "diff", "--no-ext-diff", rubyish.Strip(base.Out), head))
	if len(mine) == 0 {
		return ""
	}
	theirs := r.patchIDs(r.git(r.main, "log", "-p", "--no-ext-diff", "--no-merges", "-n", patchCommits,
		rubyish.Strip(base.Out)+".."+on))
	for _, id := range mine {
		for _, other := range theirs {
			if id == other {
				return "squash"
			}
		}
	}
	return ""
}

func (r *repository) patchIDs(diff Result) []string {
	if !diff.OK() || diff.Out == "" || len(diff.Out) > patchBytes {
		return nil
	}
	ids := r.sys.Run([]string{"git", "-C", r.main, "patch-id", "--stable"}, RunOpts{Stdin: []byte(diff.Out)})
	if !ids.OK() {
		return nil
	}
	var out []string
	for _, line := range rubyish.Lines(ids.Out) {
		if fields := rubyish.SplitString(line, " "); len(fields) > 0 {
			out = append(out, fields[0])
		}
	}
	return out
}

// holdsIgnoredWork is ignored files outside the regenerable folders that
// differ from the primary checkout's copy: a copy made by worktree setup is
// not work, a local .env or credentials file is.
func (r *repository) holdsIgnoredWork(tree Tree, e *Entry) (string, string, bool) {
	path := *tree.Path
	listing := r.git(path, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if !listing.OK() {
		return "unknown", "git could not list the ignored files", true
	}
	work := []string{}
	for _, name := range rubyish.SplitString(listing.Out, "\x00") {
		if !isRegenerable(name) && r.differsFromPrimary(path, name) {
			work = append(work, name)
		}
	}
	if len(work) == 0 {
		return "", "", false
	}
	e.Ignored = work
	shown := work
	more := ""
	if len(work) > 3 {
		shown = work[:3]
		more = fmt.Sprintf(" and %d more", len(work)-3)
	}
	return "ignored-files", "holds ignored files the primary checkout lacks or has different: " + strings.Join(shown, ", ") + more, true
}

func isRegenerable(name string) bool {
	for _, part := range rubyish.SplitString(name, "/") {
		if regenerable[part] {
			return true
		}
	}
	return strings.HasPrefix(name, "vendor/bundle") || strings.HasSuffix(name, ".log")
}

func (r *repository) differsFromPrimary(path, name string) bool {
	here := rubyish.Join(path, name)
	if !strings.HasSuffix(name, "/") {
		return !r.sys.SameFile(here, rubyish.Join(r.main, name))
	}
	files := r.sys.FilesUnder(strings.TrimSuffix(here, "/"), statLimit)
	if len(files) > statLimit {
		return true
	}
	for _, file := range files {
		rest := ""
		if len(path)+1 <= len(file) {
			rest = file[len(path)+1:]
		}
		if !r.sys.SameFile(file, rubyish.Join(r.main, rest)) {
			return true
		}
	}
	return false
}

// removal is one line, so a refused removal never deletes the branch.
func (r *repository) removal(tree Tree) []string {
	var lines []string
	if r.setup != nil {
		lines = append(lines, "# undo first (Workflow → Worktree setup): "+*r.setup)
	}
	remove := "git -C " + quote(r.main) + " worktree remove " + quote(*tree.Path)
	if tree.Branch != nil && (r.def == nil || *tree.Branch != *r.def) {
		remove += " && git -C " + quote(r.main) + " branch -D " + quote(*tree.Branch)
	}
	return append(lines, remove)
}

func (r *repository) repositoryCommands() []string {
	if !r.opts.LauncherBytes && !utf8.ValidString(r.opts.Launcher) {
		raise("invalid byte sequence in UTF-8")
	}
	launcher := escape(r.opts.Launcher, r.opts.LauncherBytes)
	main := quote(r.main)
	if r.opts.LauncherBytes && !asciiOnly(r.opts.Launcher) && !asciiOnly(r.main) {
		raise("incompatible character encodings: BINARY (ASCII-8BIT) and UTF-8")
	}
	return []string{launcher + " snapshot prune --root " + main, "git -C " + main + " worktree prune"}
}
