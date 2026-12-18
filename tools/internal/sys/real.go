package sys

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"syscall"
	"time"
)

// Real is the machine the binary runs on.
type Real struct{}

// waitDelay bounds a timed run's wait for its pipes once the command is
// done or killed: a grandchild that keeps them open must not hold the tool
// past its timeout. An untimed run waits for them, as Open3.capture2 does.
const waitDelay = 2 * time.Second

// Run runs opts.Argv and collects its output.
func (Real) Run(opts RunOpts) RunResult {
	if len(opts.Argv) == 0 {
		return RunResult{ExitCode: -1, StartErr: errors.New("sys: Run without a command")}
	}
	ctx := context.Background()
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, opts.Argv[0], opts.Argv[1:]...)
	cmd.Dir = opts.Dir
	if len(opts.Env) > 0 {
		cmd.Env = append(os.Environ(), opts.Env...)
	}
	cmd.Stdin = bytes.NewReader(opts.Stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// Killed by the timeout, known here rather than from the exit status
	// alone: on Windows a killed process exits 1. A kill that finds the
	// process already gone is no timeout.
	killed := false
	if opts.Timeout > 0 {
		cmd.WaitDelay = waitDelay
		cmd.Cancel = func() error {
			err := cmd.Process.Kill()
			killed = err == nil
			return err
		}
	}

	if err := cmd.Start(); err != nil {
		return RunResult{ExitCode: -1, StartErr: err}
	}
	result := RunResult{}
	if err := cmd.Wait(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			result.Err = err
		}
	}
	result.Stdout = stdout.Bytes()
	result.Stderr = stderr.Bytes()
	result.ExitCode = cmd.ProcessState.ExitCode()
	// On unix a command that exited by itself just before the kill landed
	// reports its own exit status; Windows cannot tell the two apart.
	if killed && (runtime.GOOS == "windows" || !cmd.ProcessState.Exited()) {
		result.TimedOut = true
		result.ExitCode = -1
		result.Err = nil
	} else if errors.Is(result.Err, context.DeadlineExceeded) {
		// The kill landed on a process that had already exited, and Wait
		// reports the deadline in place of the command's own success.
		result.Err = nil
	}
	return result
}

func (Real) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

func (Real) WriteFile(path string, data []byte, perm fs.FileMode) error {
	return os.WriteFile(path, data, perm)
}

func (Real) ReadDir(path string) ([]fs.DirEntry, error) { return os.ReadDir(path) }

// Glob sorts the whole paths: filepath.Glob sorts per directory.
func (Real) Glob(pattern string) ([]string, error) {
	matches, err := filepath.Glob(pattern)
	sort.Strings(matches)
	return matches, err
}

func (Real) Readlink(path string) (string, error) { return os.Readlink(path) }

func (Real) Lstat(path string) (fs.FileInfo, error) { return os.Lstat(path) }

func (Real) Stat(path string) (fs.FileInfo, error) { return os.Stat(path) }

func (Real) Realpath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func (Real) MkdirTemp(dir, pattern string) (string, error) { return os.MkdirTemp(dir, pattern) }

func (Real) RemoveAll(path string) error { return os.RemoveAll(path) }

// Getwd is getcwd's path, never $PWD's spelling of it (os.Getwd trusts $PWD,
// which may differ in case or symlinks). A path too long for the system
// call is found as os.Getwd finds it, as glibc's getcwd walks up for Ruby.
func (Real) Getwd() (string, error) {
	for {
		dir, err := syscall.Getwd()
		switch {
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, syscall.ERANGE):
			return os.Getwd()
		}
		return dir, err
	}
}

func (Real) Getenv(key string) (string, bool) { return os.LookupEnv(key) }

func (Real) Now() time.Time { return time.Now() }

func (Real) Sleep(d time.Duration) { time.Sleep(d) }

func (Real) Pid() int { return os.Getpid() }

func (Real) Platform() string { return runtime.GOOS }

func (Real) NumCPU() int { return runtime.NumCPU() }
