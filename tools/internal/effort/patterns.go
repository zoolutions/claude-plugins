package effort

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// effort.rb's two command patterns, for reference:
//
//	WAIT_COMMAND   = /\bgh\s+(pr\s+checks\b.*--watch|run\s+watch)\b|\b(for|until|while)\b[^\n]*?(?:;|\n)\s*do\b(?:(?!\bdone\b).)*?\bsleep\s+(?:\d{2,}s?|\d+[mh])\b/m
//	COMMIT_COMMAND = /\bgit\s+(-C\s+\S+\s+)?commit\b/
//
// Go's regexp has no lookahead, so the loop half of WAIT_COMMAND is matched
// by hand (waitLoop). Ruby's \s and \d are ASCII; its \b is Unicode-aware,
// so every pattern runs on asciiCommand(text), where Go's ASCII \b agrees.
const ws = `[ \t\n\v\f\r]`

var (
	ghWatchRe = regexp.MustCompile(`(?s)\bgh` + ws + `+(?:pr` + ws + `+checks\b.*--watch|run` + ws + `+watch)\b`)
	loopRe    = regexp.MustCompile(`\b(?:for|until|while)\b`)
	doRe      = regexp.MustCompile(`\A` + ws + `*do\b`)
	doneRe    = regexp.MustCompile(`\bdone\b`)
	sleepRe   = regexp.MustCompile(`\bsleep` + ws + `+(?:[0-9]{2,}s?|[0-9]+[mh])\b`)
	commitRe  = regexp.MustCompile(`\bgit` + ws + `+(?:-C` + ws + `+[^ \t\n\v\f\r]+` + ws + `+)?commit\b`)
)

// waitCommand is `command =~ WAIT_COMMAND`.
func waitCommand(command string) bool {
	text := asciiCommand(command)
	return ghWatchRe.MatchString(text) || waitLoop(text)
}

// commitCommand is `command =~ COMMIT_COMMAND`.
func commitCommand(command string) bool { return commitRe.MatchString(asciiCommand(command)) }

// waitLoop is WAIT_COMMAND's second half: a for, until or while; on its
// line a ";" (or the line's end); "do"; then a sleep of 10 s or more, or
// of minutes or hours, with no "done" between the do and the sleep.
func waitLoop(text string) bool {
	for _, k := range loopRe.FindAllStringIndex(text, -1) {
		for j := k[1]; j < len(text); j++ {
			if c := text[j]; c == ';' || c == '\n' {
				if m := doRe.FindStringIndex(text[j+1:]); m != nil && sleepsBeforeDone(text, j+1+m[1]) {
					return true
				}
				if c == '\n' {
					break
				}
			}
		}
	}
	return false
}

// sleepsBeforeDone is (?:(?!\bdone\b).)*?\bsleep… from at: a sleep match
// starting before the first done.
func sleepsBeforeDone(text string, at int) bool {
	rest := text[at:]
	s := sleepRe.FindStringIndex(rest)
	if s == nil {
		return false
	}
	d := doneRe.FindStringIndex(rest)
	return d == nil || s[0] < d[0]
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
