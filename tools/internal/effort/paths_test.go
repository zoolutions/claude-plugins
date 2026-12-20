package effort

import (
	"io/fs"
	"os"
	osuser "os/user"
	"path/filepath"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// placed is the machine with its working directory spelled as given (as
// os.Getwd returns $PWD) and only the listed variables set.
type placed struct {
	sys.Real
	dir string
	env map[string]string
}

func (a placed) Getwd() (string, error) { return a.dir, nil }

func (a placed) Stat(path string) (fs.FileInfo, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.dir, path)
	}
	return a.Real.Stat(path)
}

func (a placed) Getenv(key string) (string, bool) {
	v, ok := a.env[key]
	return v, ok
}

// Ruby's File.expand_path reads getcwd, the physical directory: a relative
// --session from a directory reached through a symlink names the same file
// the branch scan finds, so it counts once.
func TestARelativeSessionFromASymlinkedDirectoryCountsOnce(t *testing.T) {
	tr := newTree(t)
	tr.worktreeSession()
	real, err := filepath.EvalSymlinks(filepath.Join(tr.projects, worktreeDir))
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	projects, _ := filepath.EvalSymlinks(tr.projects)
	tr.projects = projects
	tr.env = newEnv(placed{dir: link})
	found := tr.find(pickOpts{explicit: []string{"s1.jsonl"}})
	var sessions int
	for _, f := range found.Files() {
		if filepath.Base(f) == "s1.jsonl" {
			sessions++
		}
	}
	if sessions != 1 {
		t.Errorf("s1.jsonl found %d times: %q", sessions, found.Files())
	}
}

// On a case-insensitive disk, a directory entered in another case is still
// the disk's spelling to getcwd, as to Ruby's Dir.pwd.
func TestTheWorkingDirectoryIsSpelledAsOnDisk(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	onDisk := filepath.Join(dir, "CaseDir")
	if err := os.Mkdir(onDisk, 0o755); err != nil {
		t.Fatal(err)
	}
	miscased := filepath.Join(dir, "casedir")
	if _, err := os.Stat(miscased); err != nil {
		t.Skip("a case-sensitive disk")
	}
	t.Chdir(miscased)
	t.Setenv("PWD", miscased)
	if got := newEnv(sys.Real{}).cwd(); got != onDisk {
		t.Errorf("cwd = %q, want %q", got, onDisk)
	}
}

// Dir.home: HOME when set, even empty; the passwd entry when unset.
func TestTheProjectsDirectoryFollowsDirHome(t *testing.T) {
	u, err := osuser.Current()
	if err != nil {
		t.Skip(err)
	}
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"HOME": "/h"}, "/h/.claude/projects"},
		{map[string]string{"HOME": ""}, "/.claude/projects"},
		{map[string]string{}, filepath.Join(u.HomeDir, ".claude", "projects")},
		{map[string]string{"CLAUDE_CONFIG_DIR": "/c"}, "/c/projects"},
		{map[string]string{"CLAUDE_PROJECTS_DIR": "/p", "HOME": "/h"}, "/p"},
	} {
		if got := newEnv(placed{env: c.env}).projectsDir(); got != c.want {
			t.Errorf("%v: %q, want %q", c.env, got, c.want)
		}
	}
	if _, err := newEnv(placed{dir: "/", env: map[string]string{"HOME": "rel"}}).expandPath("~/x"); err == nil {
		t.Error(`File.expand_path("~/x") raises on a HOME that is not absolute`)
	}
}

// File.expand_path keeps a leading run of slashes (Ruby 3.4's answers), so
// `--session //x` and `--session /x` are two files, as in Ruby.
func TestExpandPathKeepsLeadingSlashes(t *testing.T) {
	e := newEnv(placed{dir: "/"})
	for in, want := range map[string]string{
		"//a/b": "//a/b", "///a/b": "///a/b", "////a//b/../c": "////a/c", "//a/..": "/", "//": "//", "//..": "//",
		"//../a": "//a", "///a/./b/": "///a/b", "//a/b/..": "//a", "///x/../y": "/y", "//a/b/c/../../d": "//a/d",
		"/a//b": "/a/b", "/a/../..": "/",
	} {
		if got, err := e.expandPath(in); err != nil || got != want {
			t.Errorf("expand_path(%q) = %q %v, want %q", in, got, err, want)
		}
	}
}

// A relative or ~ path joins the cwd or HOME as File.expand_path does
// (Ruby 3.4's answers): no slash doubled at a root, HOME kept as written
// unless nothing follows it.
func TestExpandPathJoinsCwdAndHomeAsRuby(t *testing.T) {
	for _, c := range []struct{ dir, home, in, want string }{
		{"/", "/h", "a/b", "/a/b"}, {"/", "/h", ".", "/"}, {"/", "/h", "..", "/"}, {"/w", "/h", "a/../b", "/w/b"},
		{"/", "/", "~/x", "/x"}, {"/", "/", "~", "/"}, {"/", "/", "~/../y", "/y"},
		{"/", "//", "~/x", "//x"}, {"/", "//", "~", "//"}, {"/", "//", "~/", "//"}, {"/", "//", "~/../y", "//y"},
		{"/", "/h/", "~/x", "/h/x"}, {"/", "/h/", "~", "/h"}, {"/", "/h/", "~/../y", "/y"},
		{"/", "/h/.", "~/../c", "/h/c"}, {"/", "/h/../i", "~/..", "/h/.."}, {"/", "//..", "~/..", "/"},
		{"/", "/h/./i", "~/../x", "/h/./x"}, {"/", "/h/..", "~/x", "/h/../x"}, {"/", "/h/.", "~", "/h/."},
		{"/", "///h//", "~/x", "///h//x"}, {"/", "///h//", "~", "///h/"}, {"/", "///h//", "~/", "///h/"}, {"/", "///h//", "~/../y", "/y"},
	} {
		e := newEnv(placed{dir: c.dir, env: map[string]string{"HOME": c.home}})
		if got, err := e.expandPath(c.in); err != nil || got != c.want {
			t.Errorf("cwd %s HOME %s expand_path(%q) = %q %v, want %q", c.dir, c.home, c.in, got, err, c.want)
		}
	}
}
