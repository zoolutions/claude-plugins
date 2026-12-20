package load

import (
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// Run is main, a cli.Tool: it prints the line and exits 0 (ok, unknown) or
// 3 (busy). What the script raises past its rescues (an argument that is
// not valid in ARGV's encoding, a NaN that must be rounded) exits 1 with
// nothing on stdout, as Ruby's uncaught exception does.
func Run(system sys.System, args []string, _ io.Reader, stdout, stderr io.Writer) int {
	enc := rubyish.ArgvEncoding(utf8Argv(system))
	e := NewEnv(system)
	thresholds, err := Options(args, enc, stderr)
	if err != nil {
		return crash(stderr, err)
	}
	mem := ReadMem(e)
	r := Reading{Mem: mem.Mem, Pressure: mem.Pressure, PSI: mem.PSI}
	r.CPU = ReadCPU(e)
	r.Load = ReadLoad(e)
	cores := Cores(e)
	r.Cores = &cores
	path, err := DiskPath(args, enc, stderr, func() (string, error) { return pwd(system) })
	if err != nil {
		return crash(stderr, err)
	}
	r.Disk = ReadDisk(e, path)
	line, code, err := Check(r, thresholds)
	if err != nil {
		return crash(stderr, err)
	}
	fmt.Fprintln(stdout, line)
	return code
}

func crash(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "load.rb: %s\n", err)
	return 1
}

// pwd is Dir.pwd: getcwd's path. Where getcwd(3) fails Ruby raises, so the
// port raises too. On macOS that takes Realpath: in a removed directory the
// system call still names it, and under an ancestor without search
// permission it answers where libc's getcwd fails (Linux's getcwd fails in
// the first and answers in the second, as Ruby does). On macOS Ruby
// composes the path (rubyish.NormalizeOSPath).
func pwd(system sys.System) (string, error) {
	wd, err := getwd(system)
	if err != nil {
		return "", getcwdRaise(err)
	}
	real, err := system.Realpath(wd)
	darwin := system.Platform() == "darwin"
	switch {
	case darwin && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission)):
		return "", getcwdRaise(err)
	case err != nil:
		real = wd
	}
	if darwin {
		real = rubyish.NormalizeOSPath(real)
	}
	return real, nil
}

func getcwdRaise(err error) *Raise {
	if errors.Is(err, fs.ErrPermission) {
		return &Raise{"Errno::EACCES", "Permission denied - getcwd"}
	}
	return &Raise{"Errno::ENOENT", "No such file or directory - getcwd"}
}

// utf8Argv is whether Ruby's ARGV is UTF-8. It matters even for ASCII: a
// control character inspects as \u0001 in UTF-8 and \x01 otherwise.
func utf8Argv(system sys.System) bool {
	exists := func(path string) bool { _, err := system.Stat(path); return err == nil }
	return rubyish.UTF8Locale(rubyish.Libc{Getenv: system.Getenv, Platform: system.Platform(), Exists: exists, ReadFile: system.ReadFile})
}
