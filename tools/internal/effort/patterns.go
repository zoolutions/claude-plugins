package effort

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dlclark/regexp2"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// The two command patterns, as effort.rb writes them.
const (
	waitCommandRuby   = `\bgh\s+(pr\s+checks\b.*--watch|run\s+watch)\b|\b(for|until|while)\b[^\n]*?(?:;|\n)\s*do\b(?:(?!\bdone\b).)*?\bsleep\s+(?:\d{2,}s?|\d+[mh])\b`
	commitCommandRuby = `\bgit\s+(-C\s+\S+\s+)?commit\b`
)

// matchTimeout bounds one match; a command that takes longer is no wait
// and no commit.
const matchTimeout = 2 * time.Second

var (
	// WAIT_COMMAND is /m: its dot matches a newline (Singleline).
	waitCommand   = compileRuby(waitCommandRuby, regexp2.Singleline)
	commitCommand = compileRuby(commitCommandRuby, 0)
)

// compileRuby compiles a Ruby pattern for regexp2. Ruby's \s, \S and \d are
// ASCII ([ \t\r\n\f\v], its complement, [0-9]) where .NET's are Unicode, so
// they are spelled out. Its \b is Unicode-aware with Onigmo's word set,
// which is not .NET's: matchRuby runs the pattern on asciiCommand(text),
// where every character is ASCII, so the two \b agree.
func compileRuby(pattern string, opts regexp2.RegexOptions) *regexp2.Regexp {
	pattern = strings.NewReplacer(`\s`, `[ \t\r\n\f\v]`, `\S`, `[^ \t\r\n\f\v]`, `\d`, `[0-9]`).Replace(pattern)
	re := regexp2.MustCompile(pattern, opts)
	re.MatchTimeout = matchTimeout
	return re
}

// asciiCommand maps every non-ASCII character to an ASCII one of the same
// classes for these patterns: a word character (rubyish.IsWord) to '_', any
// other to \x01, which is no word character, space, digit, newline or
// literal of either pattern.
func asciiCommand(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		switch {
		case r < utf8.RuneSelf:
			sb.WriteRune(r)
		case rubyish.IsWord(r):
			sb.WriteByte('_')
		default:
			sb.WriteByte(1)
		}
	}
	return sb.String()
}

// matchRuby is `text =~ pattern ? true : false`; a match past its timeout
// is false.
func matchRuby(re *regexp2.Regexp, text string) bool {
	ok, err := re.MatchString(asciiCommand(text))
	return err == nil && ok
}

// mentions is mentions?: the branch name as a word in a raw JSON line or a
// text, not part of a longer name (`fix` in `prefix`, `feat/x` in
// `feat/x-2`); the JSON escapes \n, \r and \t read as the space they stand
// for. Ruby's /(?<![\w.-])branch(?![\w\/-])/ with an ASCII \w, by hand.
func mentions(text, branch string) bool {
	if !strings.Contains(text, branch) {
		return false
	}
	text = escapes.Replace(text)
	for from := 0; ; {
		i := strings.Index(text[from:], branch)
		if i < 0 {
			return false
		}
		at := from + i
		end := at + len(branch)
		before := at == 0 || !isNameByte(text[at-1], '.')
		after := end == len(text) || !isNameByte(text[end], '/')
		if before && after {
			return true
		}
		if at >= len(text) {
			return false
		}
		_, size := utf8.DecodeRuneInString(text[at:])
		from = at + size
	}
}

var escapes = strings.NewReplacer(`\n`, "  ", `\r`, "  ", `\t`, "  ")

// isNameByte is [\w<extra>-] on one byte: an ASCII letter, digit, '_',
// '-' or extra. A byte of a multibyte character is none.
func isNameByte(c, extra byte) bool {
	return c == '_' || c == '-' || c == extra || isDigit(c) || (c|0x20 >= 'a' && c|0x20 <= 'z')
}
