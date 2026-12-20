package effort

import (
	"math"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// String#to_i and Float#to_i as Ruby 3.4 answers them; past int64 the port
// saturates (a documented gap: Ruby has a Bignum).
func TestToIIsRubys(t *testing.T) {
	for in, want := range map[string]int64{
		"12abc": 12, "0x1A": 0, " 42": 42, "-3": -3, "1_000": 1000, "1__0": 1, "0d12": 12, "+7": 7, "_1": 0,
		"  -0d5x": -5, "": 0, "٣": 0, "99999999999999999999": math.MaxInt64,
		"-9223372036854775808": math.MinInt64, "-9223372036854775807": -math.MaxInt64, "-99999999999999999999": math.MinInt64,
		"9223372036854775807": math.MaxInt64, "9223372036854775808": math.MaxInt64,
	} {
		if got := toI(in); got != want {
			t.Errorf("%q.to_i = %d, want %d", in, got, want)
		}
	}
	for in, want := range map[float64]int64{3.9: 3, -3.9: -3, 1e30: math.MaxInt64, -1e30: math.MinInt64} {
		if got := toI(in); got != want {
			t.Errorf("%v.to_i = %d, want %d", in, got, want)
		}
	}
	for _, v := range []any{nil, true, false, []any{1}} {
		if got := toI(v); got != 0 {
			t.Errorf("toI(%v) = %d", v, got)
		}
	}
}

func TestKeyTellsTypesApart(t *testing.T) {
	if key("1") == key(int64(1)) || key(int64(1)) == key(1.0) || key(nil) == key(false) {
		t.Error("a String, an Integer, a Float and nil/false are distinct Hash keys")
	}
	if key(0.0) != key(math.Copysign(0, -1)) {
		t.Error("0.0 and -0.0 are one key (eql?)")
	}
}

// index is Ruby's v[field] on an element of gh's lists: a String answers
// with the field's name when it holds it (String#[]), nil when not.
func TestIndexIsStringBracket(t *testing.T) {
	h := rubyish.NewHash()
	h.Set("number", int64(7))
	for _, c := range []struct {
		v    any
		want any
	}{{h, int64(7)}, {"the number", "number"}, {"plain", nil}} {
		if got, err := index(c.v, "number", "a reference"); err != nil || got != c.want {
			t.Errorf("index(%v) = %v %v, want %v", c.v, got, err, c.want)
		}
	}
	for _, v := range []any{nil, int64(5), []any{"number"}, true} {
		if _, err := index(v, "number", "a reference"); err == nil || err.Error() != "a reference that is not an object" {
			t.Errorf("index(%v) = %v, want an error", v, err)
		}
	}
}
