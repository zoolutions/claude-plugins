package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/machine"
)

// TestMain lets the test binary stand in for machine-tools: with
// MACHINE_TOOLS_MAIN set it is main, re-exec included.
func TestMain(m *testing.M) {
	if os.Getenv("MACHINE_TOOLS_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestRegistersTheSevenCommands(t *testing.T) {
	if names := strings.Join(program().Names(), " "); names != "govern log reap report run status worktrees" {
		t.Errorf("machine-tools registers %q", names)
	}
}

func TestVersionAndTools(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--version"}, strings.NewReader(""), &stdout, &stderr); code != 0 || stdout.String() != "machine-tools dev\n" {
		t.Errorf("--version = %d %q %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"--tools"}, strings.NewReader(""), &stdout, &stderr); code != 0 || stdout.String() != "govern log reap report run status worktrees\n" {
		t.Errorf("--tools = %d %q", code, stdout.String())
	}
	stderr.Reset()
	if code := run([]string{"budget"}, strings.NewReader(""), &stdout, &stderr); code != 2 ||
		!strings.HasPrefix(stderr.String(), "machine: invalid argument: budget\nusage: machine.rb") {
		t.Errorf("an unknown command = %d %q", code, stderr.String())
	}
	stderr.Reset()
	if code := run(nil, strings.NewReader(""), &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "usage: machine.rb") {
		t.Errorf("no command = %d %q", code, stderr.String())
	}
}

func TestTheProcessTitleCarriesTheCommand(t *testing.T) {
	if argv := retitle([]string{"govern", "--dry-run"}); strings.Join(argv, "|") != "machine govern|--dry-run" {
		t.Errorf("retitle = %q", argv)
	}
	for _, args := range [][]string{nil, {"--version"}, {"--tools"}, {"-h"}, {"--help"}, {"help"}} {
		if argv := retitle(args); argv != nil {
			t.Errorf("retitle(%q) = %q", args, argv)
		}
	}
	if args, ok := titled([]string{"machine govern", "--dry-run"}); !ok || strings.Join(args, "|") != "govern|--dry-run" {
		t.Errorf("titled = %q %v", args, ok)
	}
	if _, ok := titled([]string{"/x/machine-tools-darwin-arm64", "govern"}); ok {
		t.Error("a plain argv[0] is titled")
	}
}

func wrapper(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = append(os.Environ(), "MACHINE_TOOLS_MAIN=1")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func readPid(t *testing.T, path string) int {
	t.Helper()
	for i := 0; i < 50; i++ {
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
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func exitCode(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	err := cmd.Wait()
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	t.Fatal(err)
	return -1
}

func Test_a_term_sent_to_the_wrapper_reaches_the_group_and_the_wrapper_follows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pid")
	cmd := wrapper(t, "run", "--", "sh", "-c", "echo $$ > "+path+"; exec sleep 60")
	child := readPid(t, path)
	title, _ := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(cmd.Process.Pid)).Output()
	if !strings.HasPrefix(string(title), "machine run -- sh -c") {
		t.Errorf("title %q", title)
	}
	cmd.Process.Signal(syscall.SIGTERM)
	if code := exitCode(t, cmd); code != 143 {
		t.Errorf("exit %d", code)
	}
	if !waitGone(child) {
		t.Error("the command outlived TERM")
	}
}

func Test_a_hangup_sent_to_the_wrapper_reaches_the_group(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pid")
	cmd := wrapper(t, "run", "--", "sh", "-c", "echo $$ > "+path+"; exec sleep 60")
	child := readPid(t, path)
	cmd.Process.Signal(syscall.SIGHUP)
	if code := exitCode(t, cmd); code != 129 {
		t.Errorf("exit %d", code)
	}
	if !waitGone(child) {
		t.Error("the command outlived a hangup")
	}
}

func Test_the_command_line_takes_a_timeout_and_the_command_after_two_dashes(t *testing.T) {
	if code := exitCode(t, wrapper(t, "run", "--timeout", "1", "--", "sleep", "60")); code != 124 {
		t.Errorf("timeout exit %d", code)
	}
	if code := exitCode(t, wrapper(t, "run", "--timeout", "0", "--", "sh", "-c", "exit 7")); code != 7 {
		t.Errorf("exit %d", code)
	}
}

// Routing only, with a usage error: no mode ever runs on the real machine.
func TestWorktreesHasItsOwnCommandLine(t *testing.T) {
	for _, call := range []func([]string, *bytes.Buffer) int{
		func(args []string, errw *bytes.Buffer) int {
			return run(args, strings.NewReader(""), &bytes.Buffer{}, errw)
		},
		func(args []string, errw *bytes.Buffer) int {
			return program().Tools[args[0]](nil, args[1:], nil, &bytes.Buffer{}, errw)
		},
	} {
		var stderr bytes.Buffer
		if code := call([]string{"worktrees", "--bogus"}, &stderr); code != 2 ||
			!strings.Contains(stderr.String(), "usage: machine-tools worktrees") {
			t.Errorf("= %d %q", code, stderr.String())
		}
	}
	if strings.Contains(machine.Usage, "worktrees") {
		t.Error("machine.rb's usage names worktrees")
	}
}
