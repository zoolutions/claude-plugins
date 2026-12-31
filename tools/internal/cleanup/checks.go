package cleanup

import (
	"bytes"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// checkTree is what on disk keeps the worktree at real: a repository inside
// it, or a folder that could be only partly removed. unchecked is set when
// the walk was not whole.
func (e *env) checkTree(real string) (keep []string, unchecked bool) {
	nested, foreign := "", ""
	removable := func(path string, info fs.FileInfo) {
		uid, ok := e.owner(info)
		shut := info.IsDir() && (info.Mode().Perm()&0o200 == 0 || !e.system.Writable(path))
		if foreign == "" && (!ok || uid != e.uid || shut) {
			foreign = path
		}
	}
	stuck := ""
	fixed := func(path string, info fs.FileInfo) {
		if stuck == "" && pinned(info) {
			stuck = path
		}
	}
	info, err := e.system.Lstat(real)
	if err != nil {
		return []string{"could not read " + real}, true
	}
	removable(real, info)
	fixed(real, info)
	problem := walk(e.system, real, func(path string, entry fs.DirEntry) (bool, error) {
		info, err := entry.Info()
		if err != nil {
			return false, err
		}
		rel := strings.TrimPrefix(path, real+"/")
		if nested == "" && info.Name() == ".git" && rel != ".git" && !dependency(rel) {
			nested = rel
		}
		if nested == "" && info.Name() == "HEAD" && info.Mode().IsRegular() && !dependency(rel) && e.bare(filepath.Dir(path)) {
			nested = filepath.Dir(rel)
		}
		fixed(path, info)
		removable(path, info)
		return true, nil
	})
	if nested != "" {
		keep = append(keep, "holds a nested repository: "+nested)
	}
	if foreign != "" {
		keep = append(keep, "a file or folder is not yours, or a folder is not writable: "+foreign)
	}
	if stuck != "" {
		keep = append(keep, "a file is immutable or append-only: "+stuck)
	}
	if problem != "" {
		keep = append(keep, problem)
	}
	return keep, problem != ""
}

// bare is whether dir, which holds a HEAD, is a repository without a .git.
func (e *env) bare(dir string) bool {
	for _, name := range []string{"/objects", "/refs"} {
		if info, err := e.system.Lstat(dir + name); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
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
	problem := walk(e.system, clone, func(path string, entry fs.DirEntry) (bool, error) {
		if entry.Type()&fs.ModeSymlink != 0 {
			links = append(links, link{path, e.leadsTo(path)})
		}
		return entry.Name() != ".git" && path != clone+"/.claude/worktrees" && !worktrees[path], nil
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

// hiddenEdits is the files git status may not show a change of and which are
// unlike their index blob: flagged skip-worktree or assume-unchanged, or
// behind a clean filter. submodules is whether the index holds one.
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
	var regular []string
	for name, b := range index {
		if strings.HasPrefix(b.mode, "100") && !slices.Contains(differs, name) {
			regular = append(regular, name)
		}
	}
	slices.Sort(regular)
	filtered, err := e.filtered(g, path, regular, func(name string) string { return index[name].id })
	if err != nil {
		return nil, false, err
	}
	return append(differs, filtered...), submodules, nil
}

// filtered is the files of names behind a filter attribute that are not what
// checking their blob out writes: a clean filter that loses something hides it
// from git status. lfs loses nothing, and its checkout may download.
func (e *env) filtered(g *guard, tree string, names []string, id func(string) string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	attrs := g.Run(sys.RunOpts{Argv: []string{"git", "-C", tree, "check-attr", "-z", "--stdin", "filter"},
		Stdin: []byte(strings.Join(names, "\x00") + "\x00")})
	if !attrs.OK() {
		return nil, errUnread
	}
	var differs []string
	fields := strings.Split(string(attrs.Stdout), "\x00") // name, attribute, value
	for i := 0; i+2 < len(fields); i += 3 {
		name, value := fields[i], fields[i+2]
		if slices.Contains([]string{"unspecified", "unset", "set", "lfs"}, value) {
			continue
		}
		info, err := e.system.Lstat(tree + "/" + name)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
			continue // git status shows that
		}
		written := git(g, tree, "cat-file", "--filters", "--path="+name, id(name))
		mine, errMine := e.system.ReadFile(tree + "/" + name)
		if err != nil || errMine != nil || !written.OK() {
			return nil, errUnread
		}
		if !bytes.Equal(mine, written.Stdout) {
			differs = append(differs, name)
		}
	}
	return differs, nil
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
