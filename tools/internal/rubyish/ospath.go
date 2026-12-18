package rubyish

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// NormalizeOSPath is rb_str_normalize_ospath, which Dir.pwd applies on
// macOS: NFC, as CoreFoundation composes it, except that a code point in
// U+2000–U+2FFF, U+F900–U+FAFF or U+2F800–U+2FAFF stays as it is and ends
// the run before it; a byte that is not UTF-8 becomes U+FFFD. Unlike NFC,
// CoreFoundation leaves a trailing jamo (U+11A8–U+11C2) after a precomposed
// LV syllable apart: only L V T composes into one.
func NormalizeOSPath(s string) string {
	var out strings.Builder
	start := 0
	flush := func(end int) { out.WriteString(norm.NFC.String(s[start:end])) }
	prev := utf8.RuneError
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			flush(i)
			out.WriteString("\ufffd")
			start = i + size
		case r >= 0x2000 && r <= 0x2FFF || r >= 0xF900 && r <= 0xFAFF || r >= 0x2F800 && r <= 0x2FAFF:
			flush(i)
			out.WriteString(s[i : i+size])
			start = i + size
		case r >= 0x11A8 && r <= 0x11C2 && prev >= 0xAC00 && prev <= 0xD7A3 && (prev-0xAC00)%28 == 0:
			flush(i)
			start = i
		}
		prev = r
		i += size
	}
	flush(len(s))
	return out.String()
}
