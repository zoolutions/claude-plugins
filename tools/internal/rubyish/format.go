package rubyish

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// FormatFixed is Ruby's format("%.<prec>f", x). It is Go's correctly
// rounded strconv 'f' format except near a tie: Ruby's dtoa (mode 3) first
// tries the digits in float64 arithmetic, and when what is left after the
// last digit is within that arithmetic's error bound of one half, it rounds
// half to even on the digits it has (format("%.1f", 1.05) is "1.0", and
// 1.15, stored as 1.1499999999999999, gives "1.2").
func FormatFixed(x float64, prec int) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "Inf"
	case math.IsInf(x, -1):
		return "-Inf"
	}
	half, odd := quickHalf(math.Abs(x), prec)
	if !half {
		return strconv.FormatFloat(x, 'f', prec, 64)
	}
	digits := truncated(math.Abs(x), prec)
	if odd {
		digits = addUnit(digits)
	}
	if math.Signbit(x) {
		return "-" + digits
	}
	return digits
}

var (
	tens    [23]float64
	bigtens = [...]float64{1e16, 1e32, 1e64, 1e128, 1e256}
)

func init() {
	tens[0] = 1
	for i := 1; i < len(tens); i++ {
		tens[i] = tens[i-1] * 10
	}
}

// quickHalf replays the fast path of dtoa mode 3 for d > 0 with ndigits =
// prec, step for step (missing/dtoa.c, "Try to get by with floating-point
// arithmetic"): half is true when it ends on its round-half-even branch,
// odd when its last digit is odd there. Every other ending rounds
// correctly, as strconv does.
func quickHalf(d float64, prec int) (half, odd bool) {
	if d == 0 || d < math.SmallestNonzeroFloat64*(1<<52) { // zero and subnormals never reach it
		return false, false
	}
	frac, exp := math.Frexp(d) // d = frac × 2^exp, frac in [0.5, 1)
	i := exp - 1               // d = d2 × 2^i, d2 in [1, 2)
	d2 := frac * 2
	ds := (d2-1.5)*0.289529654602168 + 0.1760912590558 + float64(i)*0.301029995663981
	k := int(ds)
	if ds < 0 && ds != float64(k) {
		k--
	}
	kCheck := true
	if k >= 0 && k <= 22 {
		if d < tens[k] {
			k--
		}
		kCheck = false
	}
	ilim := prec + k + 1
	ilim1 := ilim - 1
	if ilim < 0 || ilim > 14 {
		return false, false
	}
	ieps := 2
	if k > 0 {
		den := tens[k&0xf]
		j := k >> 4
		if j&0x10 != 0 {
			j &= 0x10 - 1
			d /= bigtens[len(bigtens)-1]
			ieps++
		}
		for n := 0; j != 0; j, n = j>>1, n+1 {
			if j&1 != 0 {
				ieps++
				den *= bigtens[n]
			}
		}
		d /= den
	} else if j1 := -k; j1 != 0 {
		d *= tens[j1&0xf]
		for j, n := j1>>4, 0; j != 0; j, n = j>>1, n+1 {
			if j&1 != 0 {
				ieps++
				d *= bigtens[n]
			}
		}
	}
	if kCheck && d < 1 && ilim > 0 {
		if ilim1 <= 0 {
			return false, false
		}
		ilim = ilim1
		d *= 10
		ieps++
	}
	eps := math.Ldexp(float64(ieps)*d+7, -52)
	if ilim == 0 {
		return false, false // the one-digit case: decided, or the exact path without half
	}
	eps *= tens[ilim-1]
	for n := 1; ; n++ {
		l := int64(d)
		d -= float64(l)
		if d == 0 {
			ilim = n
		}
		if n == ilim {
			if d > 0.5+eps || d < 0.5-eps {
				return false, false
			}
			return true, l&1 == 1
		}
		d *= 10
	}
}

// truncated is d (> 0) cut, not rounded, to prec decimals.
func truncated(d float64, prec int) string {
	exact := new(big.Float).SetFloat64(d).Text('f', 1100) // every float64 is exact in this many decimals
	dot := strings.IndexByte(exact, '.')
	if prec == 0 {
		return exact[:dot]
	}
	return exact[:dot+1+prec]
}

// addUnit adds one in the last place of a decimal text, carrying.
func addUnit(s string) string {
	b := []byte(s)
	for i := len(b) - 1; i >= 0; i-- {
		switch b[i] {
		case '.':
			continue
		case '9':
			b[i] = '0'
		default:
			b[i]++
			return string(b)
		}
	}
	return "1" + string(b)
}
