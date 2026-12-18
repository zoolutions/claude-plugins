package rubyish

import (
	"math"
	"testing"
)

// Every expected value below is Ruby 3.4's answer (json 3.3.0).

func TestRoundIsFloatRound2(t *testing.T) {
	for x, want := range map[float64]float64{
		2.675: 2.68, 1.005: 1.01, 0.285: 0.29, 1.255: 1.26, -2.675: -2.68, 0.125: 0.13, 1e20: 1e20, 0.5: 0.5,
		5e-324: 0, -1e-300: 0,
	} {
		got := Round(x, 2)
		if got != want || math.Signbit(got) != math.Signbit(want) {
			t.Errorf("%v.round(2) = %v, want %v", x, got, want)
		}
	}
}

func TestFloatToSAndJSONFloat(t *testing.T) {
	for _, c := range []struct {
		bits      uint64
		toS, json string
	}{
		{0x3fb999999999999a, "0.1", "0.1"}, {0x4059000000000000, "100.0", "100.0"}, {0x430c6bf526340000, "1.0e+15", "1e+15"},
		{0x4341c37937e08000, "1.0e+16", "1e+16"}, {0x42dc12218377de66, "123456789012345.6", "123456789012345.6"},
		{0x3f1a36e2eb1c432d, "0.0001", "0.0001"}, {0x3ee4f8b588e368f1, "1.0e-05", "0.00001"}, {0x8000000000000000, "-0.0", "-0.0"},
		{0x3fd5555555555555, "0.3333333333333333", "0.3333333333333333"}, {0x0000000000000001, "5.0e-324", "5e-324"},
		{0x7fefffffffffffff, "1.7976931348623157e+308", "1.7976931348623157e+308"},
	} {
		x := math.Float64frombits(c.bits)
		if got := FloatToS(x); got != c.toS {
			t.Errorf("%v.to_s = %q, want %q", x, got, c.toS)
		}
		if got := JSONFloat(x); got != c.json {
			t.Errorf("JSON.generate(%v) = %q, want %q", x, got, c.json)
		}
	}
}
