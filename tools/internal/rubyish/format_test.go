package rubyish

import (
	"bufio"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

// testdata/format_fixed.txt is Ruby 3.4's format("%.<prec>f", x), one line
// per case: x's float64 bits in hex, prec, the text. Ruby rounds a value
// its fast path finds within an error bound of a tie half to even, so
// format("%.1f", 1.05) is "1.0" and format("%.1f", 1.15) is "1.2" where
// Go's correctly rounded %.1f says 1.1 for both.
func TestFormatFixedMatchesRuby(t *testing.T) {
	f, err := os.Open("testdata/format_fixed.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		bits, err := strconv.ParseUint(fields[0], 16, 64)
		if err != nil {
			t.Fatal(err)
		}
		prec, _ := strconv.Atoi(fields[1])
		x := math.Float64frombits(bits)
		if got := FormatFixed(x, prec); got != fields[2] {
			t.Errorf("FormatFixed(%v, %d) = %q, Ruby %q", x, prec, got, fields[2])
		}
		n++
	}
	if n < 1000 {
		t.Fatalf("only %d cases", n)
	}
}

func TestFormatFixedSpecialValues(t *testing.T) {
	for _, tc := range []struct {
		x    float64
		want string
	}{
		{math.Inf(1), "Inf"}, {math.Inf(-1), "-Inf"}, {math.NaN(), "NaN"}, {-0.04, "-0.0"}, {-1.05, "-1.0"},
		{1.05, "1.0"}, {1.15, "1.2"}, {2.675, "2.7"},
	} {
		if got := FormatFixed(tc.x, 1); got != tc.want {
			t.Errorf("FormatFixed(%v, 1) = %q, want %q", tc.x, got, tc.want)
		}
	}
}
