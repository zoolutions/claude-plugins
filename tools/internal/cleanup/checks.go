package cleanup

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

// checkTree is what on disk keeps the worktree at real: a repository inside
// it, or a folder that could be only partly removed. unchecked is set when
// the walk was not whole.
func (e *env) checkTree(real string) (keep []string, unchecked bool) {
	nested, foreign := "", ""
	folder := func(path string, info fs.FileInfo) {
		uid, ok := e.owner(info)
		if foreign == "" && (!ok || uid != e.uid || info.Mode().Perm()&0o200 == 0 || !e.system.Writable(path)) {
			foreign = path
		}
	}
	info, err := e.system.Lstat(real)
	if err != nil {
		return []string{"could not read " + real}, true
	}
	folder(real, info)
	problem := walk(e.system, real, func(path string, info fs.FileInfo) bool {
		rel := strings.TrimPrefix(path, real+"/")
		if nested == "" && info.Name() == ".git" && rel != ".git" && !dependency(rel) {
			nested = rel
		}
		if info.IsDir() {
			folder(path, info)
		}
		return true
	})
	if nested != "" {
		keep = append(keep, "holds a nested repository: "+nested)
	}
	if foreign != "" {
		keep = append(keep, "a folder is not writable or not yours: "+foreign)
	}
	if problem != "" {
		keep = append(keep, problem)
	}
	return keep, problem != ""
}

// dependency is a path inside node_modules or vendor/bundle, where a
// dependency's own checkout is normal.
func dependency(rel string) bool {
	rel = "/" + rel
	return strings.Contains(rel, "/node_modules/") || strings.Contains(rel, "/vendor/bundle/")
}

// link is a symlink of a primary checkout and where it leads.
type link struct{ path, target string }

// linksOf is every symlink of the clone's primary checkout, its worktrees
// and .git left out.
func (e *env) linksOf(clone string, worktrees map[string]bool) ([]link, string) {
	var links []link
	problem := walk(e.system, clone, func(path string, info fs.FileInfo) bool {
		if info.Mode()&fs.ModeSymlink != 0 {
			links = append(links, link{path, e.leadsTo(path)})
		}
		return info.Name() != ".git" && path != clone+"/.claude/worktrees" && !worktrees[path]
	})
	return links, problem
}

// leadsTo is a link's real target, or for a broken one what it names.
func (e *env) leadsTo(path string) string {
	if real, err := e.system.Realpath(path); err == nil {
		return real
	}
	target, err := e.system.Readlink(path)
	if err != nil {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Dir(path) + "/" + target
	}
	return filepath.Clean(target)
}

var errUnread = errors.New("git could not read the index")

// hiddenEdits is the files git status does not show a change of: flagged
// skip-worktree or assume-unchanged and unlike their index blob. submodules
// is whether the index holds one.
func (e *env) hiddenEdits(g *guard, path string) (differs []string, submodules bool, err error) {
	tags := git(g, path, "ls-files", "-v", "-z")
	staged := git(g, path, "ls-files", "-s", "-z")
	if !tags.OK() || !staged.OK() {
		return nil, false, errUnread
	}
	type blob struct{ mode, id string }
	index := map[string]blob{}
	for _, line := range strings.Split(string(staged.Stdout), "\x00") {
		meta, name, ok := strings.Cut(line, "\t")
		if fields := strings.Fields(meta); ok && len(fields) == 3 {
			index[name] = blob{fields[0], fields[1]}
			submodules = submodules || fields[0] == "160000"
		}
	}
	for _, line := range strings.Split(string(tags.Stdout), "\x00") {
		if len(line) < 3 {
			continue
		}
		tag, name := line[0], line[2:]
		skipped := tag == 'S' || tag == 's'
		assumed := tag >= 'a' && tag <= 'z'
		if !skipped && !assumed {
			continue
		}
		same, err := e.sameAsBlob(g, path, name, index[name].mode, index[name].id, skipped)
		if err != nil {
			return nil, false, err
		}
		if !same {
			differs = append(differs, name)
		}
	}
	return differs, submodules, nil
}

func (e *env) sameAsBlob(g *guard, tree, name, mode, id string, skipped bool) (bool, error) {
	info, err := e.system.Lstat(tree + "/" + name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// A sparse checkout leaves a skipped file out.
		return skipped, nil
	case err != nil:
		return false, err
	case mode == "160000":
		return true, nil
	case mode == "120000":
		target, err := e.system.Readlink(tree + "/" + name)
		blob := git(g, tree, "cat-file", "blob", id)
		if err != nil || !blob.OK() {
			return false, errUnread
		}
		return target == string(blob.Stdout), nil
	case !info.Mode().IsRegular():
		return false, nil
	}
	hashed := git(g, tree, "hash-object", "--", name)
	if !hashed.OK() {
		return false, errUnread
	}
	return strings.TrimSpace(string(hashed.Stdout)) == id, nil
}
