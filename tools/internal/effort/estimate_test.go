package effort

import (
	"math"
	"reflect"
	"testing"
)

// Ported from test/effort_test.rb (test_parses_the_last_estimate_table,
// test_reads_minutes_and_finds_nothing_without_a_table,
// test_parses_a_mixed_unit_row_and_drops_an_inverted_one,
// test_reads_each_bound_of_a_time_range_in_its_own_unit,
// test_a_unit_set_apart_from_its_number_still_reads_minutes,
// test_counts_and_files_take_no_unit, test_an_inverted_range_is_no_estimate);
// every expected value is Ruby's answer.

func TestParseEstimateReadsTheLastTable(t *testing.T) {
	text := "## Estimate\n\n| | Estimate |\n|---|---|\n| Size | L |\n\n## Estimate\n\n| | Estimate |\n|---|---|\n" +
		"| **Size** | M — two subsystems |\n| Active time | 2–4 h |\n| Validation passes | ~2 |\n| Review rounds | 1 to 3 |\n" +
		"| Files | 6-10 |\n| Would grow if | the dashboard path is in scope |\n\n## Out of scope\n"
	got, ok := ParseEstimate(text)
	want := Estimate{Size: "M", Ranges: map[string]Range{
		ActiveHours: {2, 4}, ValidationPasses: {2, 2}, ReviewRounds: {1, 3}, Files: {6, 10},
	}, Order: []string{Size, ActiveHours, ValidationPasses, ReviewRounds, Files}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("ParseEstimate = %+v %v", got, ok)
	}
}

func TestParseEstimateReadsMinutesAndFindsNothingWithoutATable(t *testing.T) {
	got, ok := ParseEstimate("## Estimate\n| Active time | 45 min |\n")
	if !ok || got.Ranges[ActiveHours] != (Range{0.75, 0.75}) {
		t.Errorf("45 min = %+v %v", got, ok)
	}
	if _, ok := ParseEstimate("## Summary\nNo estimate here."); ok {
		t.Error("a text without a table has an estimate")
	}
}

func TestParseEstimateMixedUnitsAndAnInvertedRow(t *testing.T) {
	got, _ := ParseEstimate("## Estimate\n| Active time | 45 min–1.5 h |\n| Files | 5–8 |\n")
	if !reflect.DeepEqual(got.Ranges, map[string]Range{ActiveHours: {0.75, 1.5}, Files: {5, 8}}) {
		t.Errorf("mixed = %+v", got)
	}
	got, _ = ParseEstimate("## Estimate\n| Active time | 2 h–30 min |\n| Validation passes | 1–2 |\n")
	if !reflect.DeepEqual(got.Ranges, map[string]Range{ValidationPasses: {1, 2}}) {
		t.Errorf("inverted = %+v", got)
	}
}

func TestParseEstimateSize(t *testing.T) {
	for cell, want := range map[string]string{"M": "M", "XL — big": "XL", "Mé": "", "huge": "", "S–L": "S"} {
		got, ok := ParseEstimate("## Estimate\n| Size | " + cell + " |\n")
		if got.Size != want || ok != (want != "") {
			t.Errorf("Size %q = %q %v, want %q", cell, got.Size, ok, want)
		}
	}
}

func TestEstimateCells(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       []Cell
	}{
		{"no heading", "| Active time | 2 h |", nil},
		{"heading at the end", "x\n## Estimate", nil},
		{"labels", "## Estimate\n| **Active time** | 1 h |\n| `Files` | 2 |\n| _Size_ | M |\n| ACTIVE TIME | 3 h |\n",
			[]Cell{{ActiveHours, "1 h"}, {Files, "2"}, {Size, "M"}, {ActiveHours, "3 h"}}},
		{"a dotted capital I is no i", "## Estimate\n| Fİles | 2 |\n", nil},
		{"a long s", "## Eſtimate\n| Size | M |\n", []Cell{{Size, "M"}}},
		{"the st ligature", "## E\ufb06IMATE\n| Size | M |\n", []Cell{{Size, "M"}}},
		{"the long-s-t ligature", "## E\ufb05imate\n| Size | M |\n", []Cell{{Size, "M"}}},
		{"a dotless i", "## Est\u0131mate\n| Size | M |\n", nil},
		{"a Kelvin sign is no E", "## Estimat\u212a\n| Size | M |\n", nil},
		{"the next section ends it", "## Estimate\n| Files | 2 |\n## Later\n| Size | M |\n", []Cell{{Files, "2"}}},
		{"the last heading wins", "## Estimate\n| Files | 2 |\n##  estimate \n| Size | M |\n", []Cell{{Size, "M"}}},
		{"a vertical tab is \\s", "## Estimate\n|\vFiles\v|\v2\v|\n", []Cell{{Files, "2"}}},
		{"no outer pipes, CRLF", "## Estimate\r\nFiles | 2\r\n", []Cell{{Files, "2"}}},
		{"label only", "## Estimate\n| Files |\n| Size ||\n", nil},
		{"an empty cell", "## Estimate\n| Files |  | 2 |\n", []Cell{{Files, ""}}},
		{"NUL is stripped", "## Estimate\n| Files | 2\x00 |\n", []Cell{{Files, "2"}}},
		{"invalid UTF-8 is scrubbed", "## Estimate\n| Files | 2 \xff |\n", []Cell{{Files, "2 \uFFFD"}}},
		{"### is no heading", "### Estimate\n| Files | 2 |\n", nil},
		{"a heading split by a newline", "##\nEstimate\n| Files | 2 |\n", []Cell{{Files, "2"}}},
	} {
		if got := EstimateCells(tc.text); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: EstimateCells = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func near(a, b Range) bool {
	return math.Abs(a.Low-b.Low) < 1e-6 && math.Abs(a.High-b.High) < 1e-6
}

func TestRangeOfReadsEachBoundInItsOwnUnit(t *testing.T) {
	for text, want := range map[string]Range{
		"45 min–1.5 h": {0.75, 1.5}, "45 min to 1.5 h": {0.75, 1.5}, "~45 min – ~1.5 h": {0.75, 1.5},
		"30–90 min": {0.5, 1.5}, "2–4 h": {2, 4}, "45 min": {0.75, 0.75}, "~6": {6, 6},
		"1–2 hrs": {1, 2}, "45 min–90": {0.75, 1.5}, "90 minutes–2 hours": {1.5, 2},
		"20–40 min (1 h if CI is slow)": {1 / 3.0, 2 / 3.0},
		"45\u00a0min":                   {0.75, 0.75}, "30–90\u202fmin": {0.5, 1.5}, "45\u00a0min–1.5\u00a0h": {0.75, 1.5},
		"45+ min": {0.75, 0.75}, "30–45+ min": {0.5, 0.75}, "45-min": {0.75, 0.75}, "**45** min": {0.75, 0.75},
		"`45` min": {0.75, 0.75}, "45 (min)": {0.75, 0.75}, "45 minimum": {0.75, 0.75}, "**2–4** h (min 2)": {2, 4},
		"2 hé": {2, 2}, "45 MIN": {0.75, 0.75}, "1 TO 3 h": {1, 3}, "2—4 h": {2, 4},
		// A long s (ſ) is an s to Ruby's /i; ß and ﬆ fold to no unit.
		"90 minſ–2 h": {1.5, 2}, "90 MINſ–2 h": {1.5, 2}, "90 minß–2 h": {90, 90}, "45 minuteſ": {0.75, 0.75},
		"30–90 minſ": {0.5, 1.5}, "2 hrſ min": {2, 2}, "45 min hrſ": {0.75, 0.75}, "2 Hourſ to 3": {2, 3},
		"90 min\ufb06": {1.5, 1.5},
	} {
		got, ok := RangeOf(text, true)
		if !ok || !near(got, want) {
			t.Errorf("RangeOf(%q, hours) = %v %v, want %v", text, got, ok, want)
		}
	}
}

func TestRangeOfCountsTakeNoUnit(t *testing.T) {
	for text, want := range map[string]Range{
		"5–8": {5, 8}, "1–2": {1, 2}, "1 to 3": {1, 3}, "6–10 handlers": {6, 10}, "~2": {2, 2}, "45 min": {45, 45},
	} {
		if got, ok := RangeOf(text, false); !ok || got != want {
			t.Errorf("RangeOf(%q) = %v %v, want %v", text, got, ok, want)
		}
	}
	if got, _ := RangeOf("1"+repeat9(400)+" h", true); !math.IsInf(got.Low, 1) || !math.IsInf(got.High, 1) {
		t.Errorf("a number past float64 is Infinity, as String#to_f: %v", got)
	}
}

func repeat9(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = '9'
	}
	return string(b)
}

func TestRangeOfNoEstimate(t *testing.T) {
	for _, text := range []string{"2 h–30 min", "a while", "", "-", "4–2 h"} {
		if got, ok := RangeOf(text, true); ok {
			t.Errorf("RangeOf(%q, hours) = %v, want none", text, got)
		}
	}
	if _, ok := RangeOf("8–5", false); ok {
		t.Error("8–5 is an estimate")
	}
}

func TestHoursText(t *testing.T) {
	for _, tc := range []struct {
		hours float64
		want  string
	}{
		{0, "0 min"}, {0.5 / 60, "1 min"}, {1.5 / 60, "2 min"}, {2.5 / 60, "3 min"}, {59.4 / 60, "59 min"},
		{59.5 / 60, "60 min"}, {0.9999, "60 min"}, {1, "1.0 h"}, {1.05, "1.0 h"}, {1.15, "1.2 h"},
		{1.25, "1.2 h"}, {1.35, "1.4 h"}, {2.675, "2.7 h"}, {1e20, "100000000000000000000.0 h"}, {123456.789, "123456.8 h"},
	} {
		if got := HoursText(tc.hours); got != tc.want {
			t.Errorf("HoursText(%v) = %q, want %q", tc.hours, got, tc.want)
		}
	}
}
