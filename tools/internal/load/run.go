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

// pwd is Dir.pwd: getcwd's path, every symlink resolved. macOS's getcwd
// still names a removed directory, where getcwd(3) fails: a path that no
// longer exists raises as Ruby does.
func pwd(system sys.System) (string, error) {
	wd, err := system.Getwd()
	if err != nil {
		return "", &Raise{"Errno::ENOENT", err.Error()}
	}
	real, err := system.Realpath(wd)
	if errors.Is(err, fs.ErrNotExist) {
		return "", &Raise{"Errno::ENOENT", "No such file or directory - getcwd"}
	}
	if err != nil {
		return wd, nil
	}
	return real, nil
}

// utf8Argv is whether Ruby's ARGV is UTF-8. It matters even for ASCII: a
// control character inspects as \u0001 in UTF-8 and \x01 otherwise.
func utf8Argv(system sys.System) bool {
	exists := func(path string) bool { _, err := system.Stat(path); return err == nil }
	return rubyish.UTF8Locale(rubyish.Libc{Getenv: system.Getenv, Platform: system.Platform(), Exists: exists, ReadFile: system.ReadFile})
}
