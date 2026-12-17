package rubyish

import (
	"strings"
	"testing"
)

func TestUTF8Locale(t *testing.T) {
	// What Ruby 3.4's Encoding.locale_charmap said for each environment on
	// macOS, and what glibc reads on Linux.
	installed := func(path string) bool {
		for _, name := range []string{"en_US.UTF-8", "en_US.utf-8", "C.UTF-8", "UTF-8", "en_US", "fr_FR", "sv_SE.ISO8859-1"} {
			if path == "/usr/share/locale/"+name+"/LC_CTYPE" {
				return true
			}
		}
		return false
	}
	for _, tc := range []struct {
		env           string
		darwin, linux bool
	}{
		{"LC_ALL=en_US.UTF-8", true, true},
		{"LC_CTYPE=en_US.UTF-8", true, true},
		{"LANG=en_US.UTF-8", true, true},
		{"LC_ALL= LC_CTYPE=en_US.UTF-8", false, true},
		{"LC_ALL= LANG=en_US.UTF-8", false, true},
		{"LC_CTYPE= LANG=en_US.UTF-8", false, true},
		{"LC_ALL=C LANG=en_US.UTF-8", false, false},
		{"LC_CTYPE=C LANG=en_US.UTF-8", false, false},
		{"LC_ALL=C.UTF-8", true, true},
		{"LC_ALL=en_US.utf8", false, true},
		{"LC_ALL=en_US.utf-8", true, true},
		{"LC_ALL=xx_YY.UTF-8", false, true},
		{"LC_ALL=UTF-8", true, false},
		{"LC_ALL=sv_SE.ISO8859-1", false, false},
		{"LC_ALL=en_US", true, false},
		{"LC_ALL=fr_FR", true, false},
		{"LC_ALL=POSIX", false, false},
		{"LC_ALL=zz", false, false},
		{"LC_ALL=en_US.UTF-8@x", false, true},
		{"LC_ALL=../en_US.UTF-8", false, false},
		{"", false, false},
	} {
		env := map[string]string{}
		for _, kv := range strings.Fields(tc.env) {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		getenv := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
		if got := UTF8Locale(getenv, "darwin", installed); got != tc.darwin {
			t.Errorf("darwin %q: got %v", tc.env, got)
		}
		if got := UTF8Locale(getenv, "linux", installed); got != tc.linux {
			t.Errorf("linux %q: got %v", tc.env, got)
		}
	}
}
