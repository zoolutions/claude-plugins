//go:build !windows

package snapshot

import "syscall"

// writable is File.writable?: access(2) with W_OK.
func writable(path string) bool { return syscall.Access(path, 2) == nil }
