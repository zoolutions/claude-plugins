package rubyre

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// span is the code points lo through hi.
type span struct{ lo, hi rune }

// charset is a set of code points: sorted, disjoint, non-adjacent spans.
type charset []span

func (c charset) add(lo, hi rune) charset { return union(c, charset{{lo, hi}}) }

func union(a, b charset) charset {
	all := append(append(charset{}, a...), b...)
	sort.Slice(all, func(i, j int) bool { return all[i].lo < all[j].lo })
	var out charset
	for _, s := range all {
		if n := len(out); n > 0 && s.lo <= out[n-1].hi+1 {
			if s.hi > out[n-1].hi {
				out[n-1].hi = s.hi
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

func (c charset) negate() charset {
	var out charset
	next := rune(0)
	for _, s := range c {
		if s.lo > next {
			out = append(out, span{next, s.lo - 1})
		}
		next = s.hi + 1
	}
	if next <= utf8.MaxRune {
		out = append(out, span{next, utf8.MaxRune})
	}
	return out
}

func (c charset) has(r rune) bool {
	i := sort.Search(len(c), func(i int) bool { return c[i].hi >= r })
	return i < len(c) && c[i].lo <= r
}

// ascii reports whether every member is below 0x80.
func (c charset) ascii() bool { return len(c) == 0 || c[len(c)-1].hi < 0x80 }

// fold adds every character that Ruby's case-insensitive matching folds
// onto an ASCII letter of c: the other case, and for s and k the long s
// (U+017F) and the Kelvin sign (U+212A). c must be ASCII.
func (c charset) fold() charset {
	out := c
	for r := rune('A'); r <= 'z'; r++ {
		if !c.has(r) {
			continue
		}
		for _, f := range orbit(r) {
			out = out.add(f, f)
		}
	}
	return out
}

// orbit is the characters Ruby's (?i) matches for an ASCII character.
func orbit(r rune) []rune {
	lower := r | 0x20
	if lower < 'a' || lower > 'z' {
		return []rune{r}
	}
	o := []rune{lower &^ 0x20, lower}
	switch lower {
	case 's':
		o = append(o, 0x17F)
	case 'k':
		o = append(o, 0x212A)
	}
	return o
}

// emit is the set as a regexp2 character class; nothing at all is a class
// no character is in.
func (c charset) emit() string {
	if len(c) == 0 {
		return `[^\x{0}-\x{10FFFF}]`
	}
	var sb strings.Builder
	sb.WriteByte('[')
	for _, s := range c {
		sb.WriteString(esc(s.lo))
		if s.hi != s.lo {
			if s.hi != s.lo+1 {
				sb.WriteByte('-')
			}
			sb.WriteString(esc(s.hi))
		}
	}
	sb.WriteByte(']')
	return sb.String()
}

// esc is one code point for regexp2, inside a class or out: ASCII letters
// and digits as themselves, everything else as \x{hex}.
func esc(r rune) string {
	if r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
		return string(r)
	}
	return `\x{` + strconv.FormatInt(int64(r), 16) + `}`
}

var (
	asciiWord  = charset{{'0', '9'}, {'A', 'Z'}, {'_', '_'}, {'a', 'z'}}
	asciiDigit = charset{{'0', '9'}}
	asciiSpace = charset{{'\t', '\r'}, {' ', ' '}} // \t \n \v \f \r and space: Ruby's \s has \v
	asciiHex   = charset{{'0', '9'}, {'A', 'F'}, {'a', 'f'}}
	newline    = charset{{'\n', '\n'}}
)

var (
	tablesOnce sync.Once
	tables     map[string]charset
)

// table is a generated class: "[:alpha:]", "\\p{Lu}", "\\b".
func table(name string) (charset, bool) {
	tablesOnce.Do(func() {
		tables = map[string]charset{}
		for key, text := range classData {
			var c charset
			for _, part := range strings.Split(text, ",") {
				if part == "" {
					continue
				}
				lo, hi, ranged := strings.Cut(part, "-")
				l, err := strconv.ParseInt(lo, 16, 32)
				h := l
				if ranged {
					h, err = strconv.ParseInt(hi, 16, 32)
				}
				if err != nil {
					panic(fmt.Sprintf("classData %q: %v", key, err))
				}
				c = append(c, span{rune(l), rune(h)})
			}
			tables[key] = c
		}
	})
	c, ok := tables[name]
	return c, ok
}
