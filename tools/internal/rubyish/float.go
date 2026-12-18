package rubyish

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// FloatToS is Float#to_s: the shortest digits that read back as x, in
// fixed notation with at least one decimal ("2.0", "0.0001") while the
// decimal point falls after at most 15 digits or before at most 3 zeros
// (decpt in -4 < decpt < 16), else "1.0e+15", "1.0e-05".
func FloatToS(x float64) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "Infinity"
	case math.IsInf(x, -1):
		return "-Infinity"
	case x == 0:
		if math.Signbit(x) {
			return "-0.0"
		}
		return "0.0"
	}
	sign := ""
	if x < 0 {
		sign, x = "-", -x
	}
	// digits × 10^(decpt - len(digits)), as dtoa mode 0 gives them.
	e := strconv.FormatFloat(x, 'e', -1, 64)
	mant, exp, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	n, _ := strconv.Atoi(exp)
	decpt := n + 1
	switch {
	case decpt > 0 && decpt < 16:
		if len(digits) <= decpt {
			return sign + digits + strings.Repeat("0", decpt-len(digits)) + ".0"
		}
		return sign + digits[:decpt] + "." + digits[decpt:]
	case decpt <= 0 && decpt > -4:
		return sign + "0." + strings.Repeat("0", -decpt) + digits
	}
	frac := digits[1:]
	if frac == "" {
		frac = "0"
	}
	es := "+"
	if decpt-1 < 0 {
		es = "-"
	}
	ev := decpt - 1
	if ev < 0 {
		ev = -ev
	}
	return sign + digits[:1] + "." + frac + "e" + es + pad2(ev)
}

func pad2(n int) string {
	s := strconv.Itoa(n)
	if len(s) < 2 {
		s = "0" + s
	}
	return s
}

// Round is Float#round(ndigits) for 0 < ndigits <= 14: round half up as
// Ruby's round_half_up does it (x × 10^n rounded, then corrected when the
// product lost the half), so 2.675.round(2) is 2.68 and 1.005.round(2) is
// 1.01. A number too large to have such digits is itself, one too small 0.0.
func Round(x float64, ndigits int) float64 {
	if x == 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	_, binexp := math.Frexp(x)
	const floatDig = 15 + 2 // DBL_DIG + 2
	var over, under int
	if binexp > 0 {
		over, under = binexp/4, binexp/3+1
	} else {
		over, under = binexp/3-1, binexp/4
	}
	if ndigits >= floatDig-over {
		return x
	}
	if ndigits < -under { // +0.0 for a negative x too, as Ruby
		return 0
	}
	s := math.Pow(10, float64(ndigits))
	xs := x * s
	f := math.Round(xs)
	if x > 0 {
		if (f+0.5)/s <= x {
			f++
		}
	} else if (f-0.5)/s >= x {
		f--
	}
	return f / s
}

// RoundToInteger is Float#round without digits, half away from zero, as
// the decimal text of the Integer it gives; false for NaN and the
// infinities, where Ruby raises FloatDomainError.
func RoundToInteger(x float64) (string, bool) {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return "", false
	}
	r := math.Round(x)
	if math.Abs(r) < 1<<53 {
		return strconv.FormatInt(int64(r), 10), true
	}
	i, _ := new(big.Float).SetFloat64(r).Int(nil)
	return i.String(), true
}
