package load

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// On the real machine the working directory is getcwd's, as Ruby's Dir.pwd
// reads it: a $PWD that names it through a symlink is not used.
func TestGetwdOnTheRealMachineIgnoresPWD(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no $PWD on Windows")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("PWD", link)
	if wd, err := getwd(sys.Real{}); wd != dir || err != nil {
		t.Errorf("getwd = %q, %v; want %q", wd, err, dir)
	}
}

// A working directory longer than the system call's buffer (macOS answers
// EINVAL, Linux ENAMETOOLONG) is found the slow way, as libc's getcwd finds
// it for Ruby.
func TestGetwdOnTheRealMachineFindsALongDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("MAX_PATH rules differ on Windows")
	}
	t.Chdir(t.TempDir())
	name := strings.Repeat("d", 200)
	for range 25 {
		if err := os.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PWD", "")
	wd, err := getwd(sys.Real{})
	if err != nil || len(wd) < 25*201 || !strings.HasSuffix(wd, "/"+name) {
		t.Errorf("getwd = %d bytes, %v", len(wd), err)
	}
}

// A working directory without read or search permission for its owner:
// macOS's getcwd fails with EACCES, and so does the port.
func TestGetwdOnTheRealMachineInAnUnreadableDirectory(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Geteuid() == 0 {
		t.Skip("macOS, not root")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	_, err := pwd(sys.Real{})
	if raise, ok := err.(*Raise); !ok || raise.Class != "Errno::EACCES" {
		t.Errorf("pwd: %v", err)
	}
}

// Under test a fake answers.
func TestGetwdAsksAFake(t *testing.T) {
	f := macos()
	f.Cwd = "/elsewhere"
	if wd, err := getwd(f); wd != "/elsewhere" || err != nil {
		t.Errorf("getwd = %q, %v", wd, err)
	}
}
