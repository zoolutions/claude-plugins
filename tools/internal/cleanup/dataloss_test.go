package cleanup

// What would lose the only copy of something.

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"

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
	for filter, class := range map[string]string{"blank": "keep", "lfs": "safe"} {
		t.Run(filter, func(t *testing.T) {
			w := newWorld(t)
			w.git(w.app, "config", "filter."+filter+".clean", "sed s/token=.*/token=/")
			path := w.worktree("fix-a")
			w.write(path+"/.gitattributes", "cfg filter="+filter+"\n")
			w.write(path+"/cfg", "token=\n")
			w.commit(path, "cfg")
			w.pr(path, "MERGED")
			w.is(path, "safe", "")
			w.write(path+"/cfg", "token=ONLY-HERE\n")
			w.git(path, "add", "cfg") // the filter leaves the index as it was
			if status := w.git(path, "status", "--porcelain"); status != "" {
				t.Fatalf("the filter hides nothing: %q", status)
			}
			w.is(path, class, "")
			if class == "safe" {
				return
			}
			w.is(path, "keep", "cfg")
			w.run("--auto")
			w.exists(path+"/cfg", true)
		})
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
