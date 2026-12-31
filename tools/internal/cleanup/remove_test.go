package cleanup

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

func TestR0ACleanMergedWorktreeIsRemovedAndItsBranchSurvives(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.is(path, "safe", "HEAD is its head")
	code, out, errw := w.run("--auto")
	if code != 0 || out != "removed "+path+" (branch fix-a kept)\n" {
		t.Errorf("--auto = %d %q %q", code, out, errw)
	}
	w.exists(path, false)
	w.exists(path+suffix, false)
	w.git(w.app, "rev-parse", "--verify", "refs/heads/fix-a")
	if list := w.git(w.app, "worktree", "list", "--porcelain"); strings.Contains(list, "fix-a") {
		t.Errorf("still listed:\n%s", list)
	}
	if _, out, _ := w.run("--auto"); out != "nothing to remove\n" {
		t.Errorf("again = %q", out)
	}
}

func TestAnAskEntryIsRemovedByItsTokenOnly(t *testing.T) {
	w := newWorld(t)
	path := w.worktree("fix-b")
	w.write(path+"/.env.local", "KEY=1\n")
	w.is(path, "ask", "ignored files: .env.local")
	if _, out, _ := w.run("--auto"); out != "nothing to remove\n" {
		t.Errorf("--auto = %q", out)
	}
	token := w.token(path)
	code, out, _ := w.run("--remove", token, "--dry-run")
	if code != 0 || out != "would remove "+path+" token "+token+"\n" {
		t.Errorf("dry run = %d %q", code, out)
	}
	code, out, errw := w.run("--remove", token)
	if code != 0 || out != "removed "+path+" (branch fix-b kept)\n" {
		t.Errorf("--remove = %d %q %q", code, out, errw)
	}
	w.exists(path, false)
}

func TestT1AStaleTokenIsRefused(t *testing.T) {
	w := newWorld(t)
	path := w.worktree("fix-b")
	w.write(path+"/.env.local", "KEY=1\n")
	other := w.worktree("fix-c")
	stale := w.token(path)
	w.write(path+"/.env.local", "KEY=22\n")
	code, out, _ := w.run("--remove", stale, w.token(other))
	if code != 1 || !strings.Contains(out, "refused "+stale+": ") || !strings.Contains(out, "removed "+other) {
		t.Errorf("= %d %q", code, out)
	}
	w.exists(path+"/.env.local", true)
	w.exists(other, false)
}

func TestR1HiddenEditsAreKept(t *testing.T) {
	for _, flag := range []string{"--skip-worktree", "--assume-unchanged"} {
		t.Run(flag, func(t *testing.T) {
			w := newWorld(t)
			path := w.merged("fix-a")
			w.git(path, "update-index", flag, "README")
			w.is(path, "safe", "")
			w.write(path+"/README", "mine\n")
			w.is(path, "keep", "hidden")
			w.run("--auto")
			w.exists(path+"/README", true)
		})
	}
}

func TestR2IgnoredDataSurvivesAuto(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.write(path+"/tmp/dev.sqlite3", "data")
	w.write(path+"/build/x.keystore", "key")
	w.write(path+"/node_modules/a/index.js", "x")
	it := w.is(path, "ask", "build/x.keystore, tmp/dev.sqlite3")
	if files := it["ignored"].([]any); len(files) != 2 {
		t.Errorf("ignored = %v", files)
	}
	w.run("--auto")
	w.exists(path+"/tmp/dev.sqlite3", true)
	w.exists(path+"/build/x.keystore", true)
}

func TestAConfigCopyOfThePrimaryIsNoWork(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.write(w.app+"/.env", "KEY=1\n")
	w.write(path+"/.env", "KEY=1\n")
	w.is(path, "safe", "")
	os.Remove(path + "/.env")
	os.Link(w.app+"/.env", path+"/.env")
	w.is(path, "ask", ".env") // one file, not a copy
}

func TestR3NestedRepositoriesKeepTheOuterTree(t *testing.T) {
	w := newWorld(t)
	outer := w.merged("fix-a")
	w.git(w.app, "worktree", "add", "-q", "-b", "inner", outer+"/tmp/inner")
	cloned := w.merged("fix-b")
	w.mkdir(cloned + "/tmp/clone")
	w.git(cloned+"/tmp/clone", "init", "-q")
	deps := w.merged("fix-c")
	w.mkdir(deps + "/node_modules/dep/.git")
	w.is(outer, "keep", "nested")
	w.is(cloned, "keep", "nested")
	w.is(deps, "safe", "")
	w.run("--auto")
	w.exists(outer+"/tmp/inner/.git", true)
	w.exists(cloned+"/tmp/clone/.git", true)
	w.exists(deps, false)
}

func TestR4AFileMadeJustBeforeRemovalSurvives(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.git(w.app, "config", "status.showUntrackedFiles", "no")
	w.before = func(argv []string) {
		if slices.Contains(argv, "remove") {
			w.write(path+suffix+"/late.txt", "late\n")
		}
	}
	code, out, _ := w.run("--auto")
	if code != 1 || !strings.HasPrefix(out, "failed "+path+": ") {
		t.Errorf("= %d %q", code, out)
	}
	w.exists(path+"/late.txt", true)
	w.exists(path+suffix, false)
}

func TestR5APrimaryLinkIntoTheWorktreeKeepsIt(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.write(path+"/.env", "KEY=1\n")
	if err := os.Symlink(path+"/.env", w.app+"/.env"); err != nil {
		t.Fatal(err)
	}
	w.is(path, "keep", "links into it")
	w.run("--auto")
	w.exists(w.app+"/.env", true)
	w.exists(path+"/.env", true)
}

func TestR6ACommitLeftInTheReflogStaysReachable(t *testing.T) {
	w := newWorld(t)
	path := w.worktree("fix-a")
	w.git(path, "checkout", "-q", "--detach")
	w.write(path+"/x.txt", "x\n")
	lost := w.commit(path, "left behind")
	w.git(path, "checkout", "-q", "fix-a")
	w.git(path, "update-ref", "refs/worktree/note", lost)
	w.pr(path, "MERGED")
	code, out, errw := w.run("--auto")
	if code != 0 || out != "removed "+path+" (branch fix-a kept; commits saved at refs/machine/kept/"+lost+")\n" {
		t.Errorf("= %d %q %q", code, out, errw)
	}
	if got := w.git(w.app, "rev-parse", "refs/machine/kept/"+lost); got != lost {
		t.Errorf("kept = %s", got)
	}
}

func TestR7ABranchCheckedOutElsewhereSurvives(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.git(w.app, "worktree", "add", "-q", "--force", w.base+"/elsewhere", "fix-a")
	w.run("--auto")
	w.exists(path, false)
	w.exists(w.base+"/elsewhere", true)
	w.git(w.app, "rev-parse", "--verify", "refs/heads/fix-a")
}

func TestR8AChangeAfterTheMoveStopsTheRemoval(t *testing.T) {
	cases := map[string]func(w *world, path string){
		"new file":     func(w *world, path string) { w.write(path+suffix+"/new.txt", "x") },
		"ignored file": func(w *world, path string) { w.write(path+suffix+"/.env.new", "x") },
		"nested repo":  func(w *world, path string) { w.mkdir(path + suffix + "/tmp/c/.git") },
		"commit":       func(w *world, path string) { w.commit(path+suffix, "late") },
		"lock":         func(w *world, path string) { w.git(w.app, "worktree", "lock", path+suffix) },
		"process": func(w *world, path string) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.cwds[999999] = path + suffix
		},
		"command line": func(w *world, path string) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.rows = append(w.rows, "999999 1 999999 0 00:01 ?? tail -f "+path+"/x.log")
		},
		"recreated old path": func(w *world, path string) { w.write(path+"/again.txt", "x") },
	}
	for name, inject := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			path := w.merged("fix-a")
			done := false
			w.after = func(argv []string) {
				if slices.Contains(argv, "move") && !done {
					done = true
					inject(w, path)
				}
			}
			code, out, errw := w.run("--auto")
			if code != 1 || !strings.HasPrefix(out, "refused "+path+": ") {
				t.Errorf("= %d %q %q", code, out, errw)
			}
			if name == "recreated old path" {
				w.exists(path+"/again.txt", true)
				w.exists(path+suffix+"/fix-a.txt", true)
				if !strings.Contains(out, path+suffix) {
					t.Errorf("the leftover is not named: %q", out)
				}
				w.after = nil
				w.is(path+suffix, "keep", "worktree move")
				return
			}
			if name == "lock" {
				// git will not move a locked worktree back.
				w.exists(path+suffix+"/fix-a.txt", true)
				return
			}
			w.exists(path+"/fix-a.txt", true)
			w.exists(path+suffix, false)
		})
	}
}

func TestR9UnwritableFoldersAndLinkedPathsKeepEveryFile(t *testing.T) {
	w := newWorld(t)
	locked := w.merged("fix-a")
	w.write(locked+"/node_modules/dep/file", "x")
	os.Chmod(locked+"/node_modules/dep", 0o555)
	t.Cleanup(func() { os.Chmod(locked+"/node_modules/dep", 0o755) })
	linked := w.merged("fix-b")
	if err := os.Rename(linked, w.base+"/moved"); err != nil {
		t.Fatal(err)
	}
	os.Symlink(w.base+"/moved", linked)
	w.is(locked, "keep", "not writable")
	w.is(linked, "keep", "symlink")
	w.run("--auto")
	w.exists(locked+"/node_modules/dep/file", true)
	w.exists(locked+"/fix-a.txt", true)
	w.exists(w.base+"/moved/fix-b.txt", true)
}

func TestR10LockedAndSubmoduleWorktreesAreKept(t *testing.T) {
	w := newWorld(t)
	locked := w.merged("fix-a")
	w.git(w.app, "worktree", "lock", locked)
	dep := w.base + "/dep"
	w.mkdir(dep)
	w.git(dep, "init", "-q", "-b", "main")
	w.commit(dep, "dep")
	sub := w.worktree("fix-b")
	w.git(sub, "-c", "protocol.file.allow=always", "submodule", "add", "-q", dep, "dep")
	w.commit(sub, "submodule")
	w.pr(sub, "MERGED")
	w.is(locked, "keep", "locked")
	w.is(sub, "keep", "submodule")
	w.run("--auto")
	w.exists(locked, true)
	w.exists(sub+"/dep", true)
}

func TestGoneAndUnregisteredAreReportedOnly(t *testing.T) {
	w := newWorld(t)
	gone := w.merged("fix-a")
	os.RemoveAll(gone)
	w.mkdir(w.app + "/.claude/worktrees/old")
	if it := w.is(gone, "gone", "record holds branch fix-a"); it["token"] != nil {
		t.Errorf("a gone entry has token %v", it["token"])
	}
	w.is(w.app+"/.claude/worktrees/old", "unregistered", "git does not know it")
	w.run("--auto")
	if list := w.git(w.app, "worktree", "list", "--porcelain"); !strings.Contains(list, "fix-a") {
		t.Errorf("the record is gone:\n%s", list)
	}
}

func TestASetupUndoOrASessionAsks(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.write(w.app+"/AGENTS.md", "- **Worktree setup:** `bin/setup`; undo `bin/teardown`\n")
	it := w.is(path, "ask", "Worktree setup undo")
	if it["setup"] != "`bin/setup`; undo `bin/teardown`" {
		t.Errorf("setup = %v", it["setup"])
	}
	os.Remove(w.app + "/AGENTS.md")
	w.rows = []string{"999999 1 999999 " + strconv.Itoa(os.Getuid()) + " 00:01 ?? agent"}
	w.cwds[999999] = w.app
	w.is(path, "ask", "an agent session is open")
}

func timeoutOf(word string) func([]string) (sys.RunResult, bool) {
	return func(argv []string) (sys.RunResult, bool) {
		if slices.Contains(argv, word) {
			return sys.RunResult{ExitCode: -1, TimedOut: true}, true
		}
		return sys.RunResult{}, false
	}
}

func TestU1ATimeoutMeansNoRemoval(t *testing.T) {
	for _, word := range []string{"--head", "--limit", "ls-files", "status", "merge-base"} {
		t.Run(word, func(t *testing.T) {
			w := newWorld(t)
			path := w.merged("fix-a")
			ask := w.worktree("fix-b")
			token := w.token(ask)
			w.answer = timeoutOf(word)
			for _, args := range [][]string{{"--auto"}, {"--remove", token}} {
				code, out, errw := w.run(args...)
				if code != 1 {
					t.Errorf("%v = %d %q %q", args, code, out, errw)
				}
			}
			if m := w.mutations(); len(m) != 0 {
				t.Errorf("mutated: %q", m)
			}
			w.exists(path, true)
		})
	}
}

func TestU2AnUnreadableProcessListRemovesNothing(t *testing.T) {
	for _, command := range []string{"ps", "lsof"} {
		t.Run(command, func(t *testing.T) {
			w := newWorld(t)
			w.merged("fix-a")
			ask := w.worktree("fix-b")
			token := w.token(ask)
			w.answer = func(argv []string) (sys.RunResult, bool) {
				return sys.RunResult{ExitCode: 1}, argv[0] == command
			}
			for _, args := range [][]string{{"--auto"}, {"--remove", token}, nil} {
				if code, out, errw := w.run(args...); code != 1 {
					t.Errorf("%v = %d %q %q", args, code, out, errw)
				}
			}
			if m := w.mutations(); len(m) != 0 {
				t.Errorf("mutated: %q", m)
			}
		})
	}
}

func TestU3ASecondRunIsRefused(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.mkdir(w.base + "/state/machine")
	f, err := os.OpenFile(w.base+"/state/machine/clean.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := w.run("--auto"); code != 1 || !strings.Contains(errw, "another run") {
		t.Errorf("= %d %q", code, errw)
	}
	w.exists(path, true)
}

func TestU4ADryRunChangesAndWritesNothing(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	ask := w.worktree("fix-b")
	token := w.token(ask)
	if code, out, _ := w.run("--auto", "--dry-run"); code != 0 || out != "would remove "+path+"\n" {
		t.Errorf("= %d %q", code, out)
	}
	w.run("--remove", token, "--dry-run")
	if m := w.mutations(); len(m) != 0 {
		t.Errorf("mutated: %q", m)
	}
	w.exists(w.base+"/state", false)
}

func TestARefusalFromGitMovesTheTreeBack(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.answer = func(argv []string) (sys.RunResult, bool) {
		return sys.RunResult{ExitCode: 128, Stderr: []byte("fatal: no\n")}, slices.Contains(argv, "remove")
	}
	code, out, _ := w.run("--auto")
	if code != 1 || out != "failed "+path+": fatal: no\n" {
		t.Errorf("= %d %q", code, out)
	}
	w.exists(path+"/fix-a.txt", true)

	// Record gone and tree left: said as it is, not moved.
	w.answer = func(argv []string) (sys.RunResult, bool) {
		if !slices.Contains(argv, "remove") {
			return sys.RunResult{}, false
		}
		os.RemoveAll(w.app + "/.git/worktrees/fix-a")
		return sys.RunResult{ExitCode: 128}, true
	}
	code, out, _ = w.run("--auto")
	if code != 1 || out != "partially removed "+path+": left at "+path+suffix+"; the git record is gone\n" {
		t.Errorf("= %d %q", code, out)
	}
}

func TestC8AFolderOfAnotherUserKeeps(t *testing.T) {
	w := newWorld(t)
	path := w.merged("fix-a")
	w.uid = os.Getuid() + 1
	w.is(path, "keep", "not yours")
	w.run("--auto")
	w.exists(path, true)
}

// git 2.48 and later rewrites <tree>/.git on `worktree move`: the recheck
// must not take the moved tree for one just made, and a refusal must not
// leave it looking so. Real clock, everything three days old, and the move
// touches .git whatever git this is.
func TestTheMoveDoesNotMakeATreeFresh(t *testing.T) {
	old := time.Now().Add(-3 * 24 * time.Hour)
	for name, refuse := range map[string]bool{"removed": false, "refused": true} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GIT_COMMITTER_DATE", old.Format(time.RFC3339))
			w := newWorld(t)
			w.clock = time.Now
			path := w.merged("fix-a")
			err := filepath.WalkDir(w.base, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.Type()&fs.ModeSymlink != 0 {
					return err
				}
				return os.Chtimes(p, old, old)
			})
			if err != nil {
				t.Fatal(err)
			}
			w.is(path, "safe", "")
			w.after = func(argv []string) {
				if !slices.Contains(argv, "move") {
					return
				}
				dir := argv[len(argv)-1]
				if err := os.Chtimes(dir+"/.git", time.Now(), time.Now()); err != nil {
					t.Error(err)
				}
				if refuse && strings.HasSuffix(dir, suffix) {
					w.write(dir+"/new.txt", "x")
				}
			}
			code, out, _ := w.run("--auto")
			if !refuse {
				if code != 0 || !strings.HasPrefix(out, "removed "+path) {
					t.Errorf("= %d %q", code, out)
				}
				return
			}
			if code != 1 || !strings.HasPrefix(out, "refused "+path) {
				t.Errorf("= %d %q", code, out)
			}
			info, err := os.Stat(path + "/.git")
			if err != nil || time.Since(info.ModTime()) < 24*time.Hour {
				t.Errorf("the tree looks just made: %v %v", info, err)
			}
		})
	}
}
