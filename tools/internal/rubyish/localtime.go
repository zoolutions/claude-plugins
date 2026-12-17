package rubyish

import (
	"encoding/binary"
	"math"
	"strings"
	"time"
)

// Zone is the zone Ruby's Time.local reads a wall clock in.
type Zone struct {
	Loc *time.Location // nil is time.Local
	// Apple is Ruby on 64-bit macOS, whose localtime gives up outside a
	// 32-bit time_t (1901-12-13 to 2038-01-19); Ruby then guesses the
	// offset: the epoch's before 1916, a year's with the same calendar
	// before 2038 after it.
	Apple bool
}

// LocalZone is TZ as the C library reads it: unset is the system's zone,
// empty is UTC, else a file under /usr/share/zoneinfo (or glibc's $TZDIR;
// a leading ":" dropped; an absolute path as it is) or, failing that, a
// POSIX TZ string such as "JST-9" or "CET-1CEST,M3.5.0,M10.5.0/3"
// (on macOS only without the ":"). Anything else is UTC. A POSIX string
// without rules gets Go's default, the US rule, where the C library would
// borrow the rules of its posixrules file.
func LocalZone(c Libc) Zone {
	apple := c.Platform == "darwin"
	tz, set := c.Getenv("TZ")
	if !set {
		return Zone{Loc: time.Local, Apple: apple}
	}
	name := strings.TrimPrefix(tz, ":")
	if name == "" {
		return Zone{Loc: time.UTC, Apple: apple}
	}
	// The C library's zoneinfo: Go's LoadLocation would also look in
	// $ZONEINFO and in Go's own copy, which the system may lack.
	path := name
	if !strings.HasPrefix(name, "/") {
		dir := "/usr/share/zoneinfo"
		if d, ok := c.Getenv("TZDIR"); ok && d != "" && !apple {
			dir = d
		}
		path = dir + "/" + name
	}
	if data, err := c.ReadFile(path); err == nil {
		if loc, err := time.LoadLocationFromTZData(name, data); err == nil {
			return Zone{Loc: loc, Apple: apple}
		}
	}
	if apple && strings.HasPrefix(tz, ":") {
		return Zone{Loc: time.UTC, Apple: apple}
	}
	// The C library applies a POSIX rule from 1970 on, standard time
	// before: a TZif file whose one transition, at the epoch, hands over to
	// the rule as its footer. Go reads the footer with the same POSIX
	// grammar, and is UTC where it cannot.
	probe, err := time.LoadLocationFromTZData(name, posixTZif(name, 0))
	if err != nil {
		return Zone{Loc: time.UTC, Apple: apple}
	}
	std := 0
	for _, month := range []time.Month{time.January, time.July} {
		if at := time.Date(1970, month, 1, 0, 0, 0, 0, probe); !at.IsDST() {
			_, std = at.Zone()
			break
		}
	}
	loc, _ := time.LoadLocationFromTZData(name, posixTZif(name, std))
	return Zone{Loc: loc, Apple: apple}
}

// posixTZif is a version 2 TZif file: standard time at std seconds east of
// UTC until the epoch, then rule.
func posixTZif(rule string, std int) []byte {
	header := func(timecnt, typecnt uint32) []byte {
		b := append([]byte("TZif2"), make([]byte, 15)...)
		for _, n := range []uint32{0, 0, 0, timecnt, typecnt, 4} {
			b = binary.BigEndian.AppendUint32(b, n)
		}
		return b
	}
	data := header(0, 1)
	data = append(data, 0, 0, 0, 0, 0, 0) // v1: UTC, which Go skips
	data = append(data, "UTC\x00"...)
	data = append(data, header(1, 2)...)
	data = binary.BigEndian.AppendUint64(data, 0) // the epoch
	data = append(data, 1)                        // to type 1, whose place the rule takes
	data = binary.BigEndian.AppendUint32(data, uint32(int32(std)))
	data = append(data, 0, 0) // type 0: standard time, name at 0
	data = append(data, 0, 0, 0, 0, 0, 0)
	data = append(data, "STD\x00"...)
	return append(data, "\n"+rule+"\n"...)
}

// Unix is Time.local: the instant a wall clock (its fields read as UTC)
// names in the zone. A wall clock the clocks pass twice is the later
// instant; one they skip is read with the offset before the jump.
func (z Zone) Unix(wall time.Time) int64 {
	loc := z.Loc
	if loc == nil {
		loc = time.Local
	}
	w := wall.Unix()
	offsetAt := func(t int64) int64 {
		_, off := time.Unix(t, 0).In(loc).Zone()
		return int64(off)
	}
	if z.Apple && appleGivesUp(w, offsetAt) {
		return z.noLocaltime(w, offsetAt)
	}
	// The zone's periods within a day and more of the wall clock.
	type period struct{ start, off int64 }
	var periods []period
	for t := w - 30*3600; t <= w+30*3600; {
		at := time.Unix(t, 0).In(loc)
		_, off := at.Zone()
		periods = append(periods, period{t, int64(off)}) // t is a transition but for the first
		_, end := at.ZoneBounds()
		if end.IsZero() || !end.After(at) {
			break
		}
		t = end.Unix()
	}
	best, found := int64(0), false
	for _, p := range periods {
		if t := w - p.off; offsetAt(t) == p.off && (!found || t > best) {
			best, found = t, true
		}
	}
	if found {
		return best
	}
	for i := 1; i < len(periods); i++ {
		before, after := periods[i-1].off, periods[i].off
		if at := periods[i].start; at+before <= w && w < at+after {
			return w - before
		}
	}
	return w - offsetAt(w-offsetAt(w))
}

func inTime32(t int64) bool { return t >= math.MinInt32 && t <= math.MaxInt32 }

// appleGivesUp is whether find_time_t in Ruby's time.c fails on macOS: its
// first guess, the wall clock read as UTC, or the second, a day toward
// the answer, is out of localtime's range (a zone at UTC there needs no
// second guess).
func appleGivesUp(w int64, offsetAt func(int64) int64) bool {
	if !inTime32(w) {
		return true
	}
	switch off := offsetAt(w); {
	case off > 0:
		return !inTime32(w - 86400)
	case off < 0:
		return !inTime32(w + 86400)
	}
	return false
}

// The years before 2038 whose month starts on each weekday, Sunday first
// (time.c's compat_common_month_table and compat_leap_month_table).
var compatYears = [12][7]int{
	{2034, 2035, 2036, 2031, 2032, 2027, 2033}, {2026, 2027, 2033, 2034, 2035, 2030, 2031},
	{2026, 2032, 2033, 2034, 2035, 2030, 2036}, {2035, 2030, 2036, 2026, 2032, 2033, 2034},
	{2033, 2034, 2035, 2030, 2036, 2026, 2032}, {2036, 2026, 2032, 2033, 2034, 2035, 2030},
	{2035, 2030, 2036, 2026, 2032, 2033, 2034}, {2032, 2033, 2034, 2035, 2030, 2036, 2026},
	{2030, 2036, 2026, 2032, 2033, 2034, 2035}, {2034, 2035, 2030, 2036, 2026, 2032, 2033},
	{2026, 2032, 2033, 2034, 2035, 2030, 2036}, {2030, 2036, 2026, 2032, 2033, 2034, 2035},
}
var compatLeapFebruary = [7]int{2032, 2016, 2028, 2012, 2024, 2036, 2020}

// appleOffset is localtimew's offset at t on macOS: the zone's inside a
// 32-bit time_t, else guess_local_offset's.
func appleOffset(t int64, offsetAt func(int64) int64) int64 {
	if inTime32(t) {
		return offsetAt(t)
	}
	utc := time.Unix(t, 0).UTC()
	if utc.Year() < 1916 {
		return offsetAt(0)
	}
	y := ((utc.Year() % 400) + 400) % 400
	mon := int(utc.Month())
	a := (14 - mon) / 12
	yy, m := y+4800-a, mon+12*a-3
	wday := (1 + (153*m+2)/5 + 365*yy + yy/4 - yy/100 + yy/400 + 2) % 7
	year := compatYears[mon-1][wday]
	if mon == 2 && (y%4 == 0 && y%100 != 0 || y%400 == 0) {
		year = compatLeapFebruary[wday]
	}
	return offsetAt(time.Date(year, utc.Month(), utc.Day(), utc.Hour(), utc.Minute(), utc.Second(), 0, time.UTC).Unix())
}

// noLocaltime is the no_localtime branch of timelocalw in Ruby's time.c:
// a day's window around the wall clock read as UTC, each end moved by how
// far its local wall clock is off; of two different answers it keeps the
// one whose clock reads right, and of two that both do the one with the
// larger offset.
func (z Zone) noLocaltime(w int64, offsetAt func(int64) int64) int64 {
	wallAt := func(t int64) int64 { return t + appleOffset(t, offsetAt) }
	sign := func(d int64) int {
		switch {
		case d < 0:
			return -1
		case d > 0:
			return 1
		}
		return 0
	}
	t1 := w
	n := sign(w - wallAt(t1))
	if n == 0 {
		t1 -= 12 * 3600
		n = 1
	}
	var t2 int64
	if n < 0 {
		t2 = t1
		t1 -= 24 * 3600
	} else {
		t2 = t1 + 24*3600
	}
	t1 += w - wallAt(t1)
	t2 += w - wallAt(t2)
	if t1 == t2 {
		return t1
	}
	sameClock := func(t int64) bool { return ((wallAt(t)-w)%86400+86400)%86400 == 0 }
	if !sameClock(t1) {
		return t2
	}
	if !sameClock(t2) {
		return t1
	}
	if appleOffset(t1, offsetAt) < appleOffset(t2, offsetAt) {
		return t2
	}
	return t1
}
