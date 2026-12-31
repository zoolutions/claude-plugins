package cleanup

// What would lose the only copy of something.

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// An allowlisted name on a folder that holds tracked files is source, not a
// build folder.
func TestATrackedFolderIsNoBuildCache(t *testing.T) {
	w := newWorld(t)
	path := w.worktree("fix-a")
	w.write(path+"/src/coverage/policy.rb", "policy\n")
	w.commit(path, "policy")
	w.pr(path, "MERGED")
	w.write(path+"/src/coverage/.env", "ONLY-COPY\n")
	w.write(path+"/src/coverage/node_modules/a.js", "x")
	it := w.is(path, "ask", "ignored files: src/coverage/.env")
	if files := it["ignored"].([]any); len(files) != 1 {
		t.Errorf("ignored = %v", files)
	}
	w.run("--auto")
	w.exists(path+"/src/coverage/.env", true)
}

// The allowlist's two-folder names are held to the same rule.
func TestATrackedPairOfFoldersIsNoBuildCache(t *testing.T) {
	for _, folder := range []string{"vendor/bundle", "tmp/cache"} {
		t.Run(folder, func(t *testing.T) {
			w := newWorld(t)
			path := w.worktree("fix-a")
			w.write(path+"/"+folder+"/policy.rb", "policy\n")
			w.git(path, "add", "-f", folder+"/policy.rb")
			w.commit(path, "policy")
			w.pr(path, "MERGED")
			w.write(path+"/"+folder+"/.env", "ONLY-COPY\n")
			w.is(path, "ask", "ignored files: "+folder+"/.env")
			w.run("--auto")
			w.exists(path+"/"+folder+"/.env", true)
		})
	}
}

// The user confirmed the file as the report showed it, not a later one.
func TestAListedIgnoredFileEditedAfterTheMoveStopsTheRemoval(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.write(path+"/.env", "KEY=1\n")
	token := w.is(path, "ask", "ignored files: .env")["token"].(string)
	w.after = func(argv []string) {
		if slices.Contains(argv, "move") && strings.HasSuffix(argv[len(argv)-1], suffix) {
			w.write(path+suffix+"/.env", "KEY=1\nLATE=2\n")
		}
	}
	code, out, _ := w.run("--remove", token)
	if code != 1 || out != "refused "+path+": its ignored files changed\n" {
		t.Errorf("= %d %q", code, out)
	}
	w.exists(path+"/.env", true)
	w.exists(path+suffix, false)
}

func TestEditsACleanFilterHidesAreKept(t *testing.T) {
	w := newWorld(t)
	w.git(w.app, "config", "filter.blank.clean", "sed s/token=.*/token=/")
	path := w.worktree("fix-a")
	w.write(path+"/.gitattributes", "cfg filter=blank\n")
	w.write(path+"/cfg", "token=\n")
	w.commit(path, "cfg")
	w.pr(path, "MERGED")
	w.is(path, "safe", "")
	w.write(path+"/cfg", "token=ONLY-HERE\n")
	w.git(path, "add", "cfg") // the filter leaves the index as it was
	if status := w.git(path, "status", "--porcelain"); status != "" {
		t.Fatalf("the filter hides nothing: %q", status)
	}
	w.is(path, "keep", "cfg")
	w.run("--auto")
	w.exists(path+"/cfg", true)
}

// As git-lfs does, the filter stores a pointer made from the content: git
// status shows every edit, though the blob is not what is on disk.
func TestAnLFSFileIsNoHiddenEdit(t *testing.T) {
	w := newWorld(t)
	w.git(w.app, "config", "filter.lfs.clean", "cksum")
	path := w.worktree("fix-a")
	w.write(path+"/.gitattributes", "cfg filter=lfs\n")
	w.write(path+"/cfg", "large\n")
	w.commit(path, "cfg")
	w.pr(path, "MERGED")
	w.is(path, "safe", "")
	w.write(path+"/cfg", "ONLY-HERE\n")
	w.is(path, "keep", "uncommitted")
	w.run("--auto")
	w.exists(path+"/cfg", true)
}

func TestAnEditThatKeepsSizeAndTimeMakesTheTokenOld(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.write(path+"/.env", "KEY=1\n")
	token := w.token(path)
	info, err := os.Stat(path + "/.env")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // a coarse clock's step
	w.write(path+"/.env", "KEY=2\n")
	if err := os.Chtimes(path+"/.env", info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := w.run("--remove", token); code != 1 || !strings.Contains(out, "no worktree has this token now") {
		t.Errorf("= %d %q", code, out)
	}
	w.exists(path+"/.env", true)
}

func TestAnothersFileKeeps(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.write(path+"/build.log", "theirs\n")
	var out, errw bytes.Buffer
	e := newEnv(w, &out, &errw)
	e.isAgent = func(string) bool { return false }
	e.owner = func(info fs.FileInfo) (int, bool) {
		if info.Name() == "build.log" {
			return w.uid + 1, true
		}
		return ownerOf(info)
	}
	if code := e.run([]string{"--auto", "--root", w.code}); code != 0 || out.String() != "nothing to remove\n" {
		t.Errorf("= %d %q %q", code, out.String(), errw.String())
	}
	w.exists(path+"/build.log", true)
}

func TestSameBytesReadsWholeFiles(t *testing.T) {
	dir := t.TempDir()
	large := bytes.Repeat([]byte("x"), 200<<10)
	late := append(bytes.Clone(large[:len(large)-1]), 'y')
	for name, data := range map[string][]byte{"a": large, "b": large, "late": late, "short": large[:64<<10], "empty": nil} {
		if err := os.WriteFile(dir+"/"+name, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for other, want := range map[string]bool{"b": true, "late": false, "short": false, "empty": false, "none": false} {
		if got := sameBytes(dir+"/a", dir+"/"+other); got != want {
			t.Errorf("%s: %v", other, got)
		}
	}
}

// What makes a worktree safe, or was agreed to, may end while it is removed.
func TestAReasonThatAppearsStopsTheRemoval(t *testing.T) {
	cases := map[string]struct {
		why    string
		change func(w *world, path string)
	}{
		"an open PR": {"is open", func(w *world, path string) { w.pr(path+suffix, "OPEN") }},
		"a session": {"agent session is open", func(w *world, path string) {
			w.rows, w.cwds[999998] = append(w.rows, fmt.Sprintf("999998 1 999998 %d 00:01 ?? agent", w.uid)), w.app
		}},
	}
	for name, c := range cases {
		for _, mode := range []string{"--auto", "--remove"} {
			t.Run(name+mode, func(t *testing.T) {
				w := newWorld(t)
				path := w.merged("fix-a")
				args := []string{mode}
				if mode == "--remove" {
					w.write(path+"/.env", "KEY=1\n")
					args = append(args, w.token(path))
				}
				w.after = func(argv []string) {
					if slices.Contains(argv, "move") && strings.HasSuffix(argv[len(argv)-1], suffix) {
						c.change(w, path)
					}
				}
				code, out, _ := w.run(args...)
				if code != 1 || !strings.HasPrefix(out, "refused "+path+": ") || !strings.Contains(out, c.why) {
					t.Errorf("= %d %q", code, out)
				}
				w.exists(path+"/fix-a.txt", true)
				w.exists(path+suffix, false)
			})
		}
	}
}

func TestACopyThatIsOneNoLongerStopsTheRemoval(t *testing.T) {
	for name, change := range map[string]func(w *world){
		"changed": func(w *world) { w.write(w.app+"/.env", "API_KEY=2\n") },
		"removed": func(w *world) { os.Remove(w.app + "/.env") },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			path := w.merged("fix-a")
			w.write(w.app+"/.env", "API_KEY=1\n")
			w.write(path+"/.env", "API_KEY=1\n")
			w.after = func(argv []string) {
				if slices.Contains(argv, "move") && strings.HasSuffix(argv[len(argv)-1], suffix) {
					change(w)
				}
			}
			code, out, _ := w.run("--auto")
			if code != 1 || !strings.HasPrefix(out, "refused "+path+": ") {
				t.Errorf("= %d %q", code, out)
			}
			w.exists(path+"/.env", true)
		})
	}
}

func TestABareRepositoryKeeps(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.mkdir(path + "/tmp/cache")
	w.git(path+"/tmp/cache", "init", "-q", "--bare", "mine.git")
	deps := w.merged("fix-b")
	w.mkdir(deps + "/node_modules/dep")
	w.git(deps+"/node_modules/dep", "init", "-q", "--bare", "x.git")
	w.is(path, "keep", "nested repository: tmp/cache/mine.git")
	w.is(deps, "safe", "")
	w.run("--auto")
	w.exists(path+"/tmp/cache/mine.git/HEAD", true)
}

func TestAnImmutableFileKeeps(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("chflags is BSD's")
	}
	for _, flag := range []string{"uchg", "uappnd"} {
		t.Run(flag, func(t *testing.T) {
			w := newWorld(t)
			path := w.merged("fix-a")
			t.Cleanup(func() { exec.Command("chflags", "-R", "nouchg,nouappnd", w.base).Run() })
			if out, err := exec.Command("chflags", flag, path+"/fix-a.txt").CombinedOutput(); err != nil {
				t.Fatalf("chflags: %v %s", err, out)
			}
			w.is(path, "keep", "immutable or append-only: "+path+"/fix-a.txt")
			w.run("--auto")
			w.exists(path+"/fix-a.txt", true)
			w.exists(path+suffix, false)
		})
	}
}

// A removal that failed moves back only a tree that lost nothing.
func TestAHalfRemovedTreeIsSaidToBe(t *testing.T) {
	cases := map[string]struct {
		delete string
		result sys.RunResult
	}{
		"tracked files gone": {"fix-a.txt", sys.RunResult{ExitCode: 128}},
		"ignored files gone": {".env", sys.RunResult{ExitCode: 128}},
		"timed out":          {"", sys.RunResult{ExitCode: -1, TimedOut: true}},
		"signalled":          {"", sys.RunResult{ExitCode: -1}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			path := w.merged("fix-a")
			w.write(w.app+"/.env", "KEY=1\n")
			w.write(path+"/.env", "KEY=1\n")
			w.answer = func(argv []string) (sys.RunResult, bool) {
				if !slices.Contains(argv, "remove") {
					return sys.RunResult{}, false
				}
				if c.delete != "" {
					os.Remove(path + suffix + "/" + c.delete)
				}
				return c.result, true
			}
			code, out, errw := w.run("--auto")
			if code != 1 || !strings.Contains(out, "partially removed "+path+": left at "+path+suffix) {
				t.Errorf("= %d %q %q", code, out, errw)
			}
			w.exists(path+suffix+"/.git", true)
		})
	}
}
