//go:build !windows

package sys

import "syscall"

// Writable is access(2) with W_OK, by the real ids (Ruby's File.writable?
// asks by the effective ones; they differ only for a setuid binary).
func (Real) Writable(path string) bool { return syscall.Access(path, 2) == nil }
