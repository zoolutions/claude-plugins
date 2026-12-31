package cleanup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/worktrees"
)

// act removes what the mode selects and prints a line for each; false when
// anything was refused or failed.
func (c *collector) act(items []*item) bool {
	ok := true
	targets := []*item{}
	if c.opts.auto {
		for _, it := range items {
			if it.Class == "safe" {
				targets = append(targets, it)
			}
		}
	}
	for _, token := range c.opts.tokens {
		i := slices.IndexFunc(items, func(it *item) bool { return it.Token == token })
		if i < 0 {
			fmt.Fprintf(c.out, "refused %s: no worktree has this token now; run the report again\n", token)
			ok = false
			continue
		}
		targets = append(targets, items[i])
	}
	if len(targets) == 0 && c.opts.auto {
		fmt.Fprintln(c.out, "nothing to remove")
	}
	for _, it := range targets {
		line, done := c.remove(it)
		fmt.Fprintln(c.out, line)
		ok = ok && done
	}
	return ok
}

// remove moves the worktree aside, so nothing can be written to the old path,
// looks again, saves the commits only it names and has git remove it.
func (c *collector) remove(it *item) (string, bool) {
	old, tmp, path := it.Path, it.Path+suffix, visible(it.Path)
	if len(c.g.timeouts()) > 0 {
		return "refused " + path + ": a git or gh command timed out during the check", false
	}
	if _, err := c.system.Lstat(tmp); err == nil {
		return "refused " + path + ": " + visible(tmp) + " already exists", false
	}
	if c.opts.dryRun {
		line := "would remove " + path
		if it.Token != "" {
			line += " token " + it.Token
		}
		return line, true
	}
	info, err := c.system.Lstat(old + "/.git")
	if err != nil {
		return "failed " + path + ": could not read its .git", false
	}
	made := info.ModTime()
	if moved := git(c.g, it.Repo, "worktree", "move", old, tmp); !moved.OK() {
		return "failed " + path + ": " + message(moved), false
	}
	// back puts the tree where it was, never over or into a new one.
	back := func(kind, why string) (string, bool) {
		line := kind + " " + path + ": " + why
		if _, err := c.system.Lstat(old); err == nil {
			return line + "; " + path + " exists again, so the worktree is left at " + visible(tmp), false
		}
		if moved := git(c.g, it.Repo, "worktree", "move", tmp, old); !moved.OK() {
			return line + "; could not move it back: it is at " + visible(tmp) + ", not " + path, false
		}
		// The two moves must not leave it looking just made, and so kept.
		if err := os.Chtimes(old+"/.git", made, made); err != nil {
			line += "; its .git kept the time of the move"
		}
		return line, false
	}
	if why := c.recheck(it, tmp, made); why != "" {
		return back("refused", why)
	}
	saved, err := c.save(it.Repo, tmp)
	if err != nil {
		return back("refused", err.Error())
	}
	removed := c.g.Run(sys.RunOpts{Argv: []string{"git", "-c", "status.showUntrackedFiles=normal", "-C", it.Repo,
		"worktree", "remove", tmp}})
	if !removed.OK() {
		listed := c.listed(it.Repo, tmp)
		if listed && c.untouched(it, tmp, removed) {
			return back("failed", message(removed))
		}
		line := "partially removed " + path + ": left at " + visible(tmp)
		if !listed {
			line += "; the git record is gone"
		}
		return line, false
	}
	var kept []string
	if it.Branch != nil {
		kept = append(kept, "branch "+visible(*it.Branch)+" kept")
	}
	if len(saved) > 0 {
		kept = append(kept, "commits saved at "+strings.Join(saved, ", "))
	}
	if len(kept) == 0 {
		return "removed " + path, true
	}
	return "removed " + path + " (" + strings.Join(kept, "; ") + ")", true
}

// recheck is why the moved worktree may not go, "" when it is as it was
// classified.
func (c *collector) recheck(it *item, tmp string, made time.Time) string {
	if _, err := c.system.Lstat(it.Path); err == nil {
		return "something new is at its path"
	}
	procs := readProcesses(c.g, c.uid, c.isAgent)
	if !procs.readable {
		return "the process list could not be read"
	}
	real := c.realpath(tmp)
	if procs.names(it.Path) || procs.names(tmp) || procs.names(real) {
		return "a process command line names it"
	}
	// The shared scan again: processes inside, status, a stopped operation,
	// the lock.
	cwd, err := c.g.Getwd()
	if err != nil {
		cwd = "/"
	}
	before := asBeforeTheMove{System: c.g, tree: real, made: made}
	found, err := worktrees.ScanRepo(worktrees.Machine(before), &it.Repo, worktrees.Options{Cwd: cwd, Launcher: "flow-tools"})
	if err != nil || !found.ProcessesRead {
		return "it could not be checked again"
	}
	i := slices.IndexFunc(found.Repos[0].Worktrees, func(e *worktrees.Entry) bool { return c.realpath(e.Path) == real })
	if i < 0 {
		return "git no longer lists it"
	}
	entry := found.Repos[0].Worktrees[i]
	if kept(entry.Verdict) || entry.Verdict == "prunable" {
		return entry.Reason
	}
	if !equal(entry.Head, it.Head) || !equal(entry.Branch, it.Branch) {
		return "HEAD moved"
	}
	hidden, submodules, err := c.hiddenEdits(c.g, tmp)
	if err != nil || len(hidden) > 0 || submodules {
		return "its index changed or could not be read"
	}
	ignored, err := c.ignoredIn(c.g, it.Repo, tmp)
	if err != nil || fingerprint(ignored) != fingerprint(it.Ignored) {
		return "its ignored files changed"
	}
	// A copy of the primary checkout's may have become the only one since.
	only := differing(it.Ignored)
	for _, name := range differing(ignored) {
		if !slices.Contains(only, name) {
			return "the primary checkout no longer has a copy of " + visible(name)
		}
	}
	if keep, _ := c.checkTree(real); len(keep) > 0 {
		return keep[0]
	}
	now := facts{Shared: entry.Verdict, SharedReason: entry.Reason, ProcessesRead: true, Branch: entry.Branch,
		Idle: entry.IdleSeconds, Floor: c.opts.olderThan, Setup: found.Repos[0].Setup != nil, Ignored: ignored}
	if entry.Head != nil {
		now.Head = *entry.Head
	}
	c.weigh(&now, &item{Repo: it.Repo, Path: tmp}, procs)
	if len(c.g.timeouts()) > 0 {
		return "a git or gh command timed out"
	}
	// Fewer reasons against it are fine; one nobody was shown is not.
	if class, reasons := classify(now); class != "safe" {
		for _, reason := range reasons {
			if it.Class == "safe" || !slices.Contains(it.Reasons, reason) {
				return "since it was checked: " + reason
			}
		}
	}
	return ""
}

// asBeforeTheMove answers for the moved tree's .git with the time it had
// before: git 2.48 and later rewrites the file on `worktree move`, and the
// shared scan takes a tree with a new .git for one just made.
type asBeforeTheMove struct {
	sys.System
	tree string // the moved tree's real path
	made time.Time
}

func (s asBeforeTheMove) Stat(path string) (fs.FileInfo, error) {
	info, err := s.System.Stat(path)
	if err != nil || filepath.Base(path) != ".git" {
		return info, err
	}
	if real, err := s.Realpath(filepath.Dir(path)); err == nil && real == s.tree {
		return dated{info, s.made}, nil
	}
	return info, nil
}

type dated struct {
	fs.FileInfo
	at time.Time
}

func (d dated) ModTime() time.Time { return d.at }

func equal(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// save gives a ref to every commit the worktree names (HEAD, its reflog,
// refs/worktree/*) that no branch, tag or remote ref reaches.
func (c *collector) save(clone, tree string) ([]string, error) {
	unsaved := errors.New("its commits could not be saved")
	head := git(c.g, tree, "rev-parse", "HEAD")
	log := git(c.g, tree, "log", "-g", "--no-show-signature", "--format=%H", "HEAD")
	refs := git(c.g, tree, "for-each-ref", "--format=%(objecttype) %(objectname) %(*objectname)", "refs/worktree/")
	if !head.OK() || !log.OK() || !refs.OK() {
		return nil, unsaved
	}
	commits := strings.Fields(string(head.Stdout) + string(log.Stdout))
	var lost []string // objects rev-list cannot judge
	for _, line := range strings.Split(string(refs.Stdout), "\n") {
		switch fields := strings.Fields(line); {
		case len(fields) == 0:
		case fields[0] == "commit":
			commits = append(commits, fields[1])
		default: // a tag, tree or blob
			lost = append(lost, fields[1])
		}
	}
	reached := c.g.Run(sys.RunOpts{Argv: []string{"git", "-C", clone, "rev-list", "--stdin", "--not", "--branches", "--tags",
		"--remotes"}, Stdin: []byte(strings.Join(commits, "\n") + "\n")})
	if !reached.OK() {
		return nil, unsaved
	}
	unreachable := map[string]bool{}
	for _, sha := range strings.Fields(string(reached.Stdout)) {
		unreachable[sha] = true
	}
	for _, sha := range commits {
		if unreachable[sha] {
			lost = append(lost, sha)
		}
	}
	slices.Sort(lost)
	var saved []string
	for _, sha := range slices.Compact(lost) {
		ref := "refs/machine/kept/" + sha
		if !git(c.g, clone, "update-ref", ref, sha).OK() {
			return nil, unsaved
		}
		saved = append(saved, ref)
	}
	return saved, nil
}

// listed is whether git still lists the worktree.
func (c *collector) listed(clone, tree string) bool {
	list := git(c.g, clone, "worktree", "list", "--porcelain")
	real := c.realpath(tree)
	for _, line := range strings.Split(string(list.Stdout), "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok && c.realpath(path) == real {
			return true
		}
	}
	return false
}

// untouched is whether a removal that failed deleted nothing that matters. One
// that was stopped is never taken to have.
func (c *collector) untouched(it *item, tree string, removed sys.RunResult) bool {
	if removed.TimedOut || removed.ExitCode < 0 {
		return false
	}
	deleted := git(c.g, tree, "ls-files", "--deleted", "-z")
	ignored, err := c.ignoredIn(c.g, it.Repo, tree)
	return deleted.OK() && len(deleted.Stdout) == 0 && err == nil && fingerprint(ignored) == fingerprint(it.Ignored)
}

// message is git's own, on one line.
func message(r sys.RunResult) string {
	text := strings.TrimSpace(string(r.Stderr))
	if text == "" {
		return fmt.Sprintf("git exited %d", r.ExitCode)
	}
	return visible(strings.ReplaceAll(text, "\n", " "))
}
