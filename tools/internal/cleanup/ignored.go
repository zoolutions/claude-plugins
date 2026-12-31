package cleanup

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
)

// allowlisted is an ignored file --auto deletes unread: narrower than the
// shared list of what a build makes again.
func allowlisted(name string) bool {
	parts := strings.Split(name, "/")
	last := parts[len(parts)-1]
	if last == ".DS_Store" || strings.HasSuffix(last, ".log") {
		return true
	}
	folders := parts[:len(parts)-1]
	for i, part := range folders {
		if slices.Contains([]string{"node_modules", "DerivedData", "coverage", ".next"}, part) {
			return true
		}
		if i+1 < len(folders) && (part == "vendor" && folders[i+1] == "bundle" || part == "tmp" && folders[i+1] == "cache") {
			return true
		}
	}
	return false
}

// ignoredIn is every ignored file of the worktree outside the allowlist, file
// by file, each compared with the primary checkout's.
func (e *env) ignoredIn(g *guard, clone, tree string) ([]ignoredFile, error) {
	listing := git(g, tree, "ls-files", "--others", "--ignored", "--exclude-standard", "-z")
	if !listing.OK() {
		return nil, errors.New("git could not list the ignored files")
	}
	var files []ignoredFile
	for _, name := range strings.Split(string(listing.Stdout), "\x00") {
		if name == "" || allowlisted(name) {
			continue
		}
		info, err := e.system.Lstat(tree + "/" + strings.TrimSuffix(name, "/"))
		if err != nil {
			return nil, errors.New("could not read the ignored file " + name)
		}
		files = append(files, ignoredFile{Path: name, Size: info.Size(), Mtime: info.ModTime(),
			Same: e.copyOfPrimary(clone, tree, name)})
	}
	return files, nil
}

// copyOfPrimary is whether the primary checkout holds its own file with the
// same bytes: not the worktree's file under another name.
func (e *env) copyOfPrimary(clone, tree, name string) bool {
	here, there := tree+"/"+name, clone+"/"+name
	mine, err := e.system.Lstat(here)
	if err != nil || !mine.Mode().IsRegular() {
		return false
	}
	theirs, err := e.system.Stat(there)
	if err != nil || !theirs.Mode().IsRegular() || theirs.Size() != mine.Size() || os.SameFile(mine, theirs) {
		return false
	}
	real, err := e.system.Realpath(there)
	if err != nil || inside(real, e.realpath(tree)) {
		return false
	}
	a, errA := e.system.ReadFile(here)
	b, errB := e.system.ReadFile(there)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}
