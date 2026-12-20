package load

import (
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// getwd is the getcwd(3) Dir.pwd calls. On the real machine it asks the
// system call, never $PWD (sys.Real's Getwd is os.Getwd, which trusts
// $PWD's spelling of the directory); under test the fake answers.
func getwd(system sys.System) (string, error) {
	switch system.(type) {
	case sys.Real, *sys.Real:
		return getcwd()
	}
	return system.Getwd()
}

// getcwd is syscall.Getwd, and os.Getwd where its buffer is too small, as
// libc's getcwd walks up for Ruby: Linux answers ENAMETOOLONG; macOS, whose
// getcwd Go calls with a 1,024-byte buffer, EINVAL, which it also answers in
// a directory it cannot read, where os.Getwd fails with EACCES as Ruby does.
func getcwd() (string, error) {
	for {
		dir, err := syscall.Getwd()
		switch {
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.ENAMETOOLONG), errors.Is(err, syscall.ERANGE), errors.Is(err, syscall.EINVAL):
			dir, err := os.Getwd()
			if errors.Is(err, syscall.ENAMETOOLONG) {
				return walkUp()
			}
			return dir, err
		}
		return dir, err
	}
}

// walkUp is libc's getcwd past os.Getwd's walk, which stops once its
// "../../.." reaches 1,024 bytes: it climbs one ".." at a time, names each
// directory by the entry in its parent with the same device and inode, and
// returns to where it started.
func walkUp() (string, error) {
	here, err := os.Open(".")
	if err != nil {
		return "", err
	}
	defer here.Close()
	defer here.Chdir()
	root, err := os.Stat("/")
	if err != nil {
		return "", err
	}
	dot, err := here.Stat()
	if err != nil {
		return "", err
	}
	var names []string
	for !os.SameFile(dot, root) {
		if err := syscall.Chdir(".."); err != nil { // os.Chdir would ask os.Getwd under test
			return "", err
		}
		name, up, err := entryOf(dot)
		if err != nil {
			return "", err
		}
		names = append(names, name)
		dot = up
	}
	slices.Reverse(names)
	return "/" + strings.Join(names, "/"), nil
}

// entryOf is the name in the working directory of child, and the working
// directory's own FileInfo.
func entryOf(child os.FileInfo) (string, os.FileInfo, error) {
	dir, err := os.Open(".")
	if err != nil {
		return "", nil, err
	}
	defer dir.Close()
	self, err := dir.Stat()
	if err != nil {
		return "", nil, err
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return "", nil, err
	}
	for _, name := range names {
		if info, err := os.Lstat(name); err == nil && os.SameFile(info, child) {
			return name, self, nil
		}
	}
	return "", nil, syscall.ENOENT
}
