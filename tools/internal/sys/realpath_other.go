//go:build !darwin

package sys

func realpath(path string) (string, error) { return evalSymlinks(path) }
