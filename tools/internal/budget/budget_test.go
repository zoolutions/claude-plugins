package budget

import (
	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"math/big"
	"strings"
	"testing"
	"time"
)

// Ported from test/budget_test.rb (the logic tests); the expected lines are
// the Ruby script's.

var now = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

const (
	start14 = "2026-12-10T10:36:00Z"
	full    = "| Size | M |\n| Active time | 2–4 h |\n| Validation passes | 1–2 |\n| Review rounds | 1–2 |\n"
)

// notes builds a notes file as the Ruby test does; started "" leaves the
// stamp out, estimate "" the table.
func notes(started, estimate string) string {
	var sb strings.Builder
	if started != "" {
		sb.WriteString("Started: " + started + "\n\n")
	}
	sb.WriteString("# Implementation notes\n\n## Log\n- Deviation: none yet\n")
	if estimate != "" {
		sb.WriteString("\n## Estimate\n\n| | Estimate |\n|---|---|\n" + estimate + "\n")
	}
	return sb.String()
}

func table(rows string) string { return "## Estimate\n\n| | Estimate |\n|---|---|\n" + rows + "\n" }

func n(v int64) *big.Int { return big.NewInt(v) }

func line(in Input) (string, bool) {
	if in.Now.IsZero() {
		in.Now = now
	}
	if in.Local.Loc == nil {
		in.Local.Loc = time.UTC
	}
	return Line(in)
}

func TestLine(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   Input
		want string // "" when nothing prints
	}{
		{"the whole line", Input{Notes: notes(start14, full), Validator: n(1)},
			"Budget: 1.4 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2"},
		{"minutes under an hour", Input{Notes: notes("2026-12-10T11:36:00Z", full)},
			"Budget: 24 min of 2–4 h · validator 0 of 1–2 · review 0 of 1–2"},
		{"an unparsable estimate row is left out", Input{Notes: notes(start14, "| Active time | a while |")},
			"Budget: 1.4 h elapsed (no estimate)"},
		{"past the estimate is marked and never stops", Input{Notes: notes("2026-12-10T07:00:00Z", full), Validator: n(3)},
			"Budget: 5.0 h of 2–4 h (over) · validator 3 of 1–2 (over) · review 0 of 1–2"},
		{"no estimate prints elapsed only", Input{Notes: notes(start14, "")}, "Budget: 1.4 h elapsed (no estimate)"},
		{"the estimate falls back to the issue", Input{Notes: notes(start14, ""), Estimate: table("| Active time | 1–2 h |")},
			"Budget: 1.4 h of 1–2 h"},
		{"the notes estimate wins over the issue", Input{Notes: notes(start14, full), Estimate: table("| Active time | 8–9 h |")},
			"Budget: 1.4 h of 2–4 h · validator 0 of 1–2 · review 0 of 1–2"},
		{"rows the estimate lacks are left out",
			Input{Notes: notes(start14, "| Active time | 2–4 h |\n| Review rounds | 1–2 |"), Review: n(1)},
			"Budget: 1.4 h of 2–4 h · review 1 of 1–2"},
		{"the last row of a key wins", Input{Notes: notes(start14, "| Review rounds | 1–2 |\n| Review rounds | 5–6 |")},
			"Budget: 1.4 h elapsed · review 0 of 5–6"},
		{"a notes file with CRLF line ends",
			Input{Notes: strings.ReplaceAll(notes(start14+" (#47)", full), "\n", "\r\n"), Issue: n(47)},
			"Budget: 1.4 h of 2–4 h · validator 0 of 1–2 · review 0 of 1–2"},
		{"no start prints nothing", Input{Notes: notes("", full)}, ""},
		{"empty notes print nothing", Input{}, ""},
		{"an unparsable start prints nothing", Input{Notes: notes("yesterday-ish", full)}, ""},
		{"a start in the future prints nothing", Input{Notes: notes("2026-12-10T13:00:00Z", full)}, ""},
		{"an offset of a day prints nothing", Input{Notes: notes("2026-12-10T10:36:00+24:00", full)}, ""},
		{"the first stamp counts", Input{Notes: "Started: " + start14 + "\nStarted: 2020-01-01T00:00:00Z\n"},
			"Budget: 1.4 h elapsed (no estimate)"},
		{"a stamp further down counts", Input{Notes: "# t\n\nStarted: " + start14 + "\n"}, "Budget: 1.4 h elapsed (no estimate)"},
		{"an indented stamp does not", Input{Notes: "  Started: " + start14 + "\n"}, ""},
		{"a count past int64 prints whole",
			Input{Notes: notes(start14, "| Validation passes | 1-2 |"), Validator: bigOf("123456789012345678901234567890")},
			"Budget: 1.4 h elapsed · validator 123456789012345678901234567890 of 1-2 (over)"},
		{"a negative count", Input{Notes: notes(start14, "| Review rounds | 1-2 |"), Review: n(-3)},
			"Budget: 1.4 h elapsed · review -3 of 1-2"},
		{"elapsed exactly at the high end is not over", Input{Notes: notes("2026-12-10T10:00:00Z", "| Active time | 1–2 h |")},
			"Budget: 2.0 h of 1–2 h"},
	} {
		got, ok := line(tc.in)
		if ok != (tc.want != "") || got != tc.want {
			t.Errorf("%s: got (%q, %v), want %q", tc.name, got, ok, tc.want)
		}
	}
}

func bigOf(s string) *big.Int {
	v, _ := new(big.Int).SetString(s, 10)
	return v
}

// Every range form the estimate allows (/flow:effort → The estimate): the
// line quotes the estimate as written and compares against its bounds.
func TestEachRangeForm(t *testing.T) {
	for _, tc := range []struct {
		row, contains string
		over          bool
	}{
		{"| Active time | 2–4 h |", "of 2–4 h", false},
		{"| Active time | 1 to 3 h |", "of 1 to 3 h", false},
		{"| Active time | ~6 h |", "of ~6 h", false},
		{"| Active time | 45 min |", "of 45 min (over)", true},
		{"| Active time | 45 min–1.5 h |", "of 45 min–1.5 h", false},
		{"| Active time | 30–90 min |", "of 30–90 min", false},
		{"| Active time | 30–60 min |", "of 30–60 min (over)", true},
		{"| Active time | 2\u00a0h |", "of 2\u00a0h", false},
		{"| Active time | 4–2 h |", "1.4 h elapsed (no estimate)", false},
	} {
		got, _ := line(Input{Notes: notes(start14, tc.row)})
		if !strings.Contains(got, tc.contains) || strings.Contains(got, "(over)") != tc.over {
			t.Errorf("%s: got %q, want %q (over %v)", tc.row, got, tc.contains, tc.over)
		}
	}
	for _, tc := range []struct {
		row       string
		validator int64
		review    int64
		want      string
	}{
		{"| Validation passes | 1-2 |", 2, 0, "Budget: 1.4 h elapsed · validator 2 of 1-2"},
		{"| Validation passes | ~6 |", 7, 0, "Budget: 1.4 h elapsed · validator 7 of ~6 (over)"},
		{"| Validation passes | 1 to 3 |", 3, 0, "Budget: 1.4 h elapsed · validator 3 of 1 to 3"},
		{"| Review rounds | ~2 |", 0, 3, "Budget: 1.4 h elapsed · review 3 of ~2 (over)"},
	} {
		if got, _ := line(Input{Notes: notes(start14, tc.row), Validator: n(tc.validator), Review: n(tc.review)}); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.row, got, tc.want)
		}
	}
}

// A leftover notes file from another issue's run is not this run's clock.
func TestAStampNamingAnotherIssuePrintsNothing(t *testing.T) {
	text := notes(start14+" (#12)", full)
	for _, tc := range []struct {
		name  string
		notes string
		issue *big.Int
		print bool
	}{
		{"another issue", text, n(47), false},
		{"the same issue", text, n(12), true},
		{"the same issue with a leading zero", notes(start14+" (#012)", full), n(12), true},
		{"no issue asked", text, nil, true},
		{"no issue in the stamp", notes(start14, full), n(47), true},
		{"a bignum issue", notes(start14+" (#99999999999999999999)", full), bigOf("99999999999999999999"), true},
	} {
		got, ok := line(Input{Notes: tc.notes, Issue: tc.issue})
		if ok != tc.print || (ok && !strings.HasPrefix(got, "Budget: 1.4 h of")) {
			t.Errorf("%s: got (%q, %v)", tc.name, got, ok)
		}
	}
}

func TestAZonelessStampIsLocalTime(t *testing.T) {
	plus1 := time.FixedZone("plus1", 3600)
	got, ok := line(Input{Notes: notes("2026-12-10T11:36:00", ""), Local: rubyish.Zone{Loc: plus1}})
	if !ok || got != "Budget: 1.4 h elapsed (no estimate)" {
		t.Errorf("got (%q, %v)", got, ok)
	}
}
