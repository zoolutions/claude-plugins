//go:build darwin

package sys

import (
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// realpath asks the kernel for the path of the open file (fcntl F_GETPATH),
// which spells every name as stored, as realpath(3) does: a case-insensitive
// volume opens "foo" for a folder named "Foo", and APFS opens a composed
// "é" for a decomposed one. golang.org/x/sys/unix is for this call alone:
// syscall has no fcntl that takes a buffer.
//
// A path that exists but cannot be opened (no read permission) is resolved
// by name, and only its folder asked of the kernel.
func realpath(path string) (string, error) {
	if got, err := getpath(path); err == nil {
		return got, nil
	}
	resolved, err := evalSymlinks(path)
	if err != nil {
		return "", err
	}
	if dir, err := getpath(filepath.Dir(resolved)); err == nil {
		return filepath.Join(dir, filepath.Base(resolved)), nil
	}
	return resolved, nil
}

func getpath(path string) (string, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer unix.Close(fd)
	buf := make([]byte, unix.PathMax)
	_, err = unix.FcntlInt(uintptr(fd), unix.F_GETPATH, int(uintptr(unsafe.Pointer(&buf[0]))))
	runtime.KeepAlive(buf)
	if err != nil {
		return "", &os.PathError{Op: "fcntl", Path: path, Err: err}
	}
	for i, b := range buf {
		if b == 0 {
			return string(buf[:i]), nil
		}
	}
	return string(buf), nil
}
