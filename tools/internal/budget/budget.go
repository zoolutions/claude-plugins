// Package budget is skills/follow-through/budget.rb in Go: what a /flow:lfg
// run has spent against its estimate, as one line.
//
//	Budget: 1.4 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2
//
// stdout, the exit code and gh's arguments match the script on every input
// the parity job (tools/parity/budget) tries. Where they cannot:
//
//   - stderr wording: Ruby's DidYouMean hint after an invalid option ("Did
//     you mean?  notes") is not reproduced, and a warned error names Go's
//     error, not Ruby's class.
//   - --version=NAME, where NAME is a constant the Ruby process has loaded
//     (JSON, Time, Kernel, …): Ruby prints "budget.rb: NAME version V" (or
//     "version unknown") on stdout and exits 0. Go has no Ruby constants and
//     always says "no version found in package NAME" on stderr, exit 1, as
//     Ruby does for any other NAME.
//   - A zoneless stamp under a rule-less, malformed or degenerate POSIX TZ
//     string. The port reads other strings as each C library does (see
//     rubyish.LocalZone); beyond them glibc and macOS each have their own
//     grammar and quirks, which it does not chase. For example: a string
//     without rules ("XYZ5ABC", or "EST5EDT" without tzdata-legacy), where
//     the C library borrows its posixrules file and the port applies the
//     US rule; half a rule or a trailing comma ("EST5EDT,M3.2.0"); rules
//     without a DST name ("EST5,M3.2.0,M11.1.0"); DST all year or both
//     changes on one date, before 1970-01-02; an offset of more than 24
//     hours, where Ruby's own guesses go astray before 1902 (and at 167
//     hours macOS's Ruby does not start); and a string glibc rejects
//     ("ABC1:", "ABC1A,M3.2.0,M11.1.0"), which glibc still reads near the
//     epoch.
package budget

import (
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/effort"
	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// startRe is START: ^ and $ are line anchors, \S is not [ \t\n\v\f\r].
var startRe = regexp.MustCompile(`(?m)^Started:[ \t]*([^ \t\n\v\f\r]+)(?:[ \t]+\(#(\d+)\))?[ \t\r]*$`)

// part is a row the line reports and the word it uses (PARTS).
type part struct{ key, word string }

var parts = []part{{effort.ActiveHours, ""}, {effort.ValidationPasses, "validator"}, {effort.ReviewRounds, "review"}}

// Row is an estimate row: the cell as written and its bounds.
type Row struct {
	Written string
	effort.Range
}

// StartedAt is the start stamp's time; false when there is none, it does
// not parse, or it names another issue than issue (nil asks for none).
func StartedAt(notes string, issue *big.Int, local rubyish.Zone) (time.Time, bool) {
	m := startRe.FindStringSubmatch(notes)
	if m == nil {
		return time.Time{}, false
	}
	if issue != nil && m[2] != "" {
		named, _ := new(big.Int).SetString(m[2], 10)
		if named.Cmp(issue) != 0 {
			return time.Time{}, false
		}
	}
	return effort.ParseISO8601(m[1], local)
}

// Estimate is the rows of text's estimate table the line reports, the last
// row of a key winning.
func Estimate(text string) map[string]Row {
	found := map[string]Row{}
	for _, c := range effort.EstimateCells(text) {
		if c.Key != effort.ActiveHours && c.Key != effort.ValidationPasses && c.Key != effort.ReviewRounds {
			continue
		}
		if r, ok := effort.RangeOf(c.Written, c.Key == effort.ActiveHours); ok {
			found[c.Key] = Row{c.Written, r}
		}
	}
	return found
}

// Input is what Line reads. A nil count is 0; a zero Local is time.Local.
type Input struct {
	Notes, Estimate   string // the notes file, and the fallback estimate text
	Validator, Review *big.Int
	Issue             *big.Int // the --issue the stamp must name, if it names one
	Now               time.Time
	Local             rubyish.Zone // a zoneless stamp's zone
}

// Line is the budget line; false when there is no usable start.
func Line(in Input) (string, bool) {
	start, ok := StartedAt(in.Notes, in.Issue, in.Local)
	if !ok || start.After(in.Now) {
		return "", false
	}
	hours := effort.Hours(start, in.Now)
	spent := effort.HoursText(hours)
	rows := Estimate(in.Notes)
	if len(rows) == 0 {
		rows = Estimate(in.Estimate)
	}
	if len(rows) == 0 {
		return "Budget: " + spent + " elapsed (no estimate)", true
	}
	counts := map[string]*big.Int{effort.ValidationPasses: in.Validator, effort.ReviewRounds: in.Review}
	var out []string
	for _, p := range parts {
		row, ok := rows[p.key]
		if !ok {
			if p.key == effort.ActiveHours {
				out = append(out, spent+" elapsed")
			}
			continue
		}
		shown, over := spent, hours > row.High
		if p.key != effort.ActiveHours {
			count := counts[p.key]
			if count == nil {
				count = new(big.Int)
			}
			// Integer > Float compares exactly in Ruby, bignums included.
			shown, over = count.String(), new(big.Float).SetInt(count).Cmp(big.NewFloat(row.High)) > 0
		}
		text := shown + " of " + row.Written
		if p.word != "" {
			text = p.word + " " + text
		}
		if over {
			text += " (over)"
		}
		out = append(out, text)
	}
	return "Budget: " + strings.Join(out, " · "), true
}
