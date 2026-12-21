package sysfake_test

import (
	"errors"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

var _ sys.System = (*sysfake.Fake)(nil)

func TestRunAnswersFromTheScriptAndRecords(t *testing.T) {
	fake := sysfake.New()
	fake.Script(sys.RunResult{Stdout: []byte("main\n")}, "git", "branch", "--show-current")
	fake.Script(sys.RunResult{ExitCode: 128, Stderr: []byte("fatal\n")}, "git", "status")

	opts := sys.RunOpts{Argv: []string{"git", "branch", "--show-current"}, Dir: "/repo", Env: []string{"A=1"},
		Stdin: []byte("in"), Timeout: time.Second}
	if res := fake.Run(opts); string(res.Stdout) != "main\n" || !res.OK() {
		t.Errorf("scripted run = %+v", res)
	}
	if res := fake.Run(sys.RunOpts{Argv: []string{"git", "status"}}); res.ExitCode != 128 || res.OK() {
		t.Errorf("scripted failure = %+v", res)
	}
	res := fake.Run(sys.RunOpts{Argv: []string{"git", "log"}})
	if !errors.Is(res.StartErr, sysfake.ErrNotScripted) || res.ExitCode != -1 {
		t.Errorf("an unscripted command never starts: %+v", res)
	}

	if len(fake.Runs) != 3 || fake.Runs[0].Dir != "/repo" || string(fake.Runs[0].Stdin) != "in" ||
		fake.Runs[0].Env[0] != "A=1" || fake.Runs[0].Timeout != time.Second {
		t.Errorf("Runs = %+v", fake.Runs)
	}
	want := []string{"Run git branch --show-current", "Run git status", "Run git log"}
	if got := callNames(fake); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("Calls = %q, want %q", got, want)
	}
}

func TestArgvKeysDoNotCollide(t *testing.T) {
	fake := sysfake.New()
	fake.Script(sys.RunResult{Stdout: []byte("two")}, "a b", "c")
	if res := fake.Run(sys.RunOpts{Argv: []string{"a", "b c"}}); res.StartErr == nil {
		t.Errorf("argv [a, b c] matched the script for [a b, c]: %+v", res)
	}
}

func callNames(fake *sysfake.Fake) []string {
	var names []string
	for _, call := range fake.Calls {
		names = append(names, strings.TrimSpace(call.Name+" "+strings.Join(call.Args, " ")))
	}
	return names
}

func tree() *sysfake.Fake {
	fake := sysfake.New()
	fake.Files["/repo/a.txt"] = []byte("alpha")
	fake.Files["/repo/sub/b.rb"] = []byte("beta")
	fake.Links["/repo/rel"] = "sub/b.rb"
	fake.Links["/repo/abs"] = "/repo/a.txt"
	fake.Links["/repo/dirlink"] = "sub"
	fake.Links["/repo/dangling"] = "nowhere"
	fake.Links["/loop/a"] = "b"
	fake.Links["/loop/b"] = "a"
	fake.Dirs["/repo/empty"] = true
	return fake
}

func TestFiles(t *testing.T) {
	fake := tree()
	readCases := []struct{ path, want string }{
		{"/repo/a.txt", "alpha"}, {"/repo/rel", "beta"}, {"/repo/abs", "alpha"}, {"/repo/dirlink/b.rb", "beta"},
		{"/repo/sub/../a.txt", "alpha"},
	}
	for _, tc := range readCases {
		if got, err := fake.ReadFile(tc.path); err != nil || string(got) != tc.want {
			t.Errorf("ReadFile(%s) = %q, %v", tc.path, got, err)
		}
	}
	for _, path := range []string{"/repo/missing", "/repo/dangling", "/repo/sub"} {
		if _, err := fake.ReadFile(path); err == nil {
			t.Errorf("ReadFile(%s) succeeded", path)
		}
	}
	if _, err := fake.ReadFile("/repo/missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file is fs.ErrNotExist: %v", err)
	}
	if got, err := fake.ReadFileHead("/repo/a.txt", 3); err != nil || string(got) != "alp" {
		t.Errorf("ReadFileHead(3) = %q, %v", got, err)
	}
	if got, err := fake.ReadFileHead("/repo/rel", 99); err != nil || string(got) != "beta" {
		t.Errorf("ReadFileHead(99) = %q, %v", got, err)
	}
	if _, err := fake.ReadFileHead("/repo/missing", 1); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFileHead of a missing file: %v", err)
	}
	if last := fake.Calls[len(fake.Calls)-1]; last.Name != "ReadFileHead" || last.Args[0] != "/repo/missing" {
		t.Errorf("ReadFileHead recorded as %+v", last)
	}
	if _, err := fake.Stat("/loop/a"); err == nil {
		t.Error("a link loop resolved")
	}

	modeCases := []struct {
		path      string
		lstat     fs.FileMode
		stat      fs.FileMode
		statError bool
	}{
		{"/repo/a.txt", 0, 0, false},
		{"/repo/rel", fs.ModeSymlink, 0, false},
		{"/repo/dirlink", fs.ModeSymlink, fs.ModeDir, false},
		{"/repo/sub", fs.ModeDir, fs.ModeDir, false},
		{"/repo/empty", fs.ModeDir, fs.ModeDir, false},
		{"/repo", fs.ModeDir, fs.ModeDir, false},
		{"/", fs.ModeDir, fs.ModeDir, false},
		{"/repo/dangling", fs.ModeSymlink, 0, true},
	}
	for _, tc := range modeCases {
		info, err := fake.Lstat(tc.path)
		if err != nil || info.Mode().Type() != tc.lstat {
			t.Errorf("Lstat(%s) = %v, %v; want type %v", tc.path, info, err, tc.lstat)
		}
		info, err = fake.Stat(tc.path)
		if tc.statError {
			if err == nil {
				t.Errorf("Stat(%s) succeeded", tc.path)
			}
			continue
		}
		if err != nil || info.Mode().Type() != tc.stat {
			t.Errorf("Stat(%s) = %v, %v; want type %v", tc.path, info, err, tc.stat)
		}
	}
	if info, _ := fake.Stat("/repo/rel"); info.Size() != 4 || info.Name() != "rel" {
		t.Errorf("Stat keeps the name asked for and the target's size: %v %d", info.Name(), info.Size())
	}
	if _, err := fake.Lstat("/repo/missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Lstat of a missing path: %v", err)
	}

	if got, err := fake.Readlink("/repo/rel"); err != nil || got != "sub/b.rb" {
		t.Errorf("Readlink = %q, %v", got, err)
	}
	if _, err := fake.Readlink("/repo/a.txt"); err == nil {
		t.Error("Readlink of a file succeeded")
	}
	if got, err := fake.Realpath("/repo/dirlink/b.rb"); err != nil || got != "/repo/sub/b.rb" {
		t.Errorf("Realpath = %q, %v", got, err)
	}
	if _, err := fake.Realpath("/repo/dangling"); err == nil {
		t.Error("Realpath of a dangling link succeeded")
	}
	fake.Cwd = "/repo"
	if got, err := fake.Realpath("rel"); err != nil || got != "/repo/sub/b.rb" {
		t.Errorf("Realpath of a relative path = %q, %v", got, err)
	}

	entries, err := fake.ReadDir("/repo")
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	want := "a.txt abs dangling dirlink empty rel sub"
	if err != nil || strings.Join(names, " ") != want {
		t.Errorf("ReadDir = %q, %v; want %q", names, err, want)
	}
	if entries[1].Type() != fs.ModeSymlink || !entries[6].IsDir() {
		t.Errorf("ReadDir types: %v %v", entries[1].Type(), entries[6].Type())
	}
	if _, err := fake.ReadDir("/repo/a.txt"); err == nil {
		t.Error("ReadDir of a file succeeded")
	}

	if got, err := fake.Glob("/repo/*.txt"); err != nil || strings.Join(got, ",") != "/repo/a.txt" {
		t.Errorf("Glob = %v, %v", got, err)
	}
	if got, _ := fake.Glob("/repo/*/b.rb"); strings.Join(got, ",") != "/repo/sub/b.rb" {
		t.Errorf("Glob through a dir = %v", got)
	}
	if _, err := fake.Glob("/repo/["); err == nil {
		t.Error("a bad pattern is an error")
	}
}

func TestWriteTempAndRemove(t *testing.T) {
	fake := tree()
	dir, err := fake.MkdirTemp("", "flow-snapshot*")
	if err != nil || !strings.HasPrefix(dir, "/tmp/flow-snapshot") {
		t.Fatalf("MkdirTemp = %q, %v", dir, err)
	}
	other, _ := fake.MkdirTemp("/repo", "x")
	if other == dir || !strings.HasPrefix(other, "/repo/x") {
		t.Errorf("a second temp dir = %q", other)
	}
	if err := fake.WriteFile(dir+"/index", []byte("idx"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := fake.ReadFile(dir + "/index"); string(got) != "idx" {
		t.Errorf("read back %q", got)
	}
	if err := fake.WriteFile("/nowhere/x", []byte("x"), 0o600); err == nil {
		t.Error("WriteFile into a missing directory succeeded")
	}
	if err := fake.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := fake.Lstat(dir); err == nil {
		t.Error("RemoveAll left the directory")
	}
	if err := fake.RemoveAll("/repo/missing"); err != nil {
		t.Errorf("RemoveAll of a missing path: %v", err)
	}
}

func TestClockEnvAndProcess(t *testing.T) {
	fake := sysfake.New()
	start := fake.Now()
	fake.Sleep(90 * time.Second)
	if got := fake.Now().Sub(start); got != 90*time.Second {
		t.Errorf("Sleep advanced the clock by %s", got)
	}
	fake.Env["SET_EMPTY"] = ""
	if value, ok := fake.Getenv("SET_EMPTY"); !ok || value != "" {
		t.Errorf("Getenv(SET_EMPTY) = %q, %v", value, ok)
	}
	if _, ok := fake.Getenv("UNSET"); ok {
		t.Error("Getenv(UNSET) is set")
	}
	fake.Cwd, fake.PID, fake.OS, fake.CPUs = "/work", 99, "darwin", 12
	if wd, _ := fake.Getwd(); wd != "/work" || fake.Pid() != 99 || fake.Platform() != "darwin" || fake.NumCPU() != 12 {
		t.Error("Getwd, Pid, Platform or NumCPU")
	}
	if names := callNames(fake); names[1] != "Sleep 1m30s" {
		t.Errorf("Sleep recorded as %q", names[1])
	}
}

func TestConcurrentUse(t *testing.T) {
	fake := tree()
	fake.Script(sys.RunResult{}, "true")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fake.Run(sys.RunOpts{Argv: []string{"true"}})
			_, _ = fake.ReadFile("/repo/a.txt")
		}()
	}
	wg.Wait()
	if len(fake.Runs) != 8 {
		t.Errorf("Runs = %d", len(fake.Runs))
	}
}

func TestRunRecordsCopies(t *testing.T) {
	fake := sysfake.New()
	argv := []string{"git", "status"}
	env := []string{"A=1"}
	stdin := []byte("in")
	fake.Run(sys.RunOpts{Argv: argv, Env: env, Stdin: stdin})
	argv[1], env[0], stdin[0] = "log", "A=2", 'X'
	if run := fake.Runs[0]; run.Argv[1] != "status" || run.Env[0] != "A=1" || string(run.Stdin) != "in" {
		t.Errorf("Runs changed with the caller's slices: %+v", run)
	}
	if call := fake.Calls[0]; call.Args[1] != "status" {
		t.Errorf("Calls changed with the caller's slice: %+v", call)
	}
}

func TestSleepNeverMovesTheClockBack(t *testing.T) {
	fake := sysfake.New()
	start := fake.Now()
	fake.Sleep(-time.Minute)
	fake.Sleep(0)
	if got := fake.Now(); !got.Equal(start) {
		t.Errorf("clock moved to %s", got)
	}
}

func TestMkdirTempFollowsLinksAndNeverReuses(t *testing.T) {
	fake := tree()
	dir, err := fake.MkdirTemp("/repo/dirlink", "t*")
	if err != nil || dir != "/repo/sub/t1" {
		t.Errorf("MkdirTemp through a link = %q, %v", dir, err)
	}
	fake.Files["/tmp/x2"] = []byte("taken")
	fake.Dirs["/tmp/x3"] = true
	got, err := fake.MkdirTemp("", "x*")
	if err != nil || got != "/tmp/x4" {
		t.Errorf("MkdirTemp reused an existing path: %q, %v", got, err)
	}
}

func TestFakeWritable(t *testing.T) {
	fake := sysfake.New()
	fake.Dirs["/tmp"] = true
	fake.Dirs["/ro"] = true
	fake.ReadOnly = map[string]bool{"/ro": true}
	fake.Files["/tmp/file"] = nil
	for path, want := range map[string]bool{"/tmp": true, "/tmp/file": true, "/ro": false, "/missing": false} {
		if got := fake.Writable(path); got != want {
			t.Errorf("Writable(%s) = %v, want %v", path, got, want)
		}
	}
}
