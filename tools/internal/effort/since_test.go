package effort

import (
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// Time.parse's answers (Ruby 3.4) for the forms --since and --until read.
func TestParseTimeArgIsTimeParse(t *testing.T) {
	stockholm, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		t.Skip("no zoneinfo:", err)
	}
	zones := map[string]rubyish.Zone{"UTC": {Loc: time.UTC}, "Europe/Stockholm": {Loc: stockholm}}
	for _, c := range []struct {
		tz, in string
		unix   int64
		nsec   int
	}{
		{"UTC", "2026-10-18", 1792281600, 0}, {"UTC", "2026-10-18 10:00", 1792317600, 0},
		{"UTC", "2026-03-29T02:30", 1774751400, 0}, {"UTC", "2026-10-18T10:00:00.5+02", 1792310400, 500000000},
		{"UTC", "2026-10-18T10:00+0200", 1792310400, 0}, {"UTC", "2026-10-18 10:00-02:30", 1792326600, 0},
		{"UTC", "2026-02-30 23:59:60", 1772496000, 0}, {"UTC", " 2026-10-18T24:00Z ", 1792368000, 0},
		{"Europe/Stockholm", "2026-10-18", 1792274400, 0}, {"Europe/Stockholm", "2026-10-18 10:00", 1792310400, 0},
		{"Europe/Stockholm", "2026-03-29T02:30", 1774747800, 0},
		{"Europe/Stockholm", "2026-10-18T10:00:00.5+02", 1792310400, 500000000},
		{"Europe/Stockholm", "2026-02-30 23:59:60", 1772492400, 0},
		{"Europe/Stockholm", " 2026-10-18T24:00Z ", 1792368000, 0},
	} {
		got, ok := ParseTimeArg(c.in, zones[c.tz])
		if !ok || got.Unix() != c.unix || got.Nanosecond() != c.nsec {
			t.Errorf("TZ=%s %q = %v %v, want %d.%09d", c.tz, c.in, got, ok, c.unix, c.nsec)
		}
	}
}

// What Time.parse guesses at (today's date, a month name, a word) the port
// refuses: exit 1, as on a value Ruby cannot read.
func TestParseTimeArgRefusesGuesses(t *testing.T) {
	for _, in := range []string{"10:00", "Oct 18", "yesterday", "2026-13-45", "2026-10-18 25:00", "20261018", ""} {
		if got, ok := ParseTimeArg(in, rubyish.Zone{Loc: time.UTC}); ok {
			t.Errorf("%q read as %v", in, got)
		}
	}
}
