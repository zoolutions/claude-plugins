package rigor

import (
	"errors"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// git runs git with literal pathspecs and unquoted paths, its output read
// as UTF-8 with invalid bytes replaced.
func git(system sys.System, root string, args ...string) (string, error) {
	argv := append([]string{"git", "-C", root, "--literal-pathspecs", "-c", "core.quotePath=false"}, args...)
	out, err := run(system, argv, args)
	return rubyish.Scrub(out), err
}

// gitPaths runs git for -z path lists: a path that is not UTF-8 cannot be
// matched or diffed reliably.
func gitPaths(system sys.System, root string, args ...string) (string, error) {
	out, err := run(system, append([]string{"git", "-C", root}, args...), args)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(out) {
		return "", &GitError{"a changed path is not UTF-8"}
	}
	return string(out), nil
}

func run(system sys.System, argv, args []string) ([]byte, error) {
	res := system.Run(sys.RunOpts{Argv: argv})
	switch {
	case res.StartErr != nil:
		return nil, startError(res.StartErr)
	case !res.OK():
		return nil, &GitError{"git " + strings.Join(args, " ") + ": " + rubyish.Strip(string(res.Stderr))}
	}
	return res.Stdout, nil
}

func resolveCommit(system sys.System, top, since string) (string, error) {
	out, err := git(system, top, "rev-parse", "--verify", "--quiet", since+"^{commit}")
	return rubyish.Strip(out), err
}

// collectChanges is committed, staged, unstaged and untracked work against
// the merge base, one diff per path; see rigor.rb's collect_changes.
func collectChanges(system sys.System, top, mergeBase string) ([]change, error) {
	raw, err := gitPaths(system, top, "diff", "-M", "--name-status", "-z", mergeBase)
	if err != nil {
		return nil, err
	}
	var changes []change
	for _, e := range nameStatus(raw) {
		c, err := diffChange(system, top, e, mergeBase)
		if err != nil {
			return nil, err
		}
		changes = append(changes, c)
	}
	raw, err = gitPaths(system, top, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	for _, path := range nameList(raw) {
		lines, unscanned, err := untrackedLines(system, rubyish.Join(top, path))
		if err != nil {
			return nil, err
		}
		changes = append(changes, change{path: path, added: lines, unscanned: unscanned, removed: []string{}})
	}
	sortByPath(changes)
	return changes, nil
}

// collectCommits is each first-parent, non-merge commit since sha, diffed
// against its own parent.
func collectCommits(system sys.System, top, sha string) ([]change, error) {
	out, err := git(system, top, "rev-list", "--first-parent", "--no-merges", sha+"..HEAD")
	if err != nil {
		return nil, err
	}
	var changes []change
	for _, commit := range strings.Fields(out) {
		raw, err := gitPaths(system, top, "diff", "-M", "--name-status", "-z", commit+"^", commit)
		if err != nil {
			return nil, err
		}
		for _, e := range nameStatus(raw) {
			c, err := diffChange(system, top, e, commit+"^", commit)
			if err != nil {
				return nil, err
			}
			changes = append(changes, c)
		}
	}
	sortByPath(changes)
	return changes, nil
}

// sortByPath is sort_by(&:path), stable (Ruby's is not: equal paths from
// two commits may come in another order there).
func sortByPath(changes []change) {
	sort.SliceStable(changes, func(i, j int) bool { return changes[i].path < changes[j].path })
}

type entry struct{ path, oldPath string }

func diffChange(system sys.System, top string, e entry, revs ...string) (change, error) {
	args := append([]string{"diff", "-M", "-U0", "--no-color", "--no-ext-diff"}, revs...)
	args = append(args, "--")
	if e.oldPath != "" {
		args = append(args, e.oldPath)
	}
	args = append(args, e.path)
	diff, err := git(system, top, args...)
	if err != nil {
		return change{}, err
	}
	added, removed := diffLines(diff)
	return change{path: e.path, oldPath: e.oldPath, added: added, removed: removed}, nil
}

func nameList(raw string) []string {
	var out []string
	for _, name := range strings.Split(raw, "\x00") {
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// nameStatus reads `git diff --name-status -z`: a rename or copy carries
// its old path first.
func nameStatus(raw string) []entry {
	fields := rubyish.SplitString(raw, "\x00")
	shift := func() string {
		if len(fields) == 0 {
			return ""
		}
		f := fields[0]
		fields = fields[1:]
		return f
	}
	var entries []entry
	for len(fields) > 0 {
		status := shift()
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			old := shift()
			entries = append(entries, entry{path: shift(), oldPath: old})
		} else {
			entries = append(entries, entry{path: shift()})
		}
	}
	return entries
}

// diffLines is the added and removed lines of a -U0 diff: a file section's
// header runs from `diff --git` to its first hunk.
func diffLines(diff string) (added, removed []string) {
	added, removed = []string{}, []string{}
	inHunk := false
	for _, line := range rubyish.Lines(diff) {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			inHunk = false
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case inHunk && strings.HasPrefix(line, "+"):
			added = append(added, rubyish.Chomp(line[1:]))
		case inHunk && strings.HasPrefix(line, "-"):
			removed = append(removed, rubyish.Chomp(line[1:]))
		}
	}
	return added, removed
}

// untrackedLines reads a new file up to maxUntrackedBytes: a larger one is
// unscanned (critical), a binary one (a NUL in those bytes) has no lines.
func untrackedLines(system sys.System, full string) ([]string, bool, error) {
	if !isFile(system, full) {
		return []string{}, false, nil
	}
	data, err := system.ReadFileHead(full, maxUntrackedBytes+1)
	if err != nil {
		return nil, false, openError(err, full)
	}
	switch {
	case len(data) == 0 || strings.Contains(string(data), "\x00"):
		return []string{}, false, nil
	case len(data) > maxUntrackedBytes:
		return []string{}, true, nil
	}
	lines := []string{}
	for _, line := range rubyish.Lines(rubyish.Scrub(data)) {
		lines = append(lines, rubyish.Chomp(line))
	}
	return lines, false, nil
}

// startError is the SystemCallError Open3 raises when git cannot start:
// Errno::ENOENT when it is not found, else the errno exec failed with
// ("Permission denied - git").
func startError(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) && errno != syscall.ENOENT {
		msg := errno.Error()
		return errors.New(strings.ToUpper(msg[:1]) + msg[1:] + " - git")
	}
	return errors.New("No such file or directory - git")
}
