//go:build !windows

package sys_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// Writable is access(2) W_OK, as Ruby's File.writable? asks: a directory
// that is writable but not searchable passes.
func TestRealWritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	dir := t.TempDir()
	for name, mode := range map[string]os.FileMode{"open": 0o755, "locked": 0o555, "blind": 0o200} {
		path := filepath.Join(dir, name)
		os.Mkdir(path, 0o755)
		os.Chmod(path, mode)
		t.Cleanup(func() { os.Chmod(path, 0o755) })
	}
	real := sys.Real{}
	for path, want := range map[string]bool{"open": true, "locked": false, "blind": true, "missing": false} {
		if got := real.Writable(filepath.Join(dir, path)); got != want {
			t.Errorf("Writable(%s) = %v, want %v", path, got, want)
		}
	}
}
