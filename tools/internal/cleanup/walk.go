package cleanup

import (
	"io/fs"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

const (
	walkEntries = 5_000_000
	walkTime    = 2 * time.Minute
)

// walk calls visit for everything below root, never through a link, and goes
// into a folder when visit says so. It returns "" or why the walk is not
// whole. An entry's Info is a system call each: visit asks only when it must.
func walk(system sys.System, root string, visit func(path string, entry fs.DirEntry) (bool, error)) string {
	deadline := system.Now().Add(walkTime)
	seen := 0
	folders := []string{root}
	for len(folders) > 0 {
		folder := folders[len(folders)-1]
		folders = folders[:len(folders)-1]
		entries, err := system.ReadDir(folder)
		if err != nil {
			return "could not read " + folder
		}
		for _, entry := range entries {
			if seen++; seen > walkEntries || system.Now().After(deadline) {
				return "the walk of " + root + " hit its limit"
			}
			path := folder + "/" + entry.Name()
			enter, err := visit(path, entry)
			if err != nil {
				return "could not read " + path
			}
			if enter && entry.IsDir() {
				folders = append(folders, path)
			}
		}
	}
	return ""
}
