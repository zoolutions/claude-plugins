// Package rubyre compiles a Ruby (Onigmo) regular expression, as rigor's
// signal patterns are written, into a github.com/dlclark/regexp2 one that
// matches exactly the lines Ruby's would.
//
// The invariant: never accept a pattern that matches differently from Ruby.
// The pattern is parsed here, construct by construct, and only what is
// known to behave the same is accepted. Everything else fails to compile:
// a syntax error Ruby also reports, or a construct this package does not
// reproduce (an *Error whose Construct is one of Unsupported). Either way
// rigor treats the pattern as a bad signal, which makes the change
// critical: the same outcome as an invalid pattern in Ruby, never a silent
// miss.
//
// Nothing of regexp2's own Unicode semantics is used: every character
// class, \w and \b included, is emitted as explicit code-point ranges taken
// from Ruby 3.4 (classes_data.go), case-insensitive matching is spelled out
// as classes of the characters Ruby folds together (ß for ss, ſ for s, K
// for k), and Ruby's option scoping, interval and quantifier rules are
// applied while parsing. Subjects are single lines: rigor never matches
// across a newline.
//
// regexp2 backtracks and Ruby has no time limit; a match that runs past
// MatchTimeout is an error, which rigor also turns into critical.
package rubyre

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dlclark/regexp2"
)

// MatchTimeout bounds one match: past it MatchString returns an error.
const MatchTimeout = 2 * time.Second

// Regexp is a compiled pattern.
type Regexp struct {
	source string
	re     *regexp2.Regexp
}

// Error is why a pattern does not compile. Construct names the Unsupported
// entry when Ruby accepts the pattern and this package does not reproduce
// it; it is empty for a pattern Ruby rejects too.
type Error struct {
	Construct string
	Msg       string
}

func (e *Error) Error() string { return e.Msg }

// Compile is Regexp.new(pattern) for a UTF-8 pattern.
func Compile(pattern string) (re *Regexp, err error) {
	src, err := translate(pattern)
	var e *Error
	if errors.As(err, &e) && e.Construct == "" {
		// RegexpError's message ends with the pattern, as /.../ shows it.
		return nil, &Error{Msg: e.Msg + ": /" + regDesc(pattern) + "/"}
	}
	if err != nil {
		return nil, err
	}
	compiled, cerr := regexp2.Compile(src, regexp2.Multiline)
	if cerr != nil {
		// A translation regexp2 cannot read is a bug here, never a
		// pattern to accept.
		return nil, &Error{Construct: "", Msg: "internal: " + cerr.Error()}
	}
	compiled.MatchTimeout = MatchTimeout
	return &Regexp{source: pattern, re: compiled}, nil
}

// MatchString is Regexp#match?(line) for a line without a newline.
func (r *Regexp) MatchString(line string) (bool, error) {
	return r.re.MatchString(line)
}

// String is the Ruby pattern it was compiled from.
func (r *Regexp) String() string { return r.source }

// Translated is the regexp2 pattern, for tests and debugging.
func Translated(pattern string) (string, error) { return translate(pattern) }

// Unsupported is every construct Ruby accepts and Compile rejects, with the
// spelling to use instead where one exists. plugins/flow/README.md lists
// the same table (a test keeps them equal).
var Unsupported = []struct{ Construct, Example, Instead string }{
	{"possessive quantifier", "`a++`, `a*+`, `a?+`", "an atomic group: `(?>a+)`"},
	{"subexpression call", "`\\g<name>`", ""},
	{"keep", "`\\K`", "a look-behind: `(?<=a)b`"},
	{"linebreak, grapheme, \\N or \\O escape", "`\\R`, `\\X`, `\\N`, `\\O`", ""},
	{"search-start anchor", "`\\G`", ""},
	{"absence operator", "`(?~abc)`", ""},
	{"conditional group", "`(?(1)a|b)`", ""},
	{"class intersection", "`[a-z&&[^aeiou]]`", "list the characters"},
	{"property name", "`\\p{Alpha}` spelled otherwise, scripts such as `\\p{Greek}`", "a listed name: `\\p{L}`, `\\p{Alpha}`, `[[:alpha:]]`"},
	{"property without braces", "`\\pL`", "`\\p{L}`"},
	{"\\u{...} escape", "`\\u{1F600}`", "`\\uXXXX` or the character itself"},
	{"octal escape or multi-digit backreference", "`\\0`, `\\012`, `\\10`", "the same byte as `\\xNN`: `\\x00` for `\\0`, `\\x0A` for `\\012`, `\\x08` for `\\10` (after ten groups `\\10` is a backreference, which has no replacement)"},
	{"control or meta escape", "`\\cA`, `\\C-a` (Ruby itself refuses `\\M-a` in a UTF-8 pattern)", "`\\x01` for `\\cA` and `\\C-a`"},
	{"escaped letter, digit or non-ASCII character Ruby reads as itself", "`\\y`, `\\é`, `[\\A]`", "the character itself"},
	{"charset option", "`(?a)`, `(?d)`, `(?u)`", ""},
	{"backreference", "`(a)\\1`, `\\k<name>`", "spell the text out"},
	{"duplicate or non-ASCII group name", "`(?<a>x)(?<a>y)`, `(?<é>x)`", "distinct ASCII names"},
	{"non-ASCII literal under (?i)", "`(?i)é`", "a class: `[éÉ]`"},
	{"non-ASCII class member, property or POSIX bracket under (?i)", "`(?i)[é]`, `(?i)\\p{Lu}`", "drop `(?i)` for that part: `(?-i:[éÉ])`"},
	{"case-folded pair across a one-letter class under (?i)", "`(?i)[s]s`", "write the letters plainly: `(?i)ss`"},
	{"\"[:\" that is not a POSIX bracket", "`[[:foo]]`", "`[:]` first or last: `[a:]`"},
	{"class holding ß or a ligature under (?i)", "`(?i)[^a-z]`, `(?i)[\\W]` (a negated class holds them)", "`(?-i:[^a-zA-Z])`"},
	{"case-folded pair inside a look-behind under (?i)", "`(?i)(?<=ss)b`", "`(?<=[sS][sS])b`"},
	{"(?i) s or k before more of the pattern", "`(?i:s)t`, `(?i)(?:s|a)t`, `(?i:\\w)t`, `(?i:s)(?:é|😀)` (Ruby misses `ſ` and `K` there)", "end the pattern with the case-folded run (a group or an option splits it), or follow the run with `*` or `+`: `(?i)st`, `(?i)secret\\s*=`"},
	{"repeat of two or more copies that can match empty", "`(?:\\B|x){3}`, `(?:x?){2}` (Ruby leaves the loop after an empty copy: `(?:\\B|x){3}$` misses `xx`)", "repeat the part that consumes, with the bounds you mean: `(?:x?){2}` is `x{0,2}`"},
	{"greedy class before a (?i) literal", "`[A-Z_]+(?i:key)`, `[^a]*(?i:a)` (Ruby misses `API_KEY` and `1A`: it makes the repeat possessive)", "make the repeat lazy: `[A-Z_]+?(?i:key)` (a look-ahead, `(?:x+)?` and `(?i)\\W+` count too)"},
	{"(?i) s or k with \\z or \\Z", "`(?i)s\\z` (Ruby misses `ſ` and `K` there)", "`$`, or `(?-i:[sS])\\z`"},
	{"repeat of s, t, f, i or l under (?i)", "`(?i)s{2}`, `(?i)(?:ts){2}`, `(?i)ss{1}`", "write it out: `(?i)ss`, `(?i)tsts`"},
	{"\".*\" after an anchor or look-around", "`\\B.+x`, `(?m)\\z.*`", "`[^\\n]*`, or put the anchor after it"},
	{"isolated (?x) or (?-x) inside a group", "`(?:a(?x) b)`", "`(?x:...)` or `(?x)` at the start"},
	{"quantified anchor or look-around", "`^*`, `\\b+`, `(?=a)*`", "drop the quantifier"},
	{"capture or look-behind inside a look-behind", "`(?<=(a))b`, `(?<=(?<=a)b)c`", "`(?<=(?:a))b`"},
	{"invalid interval under (?x)", "`(?x)a{1, 2}`", "`a{1,2}`, or `\\{` for a brace"},
	{"\"-\" before a nested class", "`[a-[y]]`, `[a[x]-[y]]`", "`[a\\-[y]]`"},
	{"comment then \"?\" after an opening parenthesis", "`((?#c)?a)`", "drop the comment"},
	{"comment with a backslash", "`(?#a\\)b)`", ""},
	{"nesting deeper than 200", "", ""},
	{"case-folding expansion too large", "`(?i)` and a long run of `s`, `f`", ""},
}

// unsupported returns the error for a construct of Unsupported.
func unsupported(construct, detail string) *Error {
	for _, u := range Unsupported {
		if u.Construct == construct {
			return &Error{Construct: construct, Msg: "not supported: " + construct + ": " + detail}
		}
	}
	panic("rubyre: undocumented construct " + construct)
}

// IsPrint is Ruby 3.4's [[:print:]] on a UTF-8 string: the characters
// String#inspect shows as themselves.
func IsPrint(r rune) bool {
	set, _ := table("[:print:]")
	return set.has(r)
}

// IsAlpha is Ruby 3.4's [[:alpha:]] on a UTF-8 string.
func IsAlpha(r rune) bool {
	set, _ := table("[:alpha:]")
	return set.has(r)
}

// regDesc is the pattern as Ruby's RegexpError message shows it: "/"
// escaped, a backslash and what follows kept, an ASCII control character
// other than whitespace as \xNN.
func regDesc(pattern string) string {
	var b strings.Builder
	for i := 0; i < len(pattern); {
		c := pattern[i]
		switch {
		case c == '\\' && i+1 < len(pattern):
			_, n := utf8.DecodeRuneInString(pattern[i+1:])
			b.WriteString(pattern[i : i+1+n])
			i += 1 + n
			continue
		case c == '/':
			b.WriteString(`\/`)
		case c >= 0x80:
			_, n := utf8.DecodeRuneInString(pattern[i:])
			b.WriteString(pattern[i : i+n])
			i += n
			continue
		case c >= 0x20 && c < 0x7f, c == ' ', c >= '\t' && c <= '\r':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, `\x%02X`, c)
		}
		i++
	}
	return b.String()
}
