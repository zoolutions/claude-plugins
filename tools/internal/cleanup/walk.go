package cleanup

import (
	"io/fs"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

const (
	walkEntries = 500_000
	walkTime    = 30 * time.Second
)

// walk calls visit for everything below root, never through a link, and goes
// into a folder when visit says so. It returns "" or why the walk is not
// whole.
func walk(system sys.System, root string, visit func(path string, info fs.FileInfo) bool) string {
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
			info, err := entry.Info()
			if err != nil {
				return "could not read " + path
			}
			if visit(path, info) && info.IsDir() {
				folders = append(folders, path)
			}
		}
	}
	return ""
}
