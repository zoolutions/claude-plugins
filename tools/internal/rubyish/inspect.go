package rubyish

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Encoding is the encoding of an ARGV string: UTF-8 under a UTF-8 locale
// (UTF8Locale), else BINARY. Under the C locale Ruby makes an ASCII-only
// argument US-ASCII and any other BINARY (rb_external_str_new_with_enc),
// which neither a regexp nor inspect can tell from BINARY.
type Encoding int

const (
	UTF8 Encoding = iota
	Binary
)

// ArgvEncoding is ARGV's Encoding under a locale that is UTF-8 or not.
func ArgvEncoding(utf8Locale bool) Encoding {
	if utf8Locale {
		return UTF8
	}
	return Binary
}

// Valid is String#valid_encoding?: a regexp match on a string that is not
// raises "invalid byte sequence in UTF-8".
func (e Encoding) Valid(s string) bool { return e != UTF8 || utf8.ValidString(s) }

// String is the encoding's Ruby name, as an ArgumentError names it.
func (e Encoding) String() string { return [...]string{"UTF-8", "BINARY (ASCII-8BIT)"}[e] }

// Inspect is String#inspect for a string in e, where e is also the default
// external encoding (so it is for ARGV). In UTF-8 a printable character
// (Onigmo's Print, Unicode 15.0) stays as it is, other characters become
// \uXXXX or \u{XXXXX}; in BINARY every byte outside printable ASCII
// becomes \xXX, as does every byte of an invalid UTF-8 sequence.
func Inspect(s string, e Encoding) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for i := 0; i < len(s); {
		r, n := rune(s[i]), 1
		if e == UTF8 {
			r, n = utf8.DecodeRuneInString(s[i:])
		}
		if r == utf8.RuneError && n == 1 {
			fmt.Fprintf(&sb, "\\x%02X", s[i])
			i++
			continue
		}
		i += n
		switch r {
		case '"', '\\':
			sb.WriteByte('\\')
			sb.WriteRune(r)
			continue
		case '#':
			if i < len(s) && (s[i] == '$' || s[i] == '@' || s[i] == '{') {
				sb.WriteString("\\#")
				continue
			}
		case '\n':
			sb.WriteString(`\n`)
			continue
		case '\r':
			sb.WriteString(`\r`)
			continue
		case '\t':
			sb.WriteString(`\t`)
			continue
		case '\f':
			sb.WriteString(`\f`)
			continue
		case '\v':
			sb.WriteString(`\v`)
			continue
		case '\b':
			sb.WriteString(`\b`)
			continue
		case '\a':
			sb.WriteString(`\a`)
			continue
		case 0x1b:
			sb.WriteString(`\e`)
			continue
		}
		switch {
		case r >= 0x20 && r < 0x7f, e == UTF8 && r != 0x85 && printable(r):
			sb.WriteRune(r)
		case e != UTF8:
			fmt.Fprintf(&sb, "\\x%02X", r)
		case r < 0x10000:
			fmt.Fprintf(&sb, "\\u%04X", r)
		default:
			fmt.Fprintf(&sb, "\\u{%X}", r)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

func printable(r rune) bool {
	i := sort.Search(len(printRanges), func(i int) bool { return printRanges[i][1] >= r })
	return i < len(printRanges) && printRanges[i][0] <= r
}
