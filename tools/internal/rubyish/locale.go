package rubyish

import "strings"

// UTF8Locale tells whether Ruby's locale encoding, the encoding of its
// ARGV, is UTF-8: the locale setlocale(LC_CTYPE, "") picks from LC_ALL,
// LC_CTYPE and LANG names the UTF-8 codeset. getenv reads the environment;
// installed tells whether a path exists.
//
// On macOS the first of the three that is set wins, even when empty (which
// is the C locale); it must be installed under /usr/share/locale, and one
// without a codeset ("en_US", "UTF-8") is UTF-8. On Linux, glibc skips an
// empty variable and reads the codeset loosely ("en_US.utf8"); whether the
// locale is installed is not checked, so a missing UTF-8 locale, which
// glibc replaces with C, still counts as UTF-8.
func UTF8Locale(getenv func(string) (string, bool), platform string, installed func(path string) bool) bool {
	name := ""
	for _, key := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		v, set := getenv(key)
		if set && (v != "" || platform == "darwin") {
			name = v
			break
		}
	}
	if name == "" || name == "C" || name == "POSIX" || strings.Contains(name, "/") {
		return false
	}
	_, codeset, _ := strings.Cut(name, ".")
	if platform == "darwin" {
		return installed("/usr/share/locale/"+name+"/LC_CTYPE") && (codeset == "" || strings.EqualFold(codeset, "UTF-8"))
	}
	codeset, _, _ = strings.Cut(codeset, "@")
	return strings.EqualFold(strings.ReplaceAll(codeset, "-", ""), "utf8")
}
