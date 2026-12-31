package cleanup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// lock holds the one lock over a run that removes.
func (e *env) lock() (release func(), err error) {
	state := xdg(e.system, "XDG_STATE_HOME", ".local/state")
	if state == "" {
		return nil, errors.New("HOME is not set, so there is no place for the lock")
	}
	path := state + "/machine/clean.lock"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, notLocked(path, err)
	}
	return func() { f.Close() }, nil
}

// notLocked tells another run from a file system that cannot lock.
func notLocked(path string, err error) error {
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errors.New("another run holds " + path)
	}
	return fmt.Errorf("could not lock %s: %w", path, err)
}
