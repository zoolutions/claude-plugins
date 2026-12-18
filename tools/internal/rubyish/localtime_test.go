package rubyish

import (
	"errors"
	"os"
	"strconv"
	"testing"
	"time"
)

func zoneFor(t *testing.T, tz, platform string) Zone {
	t.Helper()
	getenv := func(key string) (string, bool) {
		if key == "TZ" {
			return tz, true
		}
		return "", false
	}
	return LocalZone(Libc{Getenv: getenv, Platform: platform, ReadFile: os.ReadFile})
}

func wallClock(t *testing.T, stamp string) time.Time {
	t.Helper()
	w, err := time.Parse("2006-01-02T15:04:05", stamp)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestZoneUnixMatchesRuby(t *testing.T) {
	if _, err := time.LoadLocation("America/New_York"); err != nil {
		t.Skip("no tz database:", err)
	}
	for _, tc := range rubyLocal {
		for _, platform := range []string{"linux", "darwin"} {
			got := zoneFor(t, tc[0], platform).Unix(wallClock(t, tc[1]))
			if strconv.FormatInt(got, 10) != tc[2] {
				t.Errorf("%s TZ=%q %s: got %d, want %s", platform, tc[0], tc[1], got, tc[2])
			}
		}
	}
}

func TestZoneUnixBefore1901OnMacOS(t *testing.T) {
	if _, err := time.LoadLocation("America/New_York"); err != nil {
		t.Skip("no tz database:", err)
	}
	for _, tc := range rubyLocalApple {
		for platform, want := range map[string]string{"darwin": tc[2], "linux": tc[3]} {
			got := zoneFor(t, tc[0], platform).Unix(wallClock(t, tc[1]))
			if strconv.FormatInt(got, 10) != want {
				t.Errorf("%s TZ=%q %s: got %d, want %s", platform, tc[0], tc[1], got, want)
			}
		}
	}
}

func TestLocalZone(t *testing.T) {
	unset := LocalZone(Libc{Getenv: func(string) (string, bool) { return "", false }, Platform: "linux"})
	if unset.Loc != time.Local || unset.Apple {
		t.Errorf("TZ unset: %v", unset)
	}
	if z := zoneFor(t, ":JST-9", "darwin"); z.Loc != time.UTC || !z.Apple {
		t.Errorf("TZ=:JST-9 on macOS is UTC: %v", z.Loc)
	}
	if z := zoneFor(t, ":JST-9", "linux"); z.Unix(wallClock(t, "2026-01-01T09:00:00")) != 1767225600 {
		t.Errorf("TZ=:JST-9 on Linux is JST-9")
	}
	// glibc reads $TZDIR; a zone missing there is no zone, whatever Go has.
	tzdir := Libc{Platform: "linux", ReadFile: os.ReadFile, Getenv: func(key string) (string, bool) {
		return map[string]string{"TZ": "Asia/Tokyo", "TZDIR": t.TempDir()}[key], true
	}}
	if z := LocalZone(tzdir); z.Unix(wallClock(t, "2026-01-01T09:00:00")) != 1767225600+9*3600 {
		t.Errorf("TZ=Asia/Tokyo with an empty TZDIR is UTC")
	}
	if _, err := os.Stat("/usr/share/zoneinfo/Asia/Tokyo"); err == nil {
		if z := zoneFor(t, "/usr/share/zoneinfo/Asia/Tokyo", "linux"); z.Unix(wallClock(t, "2026-01-01T09:00:00")) != 1767225600 {
			t.Errorf("TZ=/usr/share/zoneinfo/Asia/Tokyo")
		}
	}
	noFile := Libc{Getenv: func(string) (string, bool) { return "/nonexistent/zone", true }, Platform: "linux",
		ReadFile: func(string) ([]byte, error) { return nil, errors.New("missing") }}
	if z := LocalZone(noFile); z.Unix(wallClock(t, "2026-01-01T00:00:00")) != 1767225600 {
		t.Errorf("a missing zone file is UTC")
	}
}

// A POSIX TZ string, read as each C library reads it: macOS takes names
// of any length and no signed rule time, and keeps standard time until
// the rule's first change after the epoch; glibc wants names of three or
// more and, before 1970, the rule's state at the start of 1970.
func TestZoneUnixUnderPOSIXStrings(t *testing.T) {
	for _, tc := range rubyPOSIX {
		z := LocalZone(Libc{
			Getenv:   func(k string) (string, bool) { return tc.zone, k == "TZ" },
			Platform: tc.platform,
			ReadFile: func(string) ([]byte, error) { return nil, errors.New("no file") },
		})
		if got := z.Unix(wallClock(t, tc.stamp)); got != tc.unix {
			t.Errorf("%s TZ=%s %s: %d, Ruby %d (%+.1f h)", tc.platform, tc.zone, tc.stamp, got, tc.unix, float64(got-tc.unix)/3600)
		}
	}
}
