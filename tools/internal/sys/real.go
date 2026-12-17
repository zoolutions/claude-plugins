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
	"time"
)

// Real is the machine the binary runs on.
type Real struct{}

// waitDelay bounds the wait for a killed command's pipes: a grandchild that
// keeps them open must not hold the tool past its timeout.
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
	cmd.WaitDelay = waitDelay

	if err := cmd.Start(); err != nil {
		return RunResult{ExitCode: -1, StartErr: err}
	}
	_ = cmd.Wait() // the exit status is in ProcessState
	code := cmd.ProcessState.ExitCode()
	return RunResult{
		Stdout:   stdout.Bytes(),
		Stderr:   stderr.Bytes(),
		ExitCode: code,
		TimedOut: code == -1 && errors.Is(ctx.Err(), context.DeadlineExceeded),
	}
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

func (Real) Getwd() (string, error) { return os.Getwd() }

func (Real) Getenv(key string) (string, bool) { return os.LookupEnv(key) }

func (Real) Now() time.Time { return time.Now() }

func (Real) Sleep(d time.Duration) { time.Sleep(d) }

func (Real) Pid() int { return os.Getpid() }

func (Real) Platform() string { return runtime.GOOS }

func (Real) NumCPU() int { return runtime.NumCPU() }
