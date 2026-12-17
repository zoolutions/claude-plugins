package rubyish

import (
	"bytes"
	"strings"
)

// Libc is what UTF8Locale reads: the environment, the platform and the
// locale files the C library would load.
type Libc struct {
	Getenv   func(key string) (string, bool)
	Platform string                            // runtime.GOOS
	Exists   func(path string) bool            // symlinks followed
	ReadFile func(path string) ([]byte, error) // for glibc's locale archive
}

// UTF8Locale tells whether Ruby's locale encoding, the encoding of its
// ARGV, is UTF-8: whether the locale setlocale(LC_CTYPE, "") loads from
// LC_ALL, LC_CTYPE or LANG names the UTF-8 codeset. A locale that is not
// installed is the C locale.
//
// On macOS the first of the three that is set wins, even when empty (the C
// locale); the locale lives in /usr/share/locale, and one without a codeset
// ("en_US", "UTF-8") is UTF-8 there. glibc skips an empty variable, wants
// a "lang.codeset" name whose codeset reads "utf8" once lowercased and
// stripped of dashes, and finds the locale in /usr/lib/locale, as a
// directory or in locale-archive; C.utf8 is built in.
func UTF8Locale(c Libc) bool {
	darwin := c.Platform == "darwin"
	name := ""
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		v, set := c.Getenv(key)
		if set && (v != "" || darwin) {
			name = v
			break
		}
	}
	if name == "" || name == "C" || name == "POSIX" || strings.Contains(name, "/") {
		return false
	}
	lang, codeset, dotted := strings.Cut(name, ".")
	if darwin {
		return c.Exists("/usr/share/locale/"+name+"/LC_CTYPE") && (codeset == "" || strings.EqualFold(codeset, "UTF-8"))
	}
	codeset, modifier, _ := strings.Cut(codeset, "@")
	if !dotted || !strings.EqualFold(strings.ReplaceAll(codeset, "-", ""), "utf8") {
		return false
	}
	normal := lang + ".utf8"
	if modifier != "" {
		normal += "@" + modifier
	}
	if normal == "C.utf8" || c.Exists("/usr/lib/locale/"+name+"/LC_CTYPE") || c.Exists("/usr/lib/locale/"+normal+"/LC_CTYPE") {
		return true
	}
	archive, err := c.ReadFile("/usr/lib/locale/locale-archive")
	return err == nil && (bytes.HasPrefix(archive, []byte(normal+"\x00")) || bytes.Contains(archive, []byte("\x00"+normal+"\x00")))
}
