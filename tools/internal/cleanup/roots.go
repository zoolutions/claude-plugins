package cleanup

import (
	"path/filepath"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// automaticFolders is where, outside a clone's .claude/worktrees, --auto may
// act: the user cache folder, the temp roots and config's clean_scratch_roots.
// A folder that is empty, relative, /, or HOME or --root or above either is
// dropped: it would make everything automatic.
func automaticFolders(system sys.System, root string, config []string) []string {
	resolve := func(path string) string {
		if real, err := system.Realpath(path); err == nil {
			return real
		}
		return path
	}
	home, _ := system.Getenv("HOME")
	if !filepath.IsAbs(home) {
		return nil
	}
	home = filepath.Clean(home)
	cache, set := system.Getenv("XDG_CACHE_HOME")
	if !set {
		cache = home + "/.cache"
	}
	candidates := []string{cache, "/tmp", "/private/tmp"}
	if system.Platform() == "darwin" {
		candidates = append(candidates, home+"/Library/Caches")
	}
	tmpdir, _ := system.Getenv("TMPDIR")
	candidates = append(append(candidates, tmpdir), config...)

	protected := []string{home, resolve(home), filepath.Clean(root), resolve(root)}
	seen := map[string]bool{}
	var folders []string
next:
	for _, candidate := range candidates {
		if !filepath.IsAbs(candidate) {
			continue
		}
		folder := resolve(filepath.Clean(candidate))
		if folder == "/" || seen[folder] {
			continue
		}
		for _, p := range protected {
			if inside(p, folder) || inside(p, filepath.Clean(candidate)) {
				continue next
			}
		}
		seen[folder] = true
		folders = append(folders, folder)
	}
	return folders
}

// inside is whether path is dir or below it.
func inside(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// underAny is whether path is below one of the folders (not one of them).
func underAny(path string, folders []string) bool {
	for _, f := range folders {
		if path != f && inside(path, f) {
			return true
		}
	}
	return false
}
