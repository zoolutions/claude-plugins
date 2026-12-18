package effort

import (
	"fmt"
	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"math"
	"testing"
	"time"
)

func unixText(t time.Time) string {
	return fmt.Sprintf("%d.%09d", t.Unix(), t.Nanosecond())
}

// Ruby's Time.iso8601(stamp) under TZ=Asia/Kolkata, as to_i.nsec, or
// "error" for an ArgumentError.
var kolkata = [][2]string{
	{"2020-01-01T00:00:00Z", "1577836800.000000000"},
	{"2020-01-01T00:00:00z", "1577836800.000000000"},
	{"2020-01-01t00:00:00Z", "1577836800.000000000"},
	{"2020-01-01T00:00:00", "1577817000.000000000"},
	{"2020-01-01T00:00:00+00:00", "1577836800.000000000"},
	{"2020-01-01T00:00:00+0000", "1577836800.000000000"},
	{"2020-01-01T00:00:00+00", "1577836800.000000000"},
	{"2020-01-01T00:00:00-05:00", "1577854800.000000000"},
	{"2020-01-01T00:00:00+05:30", "1577817000.000000000"},
	{"2020-01-01T00:00:00-00:30", "1577838600.000000000"},
	{"2020-01-01T00:00:00+23:59", "1577750460.000000000"},
	{"2020-01-01T00:00:00-23:59", "1577923140.000000000"},
	{"2020-01-01T00:00:00+24:00", "error"},
	{"2020-01-01T00:00:00-24:00", "error"},
	{"2020-01-01T00:00:00+99:99", "error"},
	{"2020-01-01T00:00:00.123Z", "1577836800.123000000"},
	{"2020-01-01T00:00:00.1234567890123Z", "1577836800.123456789"},
	{"2020-01-01T00:00:00.Z", "error"},
	{"2020-01-01T00:00Z", "error"},
	{"2020-01-01", "error"},
	{"2020-01-01 00:00:00Z", "error"},
	{"2020-01-01T24:00:00Z", "1577923200.000000000"},
	{"2020-01-01T24:00:01Z", "error"},
	{"2020-01-01T23:59:60Z", "1577923200.000000000"},
	{"2020-01-01T23:59:61Z", "error"},
	{"2020-01-01T25:00:00Z", "error"},
	{"2020-01-01T24:30:00+01:00", "1577921400.000000000"},
	{"2020-13-01T00:30:00+01:00", "1609457400.000000000"},
	{"2020-14-01T00:30:00+01:00", "error"},
	{"2020-00-01T00:00:00Z", "error"},
	{"2020-01-00T00:00:00Z", "error"},
	{"2020-01-32T00:00:00Z", "error"},
	{"2020-02-30T00:00:00Z", "1583020800.000000000"},
	{"2019-02-29T00:00:00Z", "1551398400.000000000"},
	{"2020-02-31T00:00:00Z", "1583107200.000000000"},
	{"2020-04-31T00:00:00Z", "1588291200.000000000"},
	{"2020-12-31T23:59:59-23:59", "1609545539.000000000"},
	{"2020-03-01T00:30:00+01:00", "1583019000.000000000"},
	{"2020-01-31T23:00:00-02:00", "1580518800.000000000"},
	{"2019-12-31T23:00:00-02:00", "1577840400.000000000"},
	{"0099-01-01T00:00:00Z", "-59042995200.000000000"},
	{"-0001-01-01T00:00:00Z", "-62198755200.000000000"},
	{"12020-01-01T00:00:00Z", "317147356800.000000000"},
	{"1969-12-31T23:59:59Z", "-1.000000000"},
	{"yesterday-ish", "error"},
	{"2020-01-01T00:00:00Zjunk", "error"},
	{"2020-01-01T00:00:00+1", "error"},
	{"2020-01-01T00:00:00+123", "error"},
	{"2020-02-30T12:00:00", "1583044200.000000000"},
	{"2020-01-01T00:00:00.5+01:00", "1577833200.500000000"},
	{"2020-01-01T00:00:00,5Z", "error"},
	{"２０２０-01-01T00:00:00Z", "error"},
	{"2020-01-01T00:00:00+05:3", "error"},
	{" \t2020-01-01T00:00:00Z\v\n", "1577836800.000000000"},
	{"\u00a02020-01-01T00:00:00Z", "error"},
}

func TestParseISO8601MatchesRuby(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Skip("no tz database:", err)
	}
	for _, tc := range kolkata {
		got := "error"
		if v, ok := ParseISO8601(tc[0], rubyish.Zone{Loc: loc}); ok {
			got = unixText(v)
		}
		if got != tc[1] {
			t.Errorf("ParseISO8601(%q) = %s, want %s", tc[0], got, tc[1])
		}
	}
}

// A zoneless stamp is local time, DST included (TZ=America/New_York).
func TestParseISO8601ZonelessIsLocal(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tz database:", err)
	}
	for _, tc := range [][2]string{
		{"2020-01-01T00:00:00", "1577854800.000000000"},
		{"2020-07-01T12:00:00", "1593619200.000000000"},
		{"2020-02-30T12:00:00", "1583082000.000000000"},
		{"2026-11-01T01:30:00", "1793514600.000000000"}, // twice: the later
		{"2026-03-08T02:30:00", "1772955000.000000000"}, // skipped: the offset before
		{"2026-11-01T01:30:00.25", "1793514600.250000000"},
	} {
		v, ok := ParseISO8601(tc[0], rubyish.Zone{Loc: loc})
		if !ok || unixText(v) != tc[1] {
			t.Errorf("ParseISO8601(%q) = %s %v, want %s", tc[0], unixText(v), ok, tc[1])
		}
	}
}

func TestParseISO8601RejectsAYearPastTenDigits(t *testing.T) {
	if _, ok := ParseISO8601("12345678901-01-01T00:00:00Z", rubyish.Zone{Loc: time.UTC}); ok {
		t.Error("an 11-digit year parsed")
	}
}

func TestHours(t *testing.T) {
	start := time.Date(2026, 12, 10, 10, 36, 0, 0, time.UTC)
	if got := Hours(start, start.Add(84*time.Minute+500*time.Millisecond)); math.Abs(got-(5040.5/3600)) > 1e-12 {
		t.Errorf("Hours = %v", got)
	}
	// time.Sub saturates at about 292 years; Ruby's Time#- does not.
	far, _ := ParseISO8601("0001-01-01T00:00:00Z", rubyish.Zone{Loc: time.UTC})
	if got := Hours(far, start); math.Abs(got-17759026.6) > 0.1 {
		t.Errorf("Hours over two millennia = %v", got)
	}
}
