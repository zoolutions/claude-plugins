package effort

import (
	"regexp"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

var (
	// Run on wordsAsQ(text), so \b is Ruby's Unicode-aware one.
	answerRe  = regexp.MustCompile(`\A[*_` + "`" + `#` + wsClass + `]*(PASS WITH NOTES|PASS|BLOCK)\b`)
	verdictRe = regexp.MustCompile(`\b(PASS WITH NOTES|PASS|BLOCK)\b`)
	modeRe    = regexp.MustCompile(`(?im)^[*_` + "`" + wsClass + `-]*Mode[*_` + "`" + wsClass + `]*:[*_` + "`" + wsClass + `]*(full|delta)\b`)
)

// wsClass is Ruby's \s inside a character class.
const wsClass = ` \t\r\n\f\v`

// lstrip is String#lstrip: leading whitespace and NUL.
func lstrip(s string) string { return strings.TrimLeft(s, rubyish.StripChars) }

// answers is answers: one answer per pass a validator gave in the window,
// an answer opening with its verdict, the last per message; a validator
// that never opened one gives its last text (nil: still working).
func answers(picked []Picked) []*string {
	var out []*string
	for _, entry := range picked {
		if !strings.HasSuffix(entry.Role, "fable-validator") {
			continue
		}
		var texts []*Row
		for _, row := range entry.Rows {
			if row.Text != nil && *row.Text != "" {
				texts = append(texts, row)
			}
		}
		var order []string
		byMessage := map[string]*string{}
		for _, row := range texts {
			if !answerRe.MatchString(wordsAsQ(lstrip(*row.Text))) {
				continue
			}
			k := key(row.UsageID)
			if _, ok := byMessage[k]; !ok {
				order = append(order, k)
			}
			byMessage[k] = row.Text
		}
		if len(order) == 0 {
			if len(texts) == 0 {
				out = append(out, nil)
			} else {
				out = append(out, texts[len(texts)-1].Text)
			}
			continue
		}
		for _, k := range order {
			out = append(out, byMessage[k])
		}
	}
	return out
}

func verdicts(picked []Picked) []string {
	var out []string
	for _, text := range answers(picked) {
		out = append(out, verdict(text))
	}
	return out
}

func modes(picked []Picked) []string {
	var out []string
	for _, text := range answers(picked) {
		out = append(out, mode(text))
	}
	return out
}

// verdict is verdict: the first verdict word in the first 400 characters.
func verdict(text *string) string {
	if text == nil {
		return "no verdict"
	}
	if m := verdictRe.FindStringSubmatch(wordsAsQ(firstChars(*text, 400))); m != nil {
		return m[1]
	}
	return "no verdict"
}

// mode is mode: full or delta, from the `Mode:` line under the verdict;
// an answer without one was full.
func mode(text *string) string {
	if text == nil {
		return "full"
	}
	if m := modeRe.FindStringSubmatch(wordsAsQ(firstChars(*text, 400))); m != nil {
		return strings.ToLower(m[1])
	}
	return "full"
}

// wordsAsQ is rubyish.AsciiWords with 'q' for '_': these patterns have '_'
// in a class, and no q among their letters (nor one that folds to q), so a
// non-ASCII word character stays a word character that matches nothing
// else. The verdict and mode a match captures are ASCII.
func wordsAsQ(s string) string {
	if ascii([]byte(s)) {
		return s
	}
	var sb strings.Builder
	for _, r := range s {
		if r >= 0x80 && rubyish.IsWord(r) {
			sb.WriteByte('q')
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// ProblemLine is PROBLEM_LINE: one `- <kind>: …` line of the five kinds.
var problemLineRe = regexp.MustCompile(`\A[` + wsClass + `]*[-*][` + wsClass + `]+` + "`?" + `(tool-failed|credential|hook-denied|wait|rate-limit)` + "`?" + `:`)

var (
	harnessRe    = regexp.MustCompile(`(?im)^###?[` + wsClass + `]+Harne(?:ss|ß|ẞ) problems[` + wsClass + `]*$`) // /i folds ß to ss
	sectionEndRe = regexp.MustCompile(`(?m)^#|^<!--|^---`)
)

// problemCount is problem_count: the problem lines under "### Harness
// problems", up to the next heading, comment or rule; nil without the
// section.
func problemCount(body any) *int {
	text := toS(body)
	loc := harnessRe.FindStringIndex(text)
	if loc == nil {
		return nil
	}
	section := text[loc[1]:]
	if end := sectionEndRe.FindStringIndex(section); end != nil {
		section = section[:end[0]]
	}
	n := 0
	for _, line := range strings.SplitAfter(section, "\n") {
		if problemLineRe.MatchString(line) {
			n++
		}
	}
	return &n
}
