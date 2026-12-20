package load

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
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

// Past the system call's buffer $PWD is still not used, even where it names
// the directory through short symlinks: Ruby prints getcwd's own path.
func TestGetwdOnTheRealMachineIgnoresPWDPastTheBuffer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no $PWD on Windows")
	}
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(top)
	name := strings.Repeat("d", 200)
	four := strings.TrimSuffix(strings.Repeat(name+"/", 4), "/") // a relative symlink under 1,024 bytes
	alias := top
	for range 6 { // 24 levels: past macOS's 1,024 bytes and Linux's 4,096
		if err := os.MkdirAll(four, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(four, "l"); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Chdir(four); err != nil {
			t.Fatal(err)
		}
		alias += "/l"
	}
	t.Setenv("PWD", alias)
	if wd, err := getwd(sys.Real{}); wd != top+strings.Repeat("/"+name, 24) || err != nil {
		t.Errorf("getwd = %d bytes ending %q, %v", len(wd), wd[max(len(wd)-12, 0):], err)
	}
}

// Deeper than os.Getwd's walk goes (its "../../.." stops at 1,024 bytes):
// libc's getcwd still finds it for Ruby.
func TestGetwdOnTheRealMachineFindsADeepDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("MAX_PATH rules differ on Windows")
	}
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(top)
	for range 1100 { // syscall.Chdir: os.Chdir under test logs os.Getwd each time
		if err := os.Mkdir("ddd", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Chdir("ddd"); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PWD", "")
	before, err := os.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	want := top + strings.Repeat("/ddd", 1100)
	if wd, err := getwd(sys.Real{}); wd != want || err != nil {
		t.Errorf("getwd = %d bytes, %v; want %d", len(wd), err, len(want))
	}
	if after, err := os.Stat("."); err != nil || !os.SameFile(before, after) {
		t.Errorf("the working directory moved: %v", err)
	}
}

// So deep and without read permission (mode 300): libc's walk reads only
// the parents, so Ruby still finds it.
func TestGetwdOnTheRealMachineFindsADeepUnreadableDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("unix, not root")
	}
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(top)
	for range 1100 {
		if err := os.Mkdir("ddd", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Chdir("ddd"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(".", 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(".", 0o755) }) // runs here, before t.Chdir's
	t.Setenv("PWD", "")
	before, err := os.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	want := top + strings.Repeat("/ddd", 1100)
	if wd, err := getwd(sys.Real{}); wd != want || err != nil {
		t.Errorf("getwd = %d bytes, %v; want %d", len(wd), err, len(want))
	}
	if after, err := os.Stat("."); err != nil || !os.SameFile(before, after) {
		t.Errorf("the working directory moved: %v", err)
	}
}

// Climbing fails at an ancestor it cannot read (mode 311) past os.Getwd's
// reach: getcwd fails, as libc's does, and the working directory is where
// it was.
func TestGetwdOnTheRealMachineReturnsWhenTheClimbFails(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("unix, not root")
	}
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(top)
	for i := range 1100 {
		if err := os.Mkdir("ddd", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Chdir("ddd"); err != nil {
			t.Fatal(err)
		}
		if i == 600 {
			dir, err := os.Open(".") // a handle gives it back its read bit, however the test ends
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { dir.Chmod(0o755); dir.Close() })
			if err := dir.Chmod(0o311); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("PWD", "")
	before, err := os.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	if wd, err := getwd(sys.Real{}); err == nil {
		t.Errorf("getwd = %d bytes, no error", len(wd))
	}
	if after, err := os.Stat("."); err != nil || !os.SameFile(before, after) {
		t.Errorf("the working directory moved: %v", err)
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

// Under an ancestor without search permission macOS's getcwd fails with
// EACCES, so Ruby raises; Linux's answers, and Ruby goes on with the path.
func TestPwdOnTheRealMachineUnderAnUnsearchableAncestor(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("unix, not root")
	}
	parent := filepath.Join(t.TempDir(), "parent")
	child := filepath.Join(parent, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(child)
	if err := os.Chmod(parent, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(parent, 0o755) })
	wd, err := pwd(sys.Real{})
	raise, raised := err.(*Raise)
	switch {
	case runtime.GOOS == "darwin" && (!raised || raise.Class != "Errno::EACCES"):
		t.Errorf("macOS: pwd = %q, %v", wd, err)
	case runtime.GOOS == "linux" && (err != nil || filepath.Base(wd) != "child"):
		t.Errorf("Linux: pwd = %q, %v", wd, err)
	}
}
