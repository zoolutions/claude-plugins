//go:build darwin

package sys

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// realpath spells every name of the path as stored, as realpath(3) does:
// a case-insensitive volume opens "foo" for a folder named "Foo", and APFS
// opens a composed "é" for a decomposed one. Like realpath(3) it walks the
// path a name at a time, so a firmlink keeps the path it was asked by
// (/System/Volumes/Data/private/tmp stays so): symlinks are resolved first,
// then each name is the last name of the kernel's path for it (fcntl
// F_GETPATH). golang.org/x/sys/unix is for this call alone: syscall has no
// fcntl that takes a buffer.
//
// A name that cannot be opened (no read permission), or whose kernel path is
// the root (a volume's own root), keeps its spelling as asked.
func realpath(path string) (string, error) {
	resolved, err := evalSymlinks(path)
	if err != nil {
		return "", err
	}
	out := ""
	for _, name := range strings.Split(strings.TrimPrefix(resolved, "/"), "/") {
		if name == "" {
			continue
		}
		if got, err := getpath(out + "/" + name); err == nil && got != "/" {
			name = filepath.Base(got)
		}
		out += "/" + name
	}
	if out == "" {
		return "/", nil
	}
	return out, nil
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
