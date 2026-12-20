package effort

import (
	"math"
	"sort"
	"time"
)

// IdleGap is IDLE_SECONDS: a longer gap between two transcript entries is
// waiting (CI, a review bot, a person), not work.
const IdleGap = 600 * time.Second

// TokenLine is one line of token_lines: a role and model's calls and
// tokens, and the transcripts they came from.
type TokenLine struct {
	Role                                string
	Model                               any
	Calls, Input, CacheWrite, CacheRead int64
	Output                              int64
	files                               map[string]bool
}

// Transcripts is the number of transcripts the line counts.
func (l *TokenLine) Transcripts() int { return len(l.files) }

// TokenLines is token_lines: one line per role and model, in the order
// Ruby's Hash first saw them. An agent's transcript streams, so a message's
// earlier lines hold the usage so far: the last line of a message counts.
func TokenLines(picked []Picked) []*TokenLine {
	type last struct {
		entry *Picked
		row   *Row
	}
	var order []string
	lasts := map[string]last{}
	for i := range picked {
		entry := &picked[i]
		for _, row := range entry.Rows {
			if row.Usage == nil || toS(row.Model) == "" || isString(row.Model, "<synthetic>") {
				continue
			}
			k := key(row.UsageID)
			if _, ok := lasts[k]; !ok {
				order = append(order, k)
			}
			lasts[k] = last{entry, row}
		}
	}
	var lines []*TokenLine
	byKey := map[string]*TokenLine{}
	line := func(role string, model any) *TokenLine {
		k := key(role) + key(model)
		if l, ok := byKey[k]; ok {
			return l
		}
		l := &TokenLine{Role: role, Model: model, files: map[string]bool{}}
		byKey[k] = l
		lines = append(lines, l)
		return l
	}
	for _, k := range order {
		entry, row := lasts[k].entry, lasts[k].row
		add(line(entry.Role, row.Model), *row.Usage, entry.Transcript.Path)
		for _, adv := range row.Advisor {
			add(line("advisor:"+entry.Role, adv.Model), adv.Tokens, "")
		}
	}
	return lines
}

func add(l *TokenLine, usage Tokens, file string) {
	l.Calls++
	l.Input += usage.Input + usage.CacheWrite + usage.CacheRead
	l.CacheWrite += usage.CacheWrite
	l.CacheRead += usage.CacheRead
	l.Output += usage.Output
	if file != "" {
		l.files[file] = true
	}
}

type span struct{ a, b time.Time }

// ActiveSeconds is active_seconds: per transcript, the gaps between entries
// that are neither too long nor a wait; then their union, so an agent
// working while the session waits counts, and two agents at once count
// once. before, when set, cuts every span there.
func ActiveSeconds(rowLists [][]*Row, before *time.Time) time.Duration {
	var total time.Duration
	for _, s := range activeSpans(rowLists, before) {
		total += s.b.Sub(s.a)
	}
	return total
}

// activeSecondsFloat is the Float active_seconds returns: each span's
// seconds as Time#- gives them (nanoseconds / 1e9, one rounding), summed as
// Array#sum sums Floats (Kahan-Babuska compensated).
func activeSecondsFloat(rowLists [][]*Row, before *time.Time) float64 {
	f, c := 0.0, 0.0
	for _, s := range activeSpans(rowLists, before) {
		x := seconds(s.a, s.b)
		t := f + x
		if math.Abs(f) >= math.Abs(x) {
			c += (f - t) + x
		} else {
			c += (x - t) + f
		}
		f = t
	}
	return f + c
}

// seconds is b - a as Ruby's Time#- gives it: the nanoseconds between them
// as a Float, divided by 1e9.
func seconds(a, b time.Time) float64 {
	if d := b.Sub(a); d != math.MaxInt64 && d != math.MinInt64 {
		return float64(d) / 1e9
	}
	return Hours(a, b) * 3600 // past ±292 years, where Sub saturates
}

func activeSpans(rowLists [][]*Row, before *time.Time) []span {
	var spans []span
	for _, rows := range rowLists {
		spans = append(spans, busySpans(rows)...)
	}
	if before != nil {
		cut := spans[:0:0]
		for _, s := range spans {
			if s.b.After(*before) {
				s.b = *before
			}
			if s.b.After(s.a) {
				cut = append(cut, s)
			}
		}
		spans = cut
	}
	sort.SliceStable(spans, func(i, j int) bool {
		if !spans[i].a.Equal(spans[j].a) {
			return spans[i].a.Before(spans[j].a)
		}
		return spans[i].b.Before(spans[j].b)
	})
	var merged []span
	for _, s := range spans {
		if n := len(merged); n > 0 && !s.a.After(merged[n-1].b) {
			if s.b.After(merged[n-1].b) {
				merged[n-1].b = s.b
			}
			continue
		}
		merged = append(merged, s)
	}
	return merged
}

// busySpans is busy_spans: rows in file order; a message's content blocks
// are lines of their own, and one waiting call makes the whole message
// wait, from its first line.
func busySpans(rows []*Row) []span {
	waiting := map[string]bool{}
	for _, row := range rows {
		if row.Waits && truthy(row.UsageID) {
			waiting[key(row.UsageID)] = true
		}
	}
	var spans []span
	wait := false
	for i := 0; i+1 < len(rows); i++ {
		a, b := rows[i], rows[i+1]
		if a.Assistant {
			wait = a.Waits || waiting[key(a.UsageID)]
		}
		gap := b.Time.Sub(a.Time)
		if !wait && gap >= 0 && gap <= IdleGap {
			spans = append(spans, span{a.Time, b.Time})
		}
	}
	return spans
}

// compactions counts the rows that are a context compaction's summary.
func compactions(picked []Picked) int {
	n := 0
	for _, entry := range picked {
		for _, row := range entry.Rows {
			if row.Compact {
				n++
			}
		}
	}
	return n
}
