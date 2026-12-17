package rubyish

import (
	"errors"
	"strings"
	"testing"
)

func TestUTF8Locale(t *testing.T) {
	// The darwin column is what Ruby 3.4's Encoding.locale_charmap said on
	// macOS; the linux columns what it said in ruby:3.4 (Debian, glibc 2.41,
	// only C.utf8 installed) and what glibc loads with en_US.utf8 in its
	// locale archive, as on an Ubuntu runner.
	files := map[string]bool{}
	for _, name := range []string{"en_US.UTF-8", "en_US.utf-8", "C.UTF-8", "UTF-8", "en_US", "fr_FR", "sv_SE.ISO8859-1", "sr_RS.UTF-8@latin"} {
		files["/usr/share/locale/"+name+"/LC_CTYPE"] = true
	}
	files["/usr/lib/locale/C.utf8/LC_CTYPE"] = true
	for _, tc := range []struct {
		env                         string
		darwin, debian, withArchive bool
	}{
		{"LC_ALL=en_US.UTF-8", true, false, true},
		{"LC_CTYPE=en_US.UTF-8", true, false, true},
		{"LANG=en_US.UTF-8", true, false, true},
		{"LC_ALL= LC_CTYPE=en_US.UTF-8", true, false, true},
		{"LC_ALL= LANG=C.UTF-8", true, true, true},
		{"LC_CTYPE= LANG=C.UTF-8", true, true, true},
		{"LC_ALL=C LANG=en_US.UTF-8", false, false, false},
		{"LC_CTYPE=C LANG=en_US.UTF-8", false, false, false},
		{"LC_ALL=C.UTF-8", true, true, true},
		{"LC_ALL=C.utf8", false, true, true},
		{"LC_ALL=en_US.utf8", false, false, true},
		{"LC_ALL=en_US.utf-8", true, false, true},
		{"LC_ALL=xx_YY.UTF-8", false, false, false},
		{"LC_ALL=UTF-8", true, false, false},
		{"LC_ALL=sv_SE.ISO8859-1", false, false, false},
		{"LC_ALL=en_US", true, false, false},
		{"LC_ALL=fr_FR", true, false, false},
		{"LC_ALL=POSIX", false, false, false},
		{"LC_ALL=zz", false, false, false},
		{"LC_ALL=en_US.UTF-8@x", false, false, false},
		{"LC_ALL=sr_RS.UTF-8@latin", true, false, false}, // macOS ships it
		{"LC_ALL=../en_US.UTF-8", false, false, false},
		{"", false, false, false},
	} {
		env := map[string]string{}
		for _, kv := range strings.Fields(tc.env) {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		getenv := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
		exists := func(path string) bool { return files[path] }
		noArchive := func(string) ([]byte, error) { return nil, errors.New("no archive") }
		archive := func(string) ([]byte, error) { return []byte("\x00\x01en_GB.utf8\x00en_US.utf8\x00"), nil }
		if got := UTF8Locale(Libc{getenv, "darwin", exists, noArchive}); got != tc.darwin {
			t.Errorf("darwin %q: got %v", tc.env, got)
		}
		if got := UTF8Locale(Libc{getenv, "linux", exists, noArchive}); got != tc.debian {
			t.Errorf("debian %q: got %v", tc.env, got)
		}
		if got := UTF8Locale(Libc{getenv, "linux", exists, archive}); got != tc.withArchive {
			t.Errorf("archive %q: got %v", tc.env, got)
		}
	}
}
