package effort

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// The estimate table's row keys (effort.rb's ESTIMATE_ROWS values).
const (
	Size             = "size"
	ActiveHours      = "active_hours"
	ValidationPasses = "validation_passes"
	ReviewRounds     = "review_rounds"
	Files            = "files"
)

var rowKeys = map[string]string{
	"size": Size, "active time": ActiveHours, "validation passes": ValidationPasses,
	"review rounds": ReviewRounds, "files": Files,
}

// Cell is one row of the table: its key and the cell as written.
type Cell struct{ Key, Written string }

// Range is a parsed cell: [low, high], in hours for ActiveHours.
type Range struct{ Low, High float64 }

// Estimate is parse_estimate's hash: the size, and the range of every other
// row that parses; Order is its keys in the order Ruby's Hash keeps them
// (where each was first set).
type Estimate struct {
	Size   string
	Ranges map[string]Range
	Order  []string
}

func (e *Estimate) note(key string) {
	for _, k := range e.Order {
		if k == key {
			return
		}
	}
	e.Order = append(e.Order, key)
}

var (
	headingRe = regexp.MustCompile(`(?mi)^##` + rubyish.Ws + `+E(?:st|\x{FB05}|\x{FB06})imate` + rubyish.Ws + `*$`)
	sectionRe = regexp.MustCompile(`(?m)^##` + rubyish.Ws)
	labelDrop = strings.NewReplacer("*", "", "_", "", "`", "")
)

// EstimateCells is estimate_cells: the rows of the last "## Estimate" table
// whose label is one of the fixed row labels, in order, as written.
func EstimateCells(markdown string) []Cell {
	parts := rubyish.Split(headingRe, rubyish.Scrub([]byte(markdown)))
	if len(parts) < 2 {
		return nil
	}
	last := parts[len(parts)-1]
	if loc := sectionRe.FindStringIndex(last); loc != nil {
		last = last[:loc[0]]
	}
	var cells []Cell
	for _, line := range strings.SplitAfter(last, "\n") {
		s := rubyish.Strip(line)
		s = strings.TrimPrefix(s, "|")
		s = strings.TrimSuffix(s, "|")
		fields := rubyish.SplitString(s, "|")
		if len(fields) < 2 {
			continue
		}
		label := labelDrop.Replace(rubyish.Downcase(rubyish.Strip(fields[0])))
		if key, ok := rowKeys[label]; ok {
			cells = append(cells, Cell{key, rubyish.Strip(fields[1])})
		}
	}
	return cells
}

var sizeRe = regexp.MustCompile(`\b(XS|S|M|L|XL)\b`)

// ParseEstimate is parse_estimate: the last table's rows that parse, last
// row per key winning; false when none does.
func ParseEstimate(markdown string) (Estimate, bool) {
	est := Estimate{Ranges: map[string]Range{}}
	found := false
	for _, c := range EstimateCells(markdown) {
		if c.Key == Size {
			if m := sizeRe.FindStringSubmatch(rubyish.AsciiWords(c.Written)); m != nil {
				est.Size, found = m[1], true
				est.note(Size)
			}
			continue
		}
		if r, ok := RangeOf(c.Written, c.Key == ActiveHours); ok {
			est.Ranges[c.Key], found = r, true
			est.note(c.Key)
		}
	}
	return est, found
}

const (
	hourUnit  = `hours?|hrs?|h`
	rangeUnit = `minutes?|mins?|` + hourUnit
	number    = `(\d+(?:\.\d+)?)`
	unitOpt   = `(?:` + rubyish.Space + `*(` + rangeUnit + `)\b)?`
)

// The patterns run on AsciiWords(text), so \b is Ruby's Unicode-aware one.
var (
	rangeRe = regexp.MustCompile(`(?i)~?` + rubyish.Space + `*` + number + unitOpt +
		`(?:` + rubyish.Space + `*(?:–|—|-|to)` + rubyish.Space + `*~?` + rubyish.Space + `*` + number + unitOpt + `)?`)
	minRe  = regexp.MustCompile(`(?i)\bmin`)
	hourRe = regexp.MustCompile(`(?i)\b(?:` + hourUnit + `)\b`)
)

// RangeOf is range_of: "2–4 h", "1 to 3", "6-10", "~2", "45 min",
// "45 min–1.5 h" as a Range. With hours each bound is read in its own unit;
// a bound without one takes the other's, and when neither has one the cell
// is minutes if it says min and names no hour unit. A range whose low end is
// above its high end is no estimate.
func RangeOf(text string, hours bool) (Range, bool) {
	// Every pattern here is /i, where a long s (ſ) is an s; AsciiWords
	// would hide it from Go's own folding.
	text = rubyish.AsciiWords(strings.ReplaceAll(text, "ſ", "s"))
	m := rangeRe.FindStringSubmatch(text)
	if m == nil {
		return Range{}, false
	}
	low, lowUnit, high, highUnit := m[1], m[2], m[3], m[4]
	if high == "" {
		high = low
	}
	if lowUnit == "" {
		lowUnit = highUnit
	}
	if lowUnit == "" && minRe.MatchString(text) && !hourRe.MatchString(text) {
		lowUnit = "min"
	}
	if highUnit == "" {
		highUnit = lowUnit
	}
	bound := func(digits, unit string) float64 {
		v, _ := strconv.ParseFloat(digits, 64) // past float64 it is ±Inf, as String#to_f
		if hours && unit != "" && unit[0]|0x20 == 'm' {
			v /= 60
		}
		return v
	}
	r := Range{bound(low, lowUnit), bound(high, highUnit)}
	if r.Low > r.High {
		return Range{}, false
	}
	return r, true
}

// HoursText is hours_text: "24 min" under an hour, else "1.4 h". Float#round
// rounds half away from zero, as math.Round; format("%.1f") is
// rubyish.FormatFixed, whose ties differ from Go's %.1f.
func HoursText(hours float64) string {
	if hours < 1 {
		return fmt.Sprintf("%d min", int64(math.Round(hours*60)))
	}
	return rubyish.FormatFixed(hours, 1) + " h"
}
