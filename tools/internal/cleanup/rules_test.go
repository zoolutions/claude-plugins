package cleanup

// One test for each rule no other test would miss.

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// The reflog, refs/worktree and an annotated tag there each hold an object
// nothing else does.
func TestR6EachSourceOfSavedCommits(t *testing.T) {
	w := newWorld(t)
	path := w.worktree("fix-a")
	w.git(path, "checkout", "-q", "--detach")
	reflog := w.commit(path, "only in the reflog")
	w.git(path, "checkout", "-q", "fix-a")
	note := w.git(path, "commit-tree", "-m", "only under refs/worktree", "HEAD^{tree}")
	w.git(path, "update-ref", "refs/worktree/note", note)
	w.git(path, "tag", "-a", "-m", "annotated", "gone", "HEAD")
	tag := w.git(path, "rev-parse", "refs/tags/gone")
	w.git(path, "update-ref", "refs/worktree/tag", tag)
	w.git(path, "tag", "-d", "gone")
	w.pr(path, "MERGED")
	code, out, errw := w.run("--auto")
	if code != 0 || !strings.HasPrefix(out, "removed "+path) {
		t.Fatalf("= %d %q %q", code, out, errw)
	}
	for name, sha := range map[string]string{"reflog": reflog, "refs/worktree": note, "tag": tag} {
		if got := w.git(w.app, "for-each-ref", "--format=%(objectname)", "refs/machine/kept/"+sha); got != sha {
			t.Errorf("%s: %s is not kept", name, sha)
		}
	}
}

func TestACommitThatCannotBeSavedStopsTheRemoval(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.git(path, "update-ref", "refs/worktree/note", w.git(path, "commit-tree", "-m", "note", "HEAD^{tree}"))
	w.answer = func(argv []string) (sys.RunResult, bool) {
		return sys.RunResult{ExitCode: 128}, slices.Contains(argv, "update-ref")
	}
	code, out, _ := w.run("--auto")
	if code != 1 || out != "refused "+path+": its commits could not be saved\n" {
		t.Errorf("= %d %q", code, out)
	}
	w.exists(path+"/fix-a.txt", true)
	w.exists(path+suffix, false)
}

func TestR8TheRecheckLooksAgain(t *testing.T) {
	moved := func(argv []string) bool {
		return slices.Contains(argv, "move") && strings.HasSuffix(argv[len(argv)-1], suffix)
	}
	cases := map[string]struct {
		why    string
		inject func(w *world, path string)
	}{
		"hidden edit": {"index changed", func(w *world, path string) {
			w.git(path+suffix, "update-index", "--skip-worktree", "README")
			w.write(path+suffix+"/README", "mine\n")
		}},
		"process list": {"process list could not be read", func(w *world, path string) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.answer = func(argv []string) (sys.RunResult, bool) { return sys.RunResult{ExitCode: 1}, argv[0] == "ps" }
		}},
		// Nothing after the move asks for the commit's time and minds: only
		// the last look at the timeouts does.
		"a late timeout": {"timed out", func(w *world, path string) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.answer = timeoutOf("--format=%ct")
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			path := w.merged("fix-a")
			w.after = func(argv []string) {
				if moved(argv) {
					c.inject(w, path)
				}
			}
			code, out, errw := w.run("--auto")
			if code != 1 || !strings.HasPrefix(out, "refused "+path+": ") || !strings.Contains(out, c.why) {
				t.Errorf("= %d %q %q", code, out, errw)
			}
			w.exists(path+"/fix-a.txt", true)
		})
	}
}

func TestIdleCountsHEADItsReflogAndIgnoredFiles(t *testing.T) {
	for _, name := range []string{"HEAD", "logs/HEAD", "ignored"} {
		t.Run(name, func(t *testing.T) {
			w, path, old := aged(t)
			w.write(w.app+"/.env", "KEY=1\n")
			w.write(path+"/.env", "KEY=1\n")
			w.age(old)
			w.is(path, "safe", "")
			recent := w.app + "/.git/worktrees/fix-a/" + name
			if name == "ignored" {
				recent = path + "/.env"
			}
			if err := os.Chtimes(recent, time.Now(), time.Now()); err != nil {
				t.Fatal(err)
			}
			w.is(path, "ask", "idle less than 1d")
		})
	}
}

func TestACommandLineNamingThePathKeeps(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.rows = []string{"999999 1 999999 0 00:01 ?? tail -f " + path + "/x.log"}
	w.is(path, "keep", "command line")
}

func TestC8APID1ThatIsNotInitAsks(t *testing.T) {
	w := newWorld(t)
	w.linux, w.pid1 = true, "/usr/lib/systemd/systemd --user"
	path := w.merged("fix-a")
	w.is(path, "safe", "")
	w.pid1 = "bwrap --unshare-pid"
	w.is(path, "ask", "PID 1 is not init")
}

func TestCleanScratchRootsAreAutomatic(t *testing.T) {
	w := newWorld(t)
	path := w.base + "/scratch/spike"
	w.git(w.app, "worktree", "add", "-q", "-b", "spike", path)
	w.commit(path, "spike")
	w.pr(path, "MERGED")
	w.is(path, "ask", "outside the automatic folders")
	w.write(w.base+"/config/machine/config.json", `{"clean_scratch_roots":["`+w.base+`/scratch"]}`)
	w.is(path, "safe", "")
}

func TestEveryCommandHasATimeLimitAndNoPrompt(t *testing.T) {
	w := newWorld(t)
	w.merged("fix-a")
	w.run("--auto")
	if len(w.ran) == 0 {
		t.Fatal("nothing ran")
	}
	for _, opts := range w.ran {
		if opts.Timeout <= 0 || !slices.Contains(opts.Env, "GIT_TERMINAL_PROMPT=0") {
			t.Errorf("%q: timeout %v, env %q", opts.Argv, opts.Timeout, opts.Env)
		}
	}
}

// slow is a machine where every look at the clock is an hour later.
type slow struct {
	sys.Real
	calls *int
}

func (s slow) Now() time.Time {
	*s.calls++
	return time.Unix(int64(*s.calls)*3600, 0)
}

func TestAWalkPastItsTimeIsNotWhole(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/a", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	visit := func(string, os.DirEntry) (bool, error) { return true, nil }
	if got := walk(slow{calls: new(int)}, dir, visit); !strings.Contains(got, "hit its limit") {
		t.Errorf("walk = %q", got)
	}
}

// crowded is a machine where dir holds more files than a large clone does.
type crowded struct {
	sys.Real
	dir string
}

func (c crowded) ReadDir(path string) ([]os.DirEntry, error) {
	if path != c.dir {
		return c.Real.ReadDir(path)
	}
	return slices.Repeat([]os.DirEntry{plain{}}, 1_000_000), nil
}

// plain is a file whose Info nobody may ask for: that is a system call each.
type plain struct{ os.DirEntry }

func (plain) Name() string               { return "a" }
func (plain) IsDir() bool                { return false }
func (plain) Type() os.FileMode          { return 0 }
func (plain) Info() (os.FileInfo, error) { return nil, os.ErrPermission }

func TestTheLinksOfALargeCloneAreAllRead(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(dir+"/public", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/elsewhere", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	e := &env{system: crowded{dir: dir + "/public"}}
	links, problem := e.linksOf(dir, nil)
	if problem != "" || len(links) != 1 || links[0] != (link{dir + "/link", "/elsewhere"}) {
		t.Errorf("= %v %q", links, problem)
	}
}

// On Linux the working directories come from /proc, not lsof.
func TestLinuxReadsWorkingDirectoriesFromProc(t *testing.T) {
	w := newWorld(t)
	w.linux, w.pid1 = true, "/sbin/init"
	path := w.merged("fix-a")
	w.is(path, "safe", "")
	w.rows = []string{fmt.Sprintf("999998 1 999998 %d 00:01 ?? agent", w.uid)}
	w.cwds[999998] = w.app
	w.is(path, "ask", "an agent session is open")
	w.cwds[999998] = path
	w.is(path, "keep", "")
	for _, argv := range w.argvs {
		if argv[0] == "lsof" {
			t.Error("lsof was asked")
		}
	}
}

func TestXDGFoldersAreAbsoluteOrTheHomeDefault(t *testing.T) {
	for _, c := range []struct{ value, home, want string }{
		{"/x", "/h", "/x"}, {"", "/h", "/h/.cache"}, {"x", "/h", "/h/.cache"}, {"x", "", ""}, {"", "h", ""},
	} {
		w := &world{env: map[string]string{"XDG_CACHE_HOME": c.value, "HOME": c.home}}
		if got := xdg(w, "XDG_CACHE_HOME", ".cache"); got != c.want {
			t.Errorf("%+v = %q", c, got)
		}
	}
}

func TestTheLockNeedsAHomeAndSaysWhatFailed(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.env = map[string]string{"HOME": "", "XDG_STATE_HOME": ""}
	if code, out, errw := w.run("--auto"); code != 1 || out != "" || !strings.Contains(errw, "HOME is not set") {
		t.Errorf("= %d %q %q", code, out, errw)
	}
	w.exists(path, true)
	if got := notLocked("/l", syscall.EWOULDBLOCK).Error(); got != "another run holds /l" {
		t.Errorf("held: %q", got)
	}
	if got := notLocked("/l", syscall.ENOTSUP).Error(); !strings.HasPrefix(got, "could not lock /l: ") {
		t.Errorf("unsupported: %q", got)
	}
}

func TestGitVariablesRefuseARemoval(t *testing.T) {
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE"} {
		w := newWorld(t)
		path := w.merged("fix-a")
		w.env = map[string]string{name: w.app + "/.git"}
		code, out, errw := w.run("--auto")
		if code != 1 || out != "" || !strings.Contains(errw, name+" is set") {
			t.Errorf("%s: %d %q %q", name, code, out, errw)
		}
		w.exists(path, true)
	}
}

func TestARootThatCannotBeReadIsSaid(t *testing.T) {
	w := newWorld(t)
	w.write(w.base+"/file", "x")
	w.mkdir(w.base + "/shut")
	os.Chmod(w.base+"/shut", 0)
	t.Cleanup(func() { os.Chmod(w.base+"/shut", 0o755) })
	roots := []string{w.base + "/nope", w.base + "/file"}
	if os.Getuid() != 0 {
		roots = append(roots, w.base+"/shut")
	}
	for _, root := range roots {
		for _, args := range [][]string{{}, {"--auto"}} {
			var out, errw bytes.Buffer
			code := newEnv(w, &out, &errw).run(append(slices.Clone(args), "--root="+root))
			if code != 1 || out.Len() != 0 || !strings.Contains(errw.String(), strconv.Quote(root)) {
				t.Errorf("%s %v: %d %q %q", root, args, code, out.String(), errw.String())
			}
		}
	}
}
