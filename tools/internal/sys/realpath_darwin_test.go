//go:build darwin

package sys

import (
	"os"
	"path/filepath"
	"testing"
)

// The kernel's spelling, as realpath(3) gives it on a case-insensitive,
// normalization-insensitive volume; Ruby's File.realpath composes it after.
func TestRealpathSpellsNamesAsStored(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nfd := filepath.Join(dir, "cafe\u0301")
	upper := filepath.Join(dir, "Foo")
	for _, d := range []string{nfd, upper} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]string{
		filepath.Join(dir, "caf\u00e9"):        nfd,
		filepath.Join(dir, "foo"):              upper,
		filepath.Join(dir, "FOO", "..", "foo"): upper,
	}
	if _, err := os.Stat(filepath.Join(dir, "caf\u00e9")); err != nil {
		t.Skip("this volume tells the two forms apart")
	}
	for asked, want := range cases {
		if got, err := (Real{}).Realpath(asked); err != nil || got != want {
			t.Errorf("Realpath(% x) = % x, %v; want % x", asked, got, err, want)
		}
	}

	locked := filepath.Join(upper, "Locked")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	if got, err := (Real{}).Realpath(filepath.Join(dir, "foo", "Locked")); err != nil || got != locked {
		t.Errorf("Realpath of an unreadable folder = %q, %v; want %q", got, err, locked)
	}
	for _, missing := range []string{filepath.Join(dir, "missing"), dir + "/a\x00b"} {
		if got, err := (Real{}).Realpath(missing); err == nil {
			t.Errorf("Realpath(%q) = %q, want an error", missing, got)
		}
	}
}

// realpath(3) walks the path a name at a time, so a firmlink keeps the
// path it was asked by: /System/Volumes/Data/private/tmp is not /private/tmp.
// The volume root keeps its own name.
func TestRealpathKeepsAFirmlinkPath(t *testing.T) {
	if _, err := os.Stat("/System/Volumes/Data/private/tmp"); err != nil {
		t.Skip("no data volume firmlinks")
	}
	for asked, want := range map[string]string{
		"/system/volumes/data/private/tmp": "/System/Volumes/Data/private/tmp",
		"/system/volumes/data":             "/System/Volumes/Data",
		"/tmp":                             "/private/tmp",
		"/":                                "/",
	} {
		if got, err := (Real{}).Realpath(asked); err != nil || got != want {
			t.Errorf("Realpath(%q) = %q, %v; want %q", asked, got, err, want)
		}
	}
}
