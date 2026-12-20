package rubyish

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// NormalizeOSPath is rb_str_normalize_ospath, which Dir.pwd applies on
// macOS: NFC, as CoreFoundation composes it, except that a code point in
// U+2000–U+2FFF, U+F900–U+FAFF or U+2F800–U+2FAFF stays as it is and ends
// the run before it; a byte that is not UTF-8 becomes U+FFFD.
//
// CoreFoundation's NFC differs from Unicode's (golang.org/x/text) in three
// places, pinned by testdata/ospath.txt.gz as macOS 27.3 reads them (another
// macOS may know newer code points; that changes only the spelling df gets):
//   - a trailing jamo (U+11A8–U+11C2) after a precomposed LV syllable stays
//     apart: only L V T composes into one;
//   - U+0F73, U+0F75 and U+0F81, starters that decompose into marks, start
//     a new run: nothing before them reorders past or composes across them;
//   - it does not know Todhri's and Kirat Rai's compositions (Unicode 16):
//     their composed letters stay as they are, and their parts never
//     compose.
func NormalizeOSPath(s string) string {
	var out strings.Builder
	start := 0
	flush := func(end int) { out.WriteString(composeRun(s[start:end])) }
	prev := utf8.RuneError
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			flush(i)
			out.WriteString("\ufffd")
			start = i + size
		case verbatim(r):
			flush(i)
			out.WriteString(s[i : i+size])
			start = i + size
		case r >= 0x11A8 && r <= 0x11C2 && prev >= 0xAC00 && prev <= 0xD7A3 && (prev-0xAC00)%28 == 0,
			r == 0x0F73 || r == 0x0F75 || r == 0x0F81:
			flush(i)
			start = i
		}
		prev = r
		i += size
	}
	flush(len(s))
	return out.String()
}

// verbatim is a code point CoreFoundation passes through untouched: Ruby's
// excluded ranges, the composed Todhri and Kirat Rai letters, and the
// noncharacters composeRun borrows.
func verbatim(r rune) bool {
	switch {
	case r >= 0x2000 && r <= 0x2FFF, r >= 0xF900 && r <= 0xFAFF, r >= 0x2F800 && r <= 0x2FAFF:
		return true
	case r == 0x105C9, r == 0x105E4, r >= 0x16D68 && r <= 0x16D6A, r >= 0xFDD0 && r <= 0xFDD3:
		return true
	}
	return false
}

// unknownStarters are the starters of the compositions CoreFoundation does
// not know, each with the noncharacter that stands in for it while a run is
// composed: a starter of class 0 that composes with nothing.
var unknownStarters = strings.NewReplacer("\U000105D2", "\ufdd0", "\U000105DA", "\ufdd1", "\U00016D63", "\ufdd2", "\U00016D67", "\ufdd3")

var restoreStarters = strings.NewReplacer("\ufdd0", "\U000105D2", "\ufdd1", "\U000105DA", "\ufdd2", "\U00016D63", "\ufdd3", "\U00016D67")

func composeRun(run string) string {
	return restoreStarters.Replace(norm.NFC.String(unknownStarters.Replace(run)))
}
