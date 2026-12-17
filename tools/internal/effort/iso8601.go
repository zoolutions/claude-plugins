package effort

import (
	"regexp"
	"strconv"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

var iso8601Re = regexp.MustCompile(`(?i)\A` + rubyish.Ws + `*(-?\d+)-(\d\d)-(\d\d)T(\d\d):(\d\d):(\d\d)(\.\d+)?(Z|[+-]\d\d(?::?\d\d)?)?` + rubyish.Ws + `*\z`)

func divmod(a, b int) (q, r int) {
	q, r = a/b, a%b
	if r != 0 && (r < 0) != (b < 0) {
		q--
		r += b
	}
	return
}

func monthDays(y, m int) (int, bool) {
	days := [...]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	if (y%4 == 0 && y%100 != 0) || y%400 == 0 {
		days[1] = 29
	}
	i := m - 1
	if i < 0 {
		i += 12 // Ruby indexes from the end
	}
	if i < 0 || i >= 12 {
		return 0, false
	}
	return days[i], true
}

// applyOffset is Time.apply_offset of Ruby's time.rb, step for step.
func applyOffset(year, mon, day, hour, min, sec, off int) (int, int, int, int, int, int) {
	var o int
	switch {
	case off < 0:
		off = -off
		off, o = divmod(off, 60)
		if o != 0 {
			sec += o
			o, sec = divmod(sec, 60)
			off += o
		}
		off, o = divmod(off, 60)
		if o != 0 {
			min += o
			o, min = divmod(min, 60)
			off += o
		}
		off, o = divmod(off, 24)
		if o != 0 {
			hour += o
			o, hour = divmod(hour, 24)
			off += o
		}
		if off != 0 {
			day += off
			if days, ok := monthDays(year, mon); ok && days < day {
				mon++
				if mon > 12 {
					mon = 1
					year++
				}
				day = 1
			}
		}
	case off > 0:
		off, o = divmod(off, 60)
		if o != 0 {
			sec -= o
			o, sec = divmod(sec, 60)
			off -= o
		}
		off, o = divmod(off, 60)
		if o != 0 {
			min -= o
			o, min = divmod(min, 60)
			off -= o
		}
		off, o = divmod(off, 24)
		if o != 0 {
			hour -= o
			o, hour = divmod(hour, 24)
			off -= o
		}
		if off != 0 {
			day -= off
			if day < 1 {
				mon--
				if mon < 1 {
					year--
					mon = 12
				}
				day, _ = monthDays(year, mon) // nil in Ruby (so day 1) when mon is out of range; mon then fails anyway
			}
		}
	}
	return year, mon, day, hour, min, sec
}

func zoneOffset(zone string) int {
	if zone == "Z" || zone == "z" {
		return 0
	}
	sign := 1
	if zone[0] == '-' {
		sign = -1
	}
	hh, _ := strconv.Atoi(zone[1:3])
	mm := 0
	if len(zone) > 3 {
		mm, _ = strconv.Atoi(zone[len(zone)-2:])
	}
	return sign * (hh*60 + mm) * 60
}

// ParseISO8601 is Time.iso8601 of Ruby's time.rb: strict xmlschema, spaces
// around it allowed, a stamp without a zone is Time.local in local (see
// rubyish.Zone), out-of-range
// fields are an error, but a day past the month's end rolls over (Feb 30 is
// Mar 1) and an offset is applied field by field as time.rb does. An offset
// of a day or more is an error, as Ruby's localtime(offset) raises. A year
// past ten characters is refused: Ruby would make a bignum year of it.
func ParseISO8601(s string, local rubyish.Zone) (time.Time, bool) {
	m := iso8601Re.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	if len(m[1]) > 10 {
		return time.Time{}, false
	}
	year, _ := strconv.Atoi(m[1])
	mon, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])
	hour, _ := strconv.Atoi(m[4])
	min, _ := strconv.Atoi(m[5])
	sec, _ := strconv.Atoi(m[6])
	nsec := 0
	if m[7] != "" {
		frac := m[7][1:]
		if len(frac) > 9 {
			frac = frac[:9]
		}
		for len(frac) < 9 {
			frac += "0"
		}
		nsec, _ = strconv.Atoi(frac)
	}
	if m[8] != "" {
		off := zoneOffset(m[8])
		if off >= 86400 || off <= -86400 {
			return time.Time{}, false
		}
		year, mon, day, hour, min, sec = applyOffset(year, mon, day, hour, min, sec, off)
	}
	if mon < 1 || mon > 12 || day < 1 || day > 31 || hour < 0 || hour > 24 ||
		min < 0 || min > 59 || sec < 0 || sec > 60 || (hour == 24 && (min > 0 || sec > 0)) {
		return time.Time{}, false
	}
	wall := time.Date(year, time.Month(mon), day, hour, min, sec, nsec, time.UTC)
	if m[8] != "" {
		return wall, true
	}
	return time.Unix(local.Unix(wall), int64(nsec)), true
}

// Hours is the hours from start to now, from Unix seconds: time.Sub
// saturates at about 292 years, Ruby's Time#- does not.
func Hours(start, now time.Time) float64 {
	sec := now.Unix() - start.Unix()
	ns := now.Nanosecond() - start.Nanosecond()
	return (float64(sec) + float64(ns)/1e9) / 3600.0
}
