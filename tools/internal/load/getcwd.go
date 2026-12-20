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

// getcwd is syscall.Getwd, and walkUp where its buffer is too small, as
// libc's getcwd walks up for Ruby: Linux answers ENAMETOOLONG; macOS, whose
// getcwd Go calls with a 1,024-byte buffer, EINVAL, which it also answers in
// a directory it cannot search, where walkUp fails with EACCES as Ruby does.
// Not os.Getwd: it would take a $PWD that names the directory by a symlink.
func getcwd() (string, error) {
	for {
		dir, err := syscall.Getwd()
		switch {
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.ENAMETOOLONG), errors.Is(err, syscall.ERANGE), errors.Is(err, syscall.EINVAL):
			return walkUp()
		}
		return dir, err
	}
}

// walkUp is libc's getcwd past the system call (and past os.Getwd's walk,
// which stops once its "../../.." reaches 1,024 bytes): it names each
// directory by the entry in its parent with the same device and inode,
// climbing one ".." at a time once that name is found, and comes back down
// by the names it found, whether or not it reached the root. Like libc it reads only the parents.
func walkUp() (string, error) {
	root, err := os.Stat("/")
	if err != nil {
		return "", err
	}
	dot, err := os.Lstat(".")
	if err != nil {
		return "", err
	}
	var names []string
	defer func() {
		for i := len(names) - 1; i >= 0; i-- {
			if syscall.Chdir(names[i]) != nil { // os.Chdir would ask os.Getwd under test
				return // the path is still right: df gets it whole, and nothing else is relative
			}
		}
	}()
	for !os.SameFile(dot, root) {
		name, up, err := entryInParent(dot)
		if err != nil {
			return "", err
		}
		if err := syscall.Chdir(".."); err != nil {
			return "", err
		}
		names = append(names, name)
		dot = up
	}
	path := slices.Clone(names)
	slices.Reverse(path)
	return "/" + strings.Join(path, "/"), nil
}

// entryInParent is the name in ".." of the working directory, here, and
// the FileInfo of "..".
func entryInParent(here os.FileInfo) (string, os.FileInfo, error) {
	parent, err := os.Open("..")
	if err != nil {
		return "", nil, err
	}
	defer parent.Close()
	up, err := parent.Stat()
	if err != nil {
		return "", nil, err
	}
	names, err := parent.Readdirnames(-1)
	if err != nil {
		return "", nil, err
	}
	for _, name := range names {
		if info, err := os.Lstat("../" + name); err == nil && os.SameFile(info, here) {
			return name, up, nil
		}
	}
	return "", nil, syscall.ENOENT
}
