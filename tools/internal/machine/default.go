package machine

import (
	"os"
	"os/user"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// isTTY is $stdin.tty?: isatty(3), not "a character device" (/dev/null is one).
func isTTY(fd uintptr) bool {
	var termios syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, uintptr(ioctlGetTermios), uintptr(unsafe.Pointer(&termios)))
	return errno == 0
}

// RealRunner runs a command through sys.Real: stdout kept whatever the exit
// status, stderr dropped, stdin empty (Open3.capture2's).
func RealRunner(argv ...string) (string, bool) {
	r := sys.Real{}.Run(sys.RunOpts{Argv: argv})
	return string(r.Stdout), r.OK()
}

// systmpdir is Etc.systmpdir: macOS's per-user temp dir (confstr, here
// through getconf), /tmp elsewhere or when it cannot be read.
func systmpdir(platform string, runner Runner) string {
	if platform != "macos" {
		return "/tmp"
	}
	out, ok := runner("getconf", "DARWIN_USER_TEMP_DIR")
	out = strings.TrimSuffix(out, "\n")
	if !ok || out == "" {
		return "/tmp"
	}
	return out
}

// fileJoin is File.join: one "/" at each joint, so an empty first part
// gives an absolute path ("" and "machine" is "/machine").
func fileJoin(parts ...string) string {
	out := parts[0]
	for _, p := range parts[1:] {
		switch {
		case strings.HasSuffix(out, "/") && strings.HasPrefix(p, "/"):
			out += p[1:]
		case strings.HasSuffix(out, "/") || strings.HasPrefix(p, "/"):
			out += p
		default:
			out += "/" + p
		}
	}
	return out
}

// homeDir is Dir.home: $HOME when it is set, even to "", else the user's
// entry in the password database.
func homeDir() string {
	if home, ok := os.LookupEnv("HOME"); ok {
		return home
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

// Default is the machine this process runs on.
func Default() *Context {
	platform := "linux"
	if runtime.GOOS == "darwin" {
		platform = "macos"
	}
	home := homeDir()
	env := func(key, fallback string) string {
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		return fallback
	}
	readFile := func(path string) (string, error) {
		data, err := os.ReadFile(path)
		return string(data), err
	}
	start := time.Now()
	ctx := &Context{
		Table:     ProcessTable{Platform: platform, Runner: RealRunner, Readlink: os.Readlink},
		UID:       os.Getuid(),
		SelfPID:   os.Getpid(),
		Platform:  platform,
		Signals:   RealSignals{Platform: platform, Runner: RealRunner},
		Runner:    RealRunner,
		StateDir:  fileJoin(env("XDG_CACHE_HOME", fileJoin(home, ".cache")), "machine"),
		ConfigDir: env("XDG_CONFIG_HOME", fileJoin(home, ".config")),
		LogDir:    fileJoin(env("XDG_STATE_HOME", fileJoin(home, ".local", "state")), "machine"),
		Now:       start,
		Out:       os.Stdout,
		Err:       os.Stderr,
		Cores:     runtime.NumCPU(),
		DirExists: func(path string) bool {
			info, err := os.Stat(path)
			return err == nil && info.IsDir()
		},
		ReadFile: readFile,
		Sleep:    func(s float64) { time.Sleep(time.Duration(s * float64(time.Second))) },
		Clock:    func() float64 { return time.Since(start).Seconds() },
		TTY:      func() bool { return isTTY(os.Stdin.Fd()) },
	}
	ctx.Load = func() (float64, error) { return loadAverage(platform, RealRunner, readFile) }
	ctx.TmpRoots = func() []string {
		tmpdir, _ := os.LookupEnv("TMPDIR")
		return tmpRoots(tmpdir, systmpdir(platform, RealRunner))
	}
	return ctx
}
