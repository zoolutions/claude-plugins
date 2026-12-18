package sys_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

var _ sys.System = sys.Real{}

func TestRealRun(t *testing.T) {
	dir := t.TempDir()
	real := sys.Real{}
	cases := []struct {
		name     string
		opts     sys.RunOpts
		stdout   string
		stderr   string
		code     int
		startErr bool
		timedOut bool
	}{
		{name: "echo", opts: sys.RunOpts{Argv: []string{"echo", "hello", "world"}}, stdout: "hello world\n"},
		{name: "dir, env and stdin",
			opts: sys.RunOpts{Argv: []string{"sh", "-c", `pwd -P; printf '%s\n' "$FLOW_X"; cat; echo oops >&2`},
				Dir: dir, Env: []string{"FLOW_X=set"}, Stdin: []byte("piped\n")},
			stdout: realpath(t, dir) + "\nset\npiped\n", stderr: "oops\n"},
		{name: "a later env entry wins", opts: sys.RunOpts{Argv: []string{"sh", "-c", `printf %s "$FLOW_X"`},
			Env: []string{"FLOW_X=a", "FLOW_X=b"}}, stdout: "b"},
		{name: "exit code", opts: sys.RunOpts{Argv: []string{"sh", "-c", "exit 3"}}, code: 3},
		{name: "a missing command never started", opts: sys.RunOpts{Argv: []string{"/no/such/command"}},
			code: -1, startErr: true},
		{name: "a missing dir never started", opts: sys.RunOpts{Argv: []string{"true"}, Dir: "/no/such/dir"},
			code: -1, startErr: true},
		{name: "no argv never started", opts: sys.RunOpts{}, code: -1, startErr: true},
		{name: "a timeout kills it", opts: sys.RunOpts{Argv: []string{"sleep", "5"}, Timeout: 100 * time.Millisecond},
			code: -1, timedOut: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			started := time.Now()
			res := real.Run(tc.opts)
			if string(res.Stdout) != tc.stdout {
				t.Errorf("stdout = %q, want %q", res.Stdout, tc.stdout)
			}
			if string(res.Stderr) != tc.stderr {
				t.Errorf("stderr = %q, want %q", res.Stderr, tc.stderr)
			}
			if res.ExitCode != tc.code {
				t.Errorf("exit code = %d, want %d", res.ExitCode, tc.code)
			}
			if (res.StartErr != nil) != tc.startErr {
				t.Errorf("start error = %v, want one: %v", res.StartErr, tc.startErr)
			}
			if res.TimedOut != tc.timedOut {
				t.Errorf("timed out = %v, want %v", res.TimedOut, tc.timedOut)
			}
			if tc.timedOut && time.Since(started) > 3*time.Second {
				t.Errorf("the timeout took %s", time.Since(started))
			}
			if res.OK() != (tc.code == 0 && !tc.startErr && !tc.timedOut) {
				t.Errorf("OK() = %v", res.OK())
			}
		})
	}
}

func realpath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func TestRealFiles(t *testing.T) {
	real := sys.Real{}
	dir := realpath(t, t.TempDir())
	file := filepath.Join(dir, "a.txt")
	if err := real.WriteFile(file, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink("a.txt", link); err != nil {
		t.Fatal(err)
	}

	if got, err := real.ReadFile(link); err != nil || string(got) != "content" {
		t.Errorf("ReadFile through a link = %q, %v", got, err)
	}
	if _, err := real.ReadFile(filepath.Join(dir, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile of a missing file: %v", err)
	}
	if info, err := real.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Lstat(link) = %v, %v", info, err)
	}
	if info, err := real.Stat(link); err != nil || !info.Mode().IsRegular() || info.Size() != 7 {
		t.Errorf("Stat(link) follows it: %v, %v", info, err)
	}
	if got, err := real.Readlink(link); err != nil || got != "a.txt" {
		t.Errorf("Readlink = %q, %v", got, err)
	}
	if got, err := real.Realpath(link); err != nil || got != file {
		t.Errorf("Realpath = %q, %v; want %q", got, err, file)
	}
	if got, err := real.Glob(filepath.Join(dir, "*")); err != nil || strings.Join(got, ",") != file+","+link {
		t.Errorf("Glob = %v, %v", got, err)
	}
	entries, err := real.ReadDir(dir)
	if err != nil || len(entries) != 2 || entries[0].Name() != "a.txt" || entries[1].Name() != "link" {
		t.Errorf("ReadDir = %v, %v", entries, err)
	}

	tmp, err := real.MkdirTemp(dir, "snap-*")
	if err != nil || !strings.HasPrefix(filepath.Base(tmp), "snap-") {
		t.Fatalf("MkdirTemp = %q, %v", tmp, err)
	}
	if err := real.RemoveAll(tmp); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmp); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("RemoveAll left %s", tmp)
	}
}

func TestRealProcess(t *testing.T) {
	real := sys.Real{}
	t.Setenv("FLOW_SYS_SET", "")
	if value, ok := real.Getenv("FLOW_SYS_SET"); !ok || value != "" {
		t.Errorf("Getenv of a set, empty variable = %q, %v", value, ok)
	}
	t.Setenv("FLOW_SYS_UNSET", "") // restores the caller's value after the test
	if err := os.Unsetenv("FLOW_SYS_UNSET"); err != nil {
		t.Fatal(err)
	}
	if _, ok := real.Getenv("FLOW_SYS_UNSET"); ok {
		t.Error("Getenv of an unset variable says it is set")
	}
	if wd, err := real.Getwd(); err != nil || wd == "" {
		t.Errorf("Getwd = %q, %v", wd, err)
	}
	if real.Pid() != os.Getpid() {
		t.Error("Pid")
	}
	if real.Platform() != runtime.GOOS {
		t.Errorf("Platform = %q", real.Platform())
	}
	if real.NumCPU() < 1 {
		t.Error("NumCPU")
	}
	before := real.Now()
	real.Sleep(10 * time.Millisecond)
	if elapsed := real.Now().Sub(before); elapsed < 10*time.Millisecond {
		t.Errorf("Sleep slept %s", elapsed)
	}
	if !strings.Contains(before.String(), "m=") {
		t.Errorf("Now carries no monotonic reading: %s", before)
	}
}

// Glob is sorted as whole strings, as the fake's is: filepath.Glob sorts
// per directory, which puts a/x before a-b/x.
func TestRealGlobIsSorted(t *testing.T) {
	dir := realpath(t, t.TempDir())
	for _, sub := range []string{"a", "a-b"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, sub, "x"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := sys.Real{}.Glob(filepath.Join(dir, "*", "x"))
	want := []string{filepath.Join(dir, "a-b", "x"), filepath.Join(dir, "a", "x")}
	if err != nil || strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("Glob = %v, %v; want %v", got, err, want)
	}
}

// An untimed run waits for everything holding its output, as Ruby's
// Open3.capture2 does; a timed run gives up on a grandchild's pipe and says
// the output may be incomplete.
func TestRealRunWaitsForOutputUnlessTimed(t *testing.T) {
	real := sys.Real{}
	res := real.Run(sys.RunOpts{Argv: []string{"sh", "-c", "(sleep 3; echo late) & echo early"}})
	if string(res.Stdout) != "early\nlate\n" || !res.OK() {
		t.Errorf("untimed run = %q, %+v", res.Stdout, res)
	}
	res = real.Run(sys.RunOpts{Argv: []string{"sh", "-c", "sleep 4 & echo early"}, Timeout: 20 * time.Second})
	if res.TimedOut || res.ExitCode != 0 || res.Err == nil || res.OK() {
		t.Errorf("a timed run whose grandchild holds the pipe = %+v", res)
	}
}

// A deadline that fires as the command exits by itself gives either a
// timeout or the command's own result, never a mix of the two.
func TestRealRunDeadlineRaceIsOneOrTheOther(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no true(1)")
	}
	real := sys.Real{}
	start := time.Now()
	real.Run(sys.RunOpts{Argv: []string{"true"}})
	took := time.Since(start)
	for i := range 200 {
		timeout := took/2 + time.Duration(i%100)*took/100
		res := real.Run(sys.RunOpts{Argv: []string{"true"}, Timeout: timeout})
		timedOut := res.TimedOut && res.ExitCode == -1 && res.Err == nil
		// A stalled runner can pass the deadline before the command starts.
		tooLate := errors.Is(res.StartErr, context.DeadlineExceeded)
		if !timedOut && !tooLate && !res.OK() {
			t.Fatalf("timeout %s: neither a timeout nor a success: %+v", timeout, res)
		}
	}
}

// Getwd is getcwd's path, as Ruby's Dir.pwd reads it: a $PWD that names the
// same directory through a symlink is not used.
func TestRealGetwdIgnoresPWD(t *testing.T) {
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
	if wd, err := (sys.Real{}).Getwd(); wd != dir || err != nil {
		t.Errorf("Getwd = %q, %v; want %q", wd, err, dir)
	}
}
