package cleanup

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// lock holds the one lock over a run that removes.
func (e *env) lock() (release func(), err error) {
	path := e.xdg("XDG_STATE_HOME", ".local/state") + "/machine/clean.lock"
	if !filepath.IsAbs(path) {
		return nil, errors.New("the state folder is not an absolute path: " + path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another run holds " + path)
	}
	return func() { f.Close() }, nil
}
