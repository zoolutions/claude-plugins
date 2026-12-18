package rubyish

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Scrub is String#scrub: every maximal invalid subpart becomes U+FFFD.
func Scrub(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	for i := 0; i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		if r != utf8.RuneError || n > 1 {
			sb.Write(b[i : i+n])
			i += n
			continue
		}
		sb.WriteRune(utf8.RuneError)
		i += invalidLen(b[i:])
	}
	return sb.String()
}

// invalidLen is the length of the longest prefix of b that could begin a
// valid UTF-8 sequence (at least 1).
func invalidLen(b []byte) int {
	lead := b[0]
	var need int
	lo, hi := byte(0x80), byte(0xBF)
	switch {
	case lead >= 0xC2 && lead <= 0xDF:
		need = 1
	case lead == 0xE0:
		need, lo = 2, 0xA0
	case lead >= 0xE1 && lead <= 0xEC, lead == 0xEE, lead == 0xEF:
		need = 2
	case lead == 0xED:
		need, hi = 2, 0x9F
	case lead == 0xF0:
		need, lo = 3, 0x90
	case lead >= 0xF1 && lead <= 0xF3:
		need = 3
	case lead == 0xF4:
		need, hi = 3, 0x8F
	default:
		return 1
	}
	n := 1
	for ; n <= need && n < len(b); n++ {
		if b[n] < lo || b[n] > hi {
			break
		}
		lo, hi = 0x80, 0xBF
	}
	return n
}

// StripChars are the bytes String#strip removes.
const StripChars = "\x00\t\n\v\f\r "

// Strip is String#strip.
func Strip(s string) string { return strings.Trim(s, StripChars) }

// Split is String#split(regexp) without a limit: each match's captures
// that matched join the fields, trailing empty fields are dropped and an
// empty string gives no fields. The patterns used here never match the
// empty string. s must be valid UTF-8 (Scrub it): Ruby raises on bytes
// that are not, where Split splits them.
func Split(re *regexp.Regexp, s string) []string {
	if s == "" {
		return nil
	}
	var parts []string
	beg := 0
	for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
		parts = append(parts, s[beg:m[0]])
		for i := 2; i < len(m); i += 2 {
			if m[i] >= 0 {
				parts = append(parts, s[m[i]:m[i+1]])
			}
		}
		beg = m[1]
	}
	parts = append(parts, s[beg:])
	return dropTrailingEmpty(parts)
}

// SplitString is String#split(string) without a limit; a single space
// splits as awk does, on runs of ASCII whitespace. s must be valid UTF-8,
// as for Split.
func SplitString(s, sep string) []string {
	if sep == " " {
		fields := strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune("\t\n\v\f\r ", r) })
		if len(fields) == 0 {
			return nil
		}
		return fields
	}
	if s == "" {
		return nil
	}
	parts := strings.Split(s, sep)
	return dropTrailingEmpty(parts)
}

// IsWord reports whether r counts as a word character for Ruby's \b on a
// UTF-8 string: Unicode properties, less what Go's newer Unicode assigns
// and Ruby 3.4's Unicode 15.0 does not (newerWords). Checked against Ruby
// 3.4 for every code point.
func IsWord(r rune) bool {
	if r < 0x80 {
		return r == '_' || (r >= '0' && r <= '9') || (r|0x20 >= 'a' && r|0x20 <= 'z')
	}
	if inNewerWords(r) {
		return false
	}
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.Is(unicode.Nd, r) ||
		unicode.Is(unicode.Pc, r) || unicode.Is(unicode.Nl, r) ||
		unicode.Is(unicode.Other_Alphabetic, r) || unicode.Is(unicode.No, r) && r < 0x100
}

// AsciiWords replaces every non-ASCII word character by '_' so Go's ASCII-only
// \b agrees with Ruby's Unicode \b. Only ASCII is ever captured from the result.
func AsciiWords(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	var sb strings.Builder
	for _, r := range s {
		if r >= 0x80 && IsWord(r) {
			sb.WriteByte('_')
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// Space is the character class of Ruby's [[:space:]] on a UTF-8 string.
const Space = `[\t-\r \x{85}\x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}]`

// Ws is Ruby's \s: ASCII only, and it includes \v (Go's \s does not).
const Ws = `[ \t\r\n\f\v]`

// dropTrailingEmpty is what split does past its last non-empty field; no
// field left is nil.
func dropTrailingEmpty(parts []string) []string {
	for len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	if len(parts) == 0 {
		return nil
	}
	return parts
}

// Downcase is String#downcase. It differs from strings.ToLower only where
// Unicode's full lowercase mapping does: a dotted capital I (U+0130) becomes
// "i" and a combining dot, not a bare "i".
func Downcase(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "\u0130", "i\u0307"))
}
