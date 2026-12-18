package load

import (
	"errors"
	"os"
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
			return os.Getwd()
		}
		return dir, err
	}
}
