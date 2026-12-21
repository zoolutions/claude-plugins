package worktrees

import "github.com/zoolutions/claude-plugins/tools/internal/rubyish"

// dangling is the directories under .claude/worktrees that git does not
// know.
func (r *repository) dangling(trees []Tree) []Manual {
	known := []string{r.sys.Realpath(r.main)}
	for _, tree := range trees {
		known = append(known, r.sys.Realpath(*tree.Path))
	}
	root := rubyish.Join(rubyish.Join(r.main, ".claude"), "worktrees")
	return r.unknownBelow(root, known)
}

// unknownBelow looks into a folder that only groups worktrees; a link is
// never followed, only reported (by lstat: on macOS a realpath may spell a
// plain folder's name differently).
func (r *repository) unknownBelow(parent string, known []string) []Manual {
	found := []Manual{}
	for _, dir := range r.sys.Children(parent) {
		link := r.sys.IsSymlink(dir)
		if !link && !r.sys.IsDir(dir) {
			continue
		}
		real := r.sys.Realpath(dir)
		if link {
			found = append(found, Manual{dir, r.linkReason(dir, real)})
			continue
		}
		if contains(known, real) {
			continue
		}
		grouping := false
		for _, path := range known {
			if inside(path, real) {
				grouping = true
				break
			}
		}
		if grouping {
			found = append(found, r.unknownBelow(dir, known)...)
			continue
		}
		found = append(found, Manual{dir, r.danglingReason(dir)})
	}
	return found
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// linkReason: realpath gives back the link itself when its target is gone.
func (r *repository) linkReason(dir, real string) string {
	if real == dir {
		target, _ := r.sys.Readlink(dir)
		return "a broken link to " + target
	}
	return "a link to " + real
}

func (r *repository) danglingReason(dir string) string {
	dotGit := rubyish.Join(dir, ".git")
	if r.sys.IsDir(dotGit) {
		return "a separate clone inside .claude/worktrees"
	}
	text, _ := r.sys.Read(dotGit)
	m := gitdirLine.FindStringSubmatch(text)
	if m == nil {
		return "no .git file; not registered in git worktree list"
	}
	gitdir := expandPath(r.sys, rubyish.Strip(m[1]), dir)
	if !r.sys.IsDir(gitdir) {
		return "its .git points at " + gitdir + ", which is gone"
	}
	return "not registered in git worktree list"
}
