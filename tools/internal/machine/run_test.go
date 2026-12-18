package machine

// MachineRunTest: `run` spawns real, short-lived processes; no table, no
// stubbed signals. The tests that signal the wrapper itself are in
// cmd/machine-tools, which has the binary.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type superviseOpts struct {
	timeout   float64
	maxMem    int64
	hasMaxMem bool
	rss       func(int) int64
	tty       func() bool
	clock     func() float64
	sleep     func(float64)
}

func platform() string {
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	return "linux"
}

func superviseRun(o superviseOpts, argv ...string) (int, string) {
	var errw bytes.Buffer
	start := time.Now()
	s := &Supervisor{Argv: argv, Signals: RealSignals{Platform: platform(), Runner: RealRunner}, Err: &errw, Grace: 1,
		Timeout: o.timeout, MaxMem: o.maxMem, HasMaxMem: o.hasMaxMem, RSS: o.rss, TTY: o.tty, Clock: o.clock, Sleep: o.sleep}
	if s.TTY == nil {
		s.TTY = func() bool { return false }
	}
	if s.Clock == nil {
		s.Clock = func() float64 { return time.Since(start).Seconds() }
	}
	if s.Sleep == nil {
		s.Sleep = func(sec float64) { time.Sleep(time.Duration(sec * float64(time.Second))) }
	}
	if s.RSS == nil {
		s.RSS = func(pgid int) int64 { return groupRSS(platform(), RealRunner, pgid) }
	}
	return s.Run(), errw.String()
}

func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func readPid(t *testing.T, path string) int {
	t.Helper()
	for i := 0; i < 20; i++ {
		if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) != "" {
			n, _ := strconv.Atoi(strings.TrimSpace(string(data)))
			return n
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no pid in %s", path)
	return 0
}

func waitGone(pid int) bool {
	for i := 0; i < 30; i++ {
		if !alive(pid) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func Test_the_exit_code_of_the_command_is_the_exit_code_of_the_run(t *testing.T) {
	code, err := superviseRun(superviseOpts{}, "true")
	assertEqual(t, []any{0, ""}, []any{code, err})
	code, err = superviseRun(superviseOpts{}, "sh", "-c", "exit 3")
	assertEqual(t, []any{3, ""}, []any{code, err})
}

func Test_a_signalled_command_exits_128_plus_the_signal(t *testing.T) {
	code, _ := superviseRun(superviseOpts{}, "sh", "-c", "kill -9 $$")
	assertEqual(t, 137, code)
}

func Test_a_command_that_cannot_start_exits_127(t *testing.T) {
	code, err := superviseRun(superviseOpts{}, "/nonexistent/machine-run-test")
	assertEqual(t, 127, code)
	matches(t, `machine: run: .*nonexistent`, err, true)
	code, err = superviseRun(superviseOpts{}, "machine-run-test-not-on-path")
	assertEqual(t, 127, code)
	assertEqual(t, "machine: run: machine-run-test-not-on-path: No such file or directory - machine-run-test-not-on-path\n", err)
	_, err = superviseRun(superviseOpts{}, "machine-run-test arg")
	assertEqual(t, "machine: run: machine-run-test arg: No such file or directory - machine-run-test\n", err)
	_, err = superviseRun(superviseOpts{}, "")
	assertEqual(t, "machine: run: : No such file or directory - \n", err)
}

func Test_the_command_runs_in_a_process_group_of_its_own(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pgid")
	code, _ := superviseRun(superviseOpts{}, "sh", "-c", "ps -o pgid= -p $$ > "+path)
	assertEqual(t, 0, code)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pgid := toI(strings.TrimSpace(string(data)))
	if pgid == 0 || pgid == int64(syscall.Getpgrp()) {
		t.Errorf("process group %q, the test's is %d", data, syscall.Getpgrp())
	}
}

// A wait that fails (the child was reaped elsewhere) is not the command's
// success: Ruby's Process.wait2 raises ECHILD past main, exit 1.
func Test_a_failed_wait_exits_1(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	var errw bytes.Buffer
	s := &Supervisor{Argv: []string{"true"}, Signals: newFakeSignals(), Err: &errw, Grace: 1, TTY: func() bool { return false },
		Clock: func() float64 { return 0 }, Sleep: func(float64) {}, pid: cmd.Process.Pid}
	ch := make(chan os.Signal, 1)
	assertEqual(t, 1, s.watch(ch))
	assertEqual(t, "machine: No child processes\n", errw.String())
	// What the command started still goes with it.
	assertEqual(t, [][2]any{{"TERM", -cmd.Process.Pid}}, s.Signals.(*fakeSignals).sent)
	// The same after a timeout or a memory kill (Ruby's Process.wait2 in stop).
	errw.Reset()
	assertEqual(t, 1, s.stop(exitTimeout, "timed out after 1s"))
	assertEqual(t, "machine: run: timed out after 1s, killing its process group\nmachine: No child processes\n", errw.String())
}

// Notify without Stop (or Stop without Notify) takes the default pair.
func Test_a_half_set_signal_hook_falls_back_to_the_default(t *testing.T) {
	s := &Supervisor{Argv: []string{"true"}, Signals: RealSignals{Platform: platform(), Runner: RealRunner}, Err: &bytes.Buffer{},
		Grace: 1, TTY: func() bool { return false }, Clock: func() float64 { return 0 }, Sleep: func(float64) { time.Sleep(10 * time.Millisecond) },
		Notify: func(chan<- os.Signal, ...os.Signal) {}}
	assertEqual(t, 0, s.Run())
}

func Test_what_the_command_started_dies_with_it(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pid")
	code, err := superviseRun(superviseOpts{}, "sh", "-c", "sleep 60 & echo $! > "+path+"; exit 4")
	assertEqual(t, 4, code)
	matches(t, `killing what it left running`, err, true)
	if !waitGone(readPid(t, path)) {
		t.Error("the grandchild is still running")
	}
}

func Test_a_grandchild_that_ignores_term_is_killed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pid")
	superviseRun(superviseOpts{}, "sh", "-c", "(trap '' TERM; sleep 60) & echo $! > "+path+"; exit 0")
	if !waitGone(readPid(t, path)) {
		t.Error("the grandchild survived TERM")
	}
}

func Test_a_timeout_kills_the_group_and_exits_124(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pid")
	started := time.Now()
	code, err := superviseRun(superviseOpts{timeout: 1}, "sh", "-c", "sleep 60 & echo $! > "+path+"; wait")
	assertEqual(t, 124, code)
	matches(t, `timed out after 1s`, err, true)
	if time.Since(started) >= 10*time.Second {
		t.Error("too slow")
	}
	if !waitGone(readPid(t, path)) {
		t.Error("still running")
	}
}

func Test_a_command_that_ends_before_its_timeout_keeps_its_own_code(t *testing.T) {
	code, _ := superviseRun(superviseOpts{timeout: 30}, "true")
	assertEqual(t, 0, code)
}

func Test_over_the_memory_limit_the_group_is_killed_and_exits_125(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pid")
	readings := map[int]bool{}
	rss := func(pgid int) int64 {
		readings[pgid] = true
		if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) != "" {
			return 3 * 1_048_576
		}
		return 0
	}
	clock := 0.0
	code, err := superviseRun(superviseOpts{maxMem: 2 * 1_048_576, hasMaxMem: true, rss: rss,
		clock: func() float64 { clock += runMemEvery; return clock }, sleep: func(float64) { time.Sleep(50 * time.Millisecond) }},
		"sh", "-c", "sleep 60 & echo $! > "+path+"; wait")
	assertEqual(t, 125, code)
	matches(t, `memory limit \(3 MB of 2 MB\)`, err, true)
	assertEqual(t, 1, len(readings))
	if !waitGone(readPid(t, path)) {
		t.Error("still running")
	}
}

func Test_under_the_memory_limit_the_command_runs_to_its_end(t *testing.T) {
	clock := 0.0
	code, _ := superviseRun(superviseOpts{maxMem: 10 * 1_048_576, hasMaxMem: true, rss: func(int) int64 { return 1_048_576 },
		clock: func() float64 { clock += 1.0; return clock }, sleep: func(float64) { time.Sleep(100 * time.Millisecond) }},
		"sh", "-c", "sleep 0.3")
	assertEqual(t, 0, code)
}

func Test_sizes_and_the_group_rss_reader(t *testing.T) {
	// U+212A, the Kelvin sign, matches k under /i and downcases to k in Ruby.
	for text, want := range map[string]int64{"8G": 8 << 30, "512m": 512 << 20, "1.5GB": 1536 << 20, "4096": 4096, "512\u212a": 512 << 10, "2T": 2 << 40} {
		if got, err := size(text); err != nil || got != want {
			t.Errorf("size(%q) = %d, %v", text, got, err)
		}
	}
	if _, err := size("lots"); err == nil {
		t.Error("lots is a size")
	}
	ps := "10 100\n10 50\n11 999\n"
	assertEqual(t, int64(150*1024), groupRSS("macos", func(argv ...string) (string, bool) {
		if strings.Join(argv, " ") == "ps -axo pgid=,rss=" {
			return ps, true
		}
		return "", true
	}, 10))
	assertEqual(t, int64(0), groupRSS("linux", func(...string) (string, bool) { return "", false }, 10))
}

func Test_a_command_reading_a_terminal_gets_no_input_instead_of_stopping(t *testing.T) {
	code, _ := superviseRun(superviseOpts{timeout: 5, tty: func() bool { return true }}, "cat")
	assertEqual(t, 0, code)
}

func Test_a_command_that_cannot_be_executed_exits_126(t *testing.T) {
	code, err := superviseRun(superviseOpts{}, "/etc/hosts")
	assertEqual(t, 126, code)
	assertEqual(t, "machine: run: /etc/hosts: Permission denied - /etc/hosts\n", err)
	code, _ = superviseRun(superviseOpts{}, os.TempDir())
	assertEqual(t, 126, code)
}

func Test_a_memory_limit_under_a_megabyte_reads_in_kilobytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pid")
	clock := 0.0
	_, err := superviseRun(superviseOpts{maxMem: 100 * 1024, hasMaxMem: true, rss: func(int) int64 { return 300 * 1024 },
		clock: func() float64 { clock += runMemEvery; return clock }, sleep: func(float64) { time.Sleep(50 * time.Millisecond) }},
		"sh", "-c", "sleep 60 & echo $! > "+path+"; wait")
	matches(t, `memory limit \(300 KB of 100 KB\)`, err, true)
}

// A lone argument is a command line, as Process.spawn reads one.
func Test_a_single_argument_is_a_command_line(t *testing.T) {
	assertEqual(t, []string{"sleep", "1"}, commandLine("sleep  1"))
	assertEqual(t, []string{"/bin/sh", "-c", "exit 3"}, commandLine("exit 3"))
	assertEqual(t, []string{"/bin/sh", "-c", "A=1 env"}, commandLine("A=1 env"))
	assertEqual(t, []string{"/bin/sh", "-c", "echo $HOME"}, commandLine("echo $HOME"))
	assertEqual(t, []string{"./a=b"}, commandLine("./a=b"))
	code, _ := superviseRun(superviseOpts{}, "exit 3")
	assertEqual(t, 3, code)
}

func Test_run_without_a_command_or_with_a_bad_option_is_a_usage_error(t *testing.T) {
	for _, args := range [][]string{{"--timeout", "5"}, {"--timeout", "soon", "--", "true"}, {"--max-mem", "lots", "--", "true"}, {"stray", "--", "true"}} {
		var out, errw bytes.Buffer
		ctx := &Context{Platform: "macos", Runner: func(...string) (string, bool) { return "", true }, Out: &out, Err: &errw}
		code := Main(append([]string{"run"}, args...), ctx)
		if code != 2 || !regexp.MustCompile(`usage: machine\.rb`).MatchString(errw.String()) {
			t.Errorf("%v: %d %q", args, code, errw.String())
		}
	}
}
