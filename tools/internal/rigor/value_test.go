package rigor

import "testing"

// TestFloatToS: Float#to_s, Ruby 3.4's answers.
func TestFloatToS(t *testing.T) {
	for _, c := range []struct {
		f    float64
		want string
	}{
		{1.0e+15, "1.0e+15"},
		{100000000000000.0, "100000000000000.0"},
		{123456789012345.0, "123456789012345.0"},
		{1.234567890123456e+15, "1.234567890123456e+15"},
		{999999999999999.9, "999999999999999.9"},
		{9.007199254740992e+15, "9.007199254740992e+15"},
		{1.0e+16, "1.0e+16"},
		{1.0e+100, "1.0e+100"},
		{0.0001, "0.0001"},
		{0.00012, "0.00012"},
		{1.0e-05, "1.0e-05"},
		{-1.0e+15, "-1.0e+15"},
		{1.5, "1.5"},
		{100.0, "100.0"},
	} {
		if got := floatToS(c.f); got != c.want {
			t.Errorf("floatToS(%v) = %q, want %q", c.f, got, c.want)
		}
	}
}

// TestZeroIsOneKey: 0.0 and -0.0 are one Hash key in Ruby (eql?).
func TestZeroIsOneKey(t *testing.T) {
	negZero := 0.0
	negZero = -negZero
	if keyID(0.0) != keyID(negZero) {
		t.Errorf("keyID(0.0) %q, keyID(-0.0) %q", keyID(0.0), keyID(negZero))
	}
	if keyID(1.0) == keyID(-1.0) {
		t.Error("1.0 and -1.0 share a key")
	}
}

// TestCompositeKeysDoNotCollide: a string holding the separators is not
// the list it would spell unquoted.
func TestCompositeKeysDoNotCollide(t *testing.T) {
	pairs := [][2]value{
		{[]any{"a\x00sb"}, []any{"a", "b"}},
		{[]any{"a]"}, []any{[]any{"a"}}},
		{"a\x01sb", "a"},
	}
	for _, p := range pairs {
		if keyID(p[0]) == keyID(p[1]) {
			t.Errorf("%q and %q share a key", p[0], p[1])
		}
	}
	if keyID([]any{"a", "b"}) != keyID([]any{"a", "b"}) {
		t.Error("equal lists differ")
	}
}

func TestHashKeysIgnoreOrder(t *testing.T) {
	ab, ba := newHash(), newHash()
	ab.set("a", "1")
	ab.set("b", "2")
	ba.set("b", "2")
	ba.set("a", "1")
	if keyID(ab) != keyID(ba) {
		t.Error("{a: 1, b: 2} and {b: 2, a: 1} are two keys; Psych makes them one")
	}
}
