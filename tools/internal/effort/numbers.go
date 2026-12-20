package effort

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// num is a Ruby Integer or Float, as the report holds it.
type num struct {
	f     float64
	isInt bool
	text  string // an Integer's decimal text
}

// asNumber reads v as a number; false for anything else (Ruby raises where
// it would compute with one).
func asNumber(v any) (num, bool) {
	switch t := v.(type) {
	case int:
		return num{float64(t), true, strconv.Itoa(t)}, true
	case int64:
		return num{float64(t), true, strconv.FormatInt(t, 10)}, true
	case *big.Int:
		f, _ := new(big.Float).SetInt(t).Float64()
		return num{f, true, t.String()}, true
	case float64:
		return num{f: t}, true
	case json.Number:
		return asNumber(rubyish.NumberValue(t))
	}
	return num{}, false
}

func (n num) String() string {
	if n.isInt {
		return n.text
	}
	return rubyish.FloatToS(n.f)
}

// compare is Ruby's <=>: exact between an Integer and a Float, or two
// Integers, where float64 is not past 2**53; false when either is NaN.
func compare(a, b num) (int, bool) {
	if math.IsNaN(a.f) || math.IsNaN(b.f) {
		return 0, false
	}
	if !a.isInt && !b.isInt {
		return big.NewFloat(a.f).Cmp(big.NewFloat(b.f)), true
	}
	return a.exact().Cmp(b.exact()), true
}

func (n num) exact() *big.Float {
	if !n.isInt {
		return big.NewFloat(n.f)
	}
	i, _ := new(big.Int).SetString(n.text, 10)
	return new(big.Float).SetInt(i)
}

var errNotNumber = errors.New("a carried estimate holds a value that is no number")

// roundedInt is Float#round as %d prints it; NaN and the infinities raise
// FloatDomainError in Ruby.
func roundedInt(x float64) (string, error) {
	text, ok := rubyish.RoundToInteger(x)
	if !ok {
		return "", fmt.Errorf("FloatDomainError: %s", rubyish.FloatToS(x))
	}
	return text, nil
}

// pair is `low, high = range`: the first two elements of an Array, nil past
// its end; a value that is no Array is low itself.
func pair(v any) (any, any) {
	arr, ok := v.([]any)
	if !ok {
		return v, nil
	}
	var low, high any
	if len(arr) > 0 {
		low = arr[0]
	}
	if len(arr) > 1 {
		high = arr[1]
	}
	return low, high
}

// Deviation is deviation: how far actual is from the range.
func Deviation(rng, actual any) (string, error) {
	if rng == nil || actual == nil {
		return "—", nil
	}
	lowV, highV := pair(rng)
	a, ok1 := asNumber(actual)
	low, ok2 := asNumber(lowV)
	high, ok3 := asNumber(highV)
	if !ok1 || !ok2 {
		return "", errNotNumber
	}
	if c, ok := compare(a, low); ok && c >= 0 {
		if !ok3 {
			return "", errNotNumber
		}
		if c, ok := compare(a, high); ok && c <= 0 {
			return "within", nil
		}
	}
	if c, ok := compare(a, low); ok && c < 0 {
		n, err := roundedInt((1 - a.f/low.f) * 100)
		if err != nil {
			return "", err
		}
		return "−" + n + " %", nil
	}
	if high.f == 0 {
		return "over", nil
	}
	ratio := a.f / high.f
	if ratio >= 2 {
		return "×" + rubyish.FormatFixed(ratio, 1), nil
	}
	n, err := roundedInt((ratio - 1) * 100)
	if err != nil {
		return "", err
	}
	return "+" + n + " %", nil
}

// sizes are SIZES: each bound the exclusive top of its size, in active hours.
var sizes = []struct {
	name string
	top  float64
}{{"XS", 0.5}, {"S", 2.0}, {"M", 4.0}, {"L", 8.0}, {"XL", math.Inf(1)}}

// SizeFor is size_for.
func SizeFor(hours float64) string {
	for _, s := range sizes {
		if hours < s.top {
			return s.name
		}
	}
	return "XL" // NaN: Ruby's find gives nil and .first raises; hours are never NaN
}

func sizeIndex(v any) (int, bool) {
	s, ok := v.(string)
	if !ok {
		return 0, false
	}
	for i, size := range sizes {
		if size.name == s {
			return i, true
		}
	}
	return 0, false
}

// SizeDeviation is size_deviation: the sizes between the estimate and the
// actual size.
func SizeDeviation(estimate, actual any) (string, error) {
	if estimate == nil || actual == nil {
		return "—", nil
	}
	a, ok1 := sizeIndex(actual)
	e, ok2 := sizeIndex(estimate)
	if !ok1 || !ok2 {
		return "", errors.New("a size that is not XS, S, M, L or XL")
	}
	steps := a - e
	if steps == 0 {
		return "within", nil
	}
	unit := "sizes"
	if steps == 1 || steps == -1 {
		unit = "size"
	}
	return strings.Replace(fmt.Sprintf("%+d %s", steps, unit), "-", "−", 1), nil
}

// RangeText is range_text: each bound rounded to two decimals, an
// integral one printed as an Integer; one bound when they are equal.
func RangeText(rng any, unit string) (string, error) {
	if rng == nil {
		return "—", nil
	}
	arr, ok := rng.([]any)
	if !ok {
		return "", errNotNumber // Ruby's map on a non-Array
	}
	shown := make([]num, len(arr))
	for i, v := range arr {
		n, ok := asNumber(v)
		if !ok {
			return "", errNotNumber
		}
		if !n.isInt {
			r := rubyish.Round(n.f, 2)
			text, ok := rubyish.RoundToInteger(r)
			if !ok {
				return "", fmt.Errorf("FloatDomainError: %s", rubyish.FloatToS(r))
			}
			if math.Round(r) == r {
				n = num{r, true, text}
			} else {
				n = num{f: r}
			}
		}
		shown[i] = n
	}
	at := func(i int) (num, bool) {
		if i < len(shown) {
			return shown[i], true
		}
		return num{}, false
	}
	low, hasLow := at(0)
	high, hasHigh := at(1)
	str := func(n num, has bool) string {
		if !has {
			return ""
		}
		return n.String()
	}
	if hasLow == hasHigh && (!hasLow || equalNumbers(low, high)) {
		return str(low, hasLow) + unit, nil
	}
	return str(low, hasLow) + "–" + str(high, hasHigh) + unit, nil
}

func equalNumbers(a, b num) bool {
	if a.isInt && b.isInt {
		return a.text == b.text
	}
	return a.f == b.f
}

// TokensText is tokens_text: "0", "950", "12 k", "1.2 M".
func TokensText(count int64) string {
	switch {
	case count == 0:
		return "0"
	case count >= 1_000_000:
		return rubyish.FormatFixed(float64(count)/1_000_000.0, 1) + " M"
	case count >= 1000:
		return fmt.Sprintf("%d k", int64(math.Round(float64(count)/1000.0)))
	}
	return strconv.FormatInt(count, 10)
}
