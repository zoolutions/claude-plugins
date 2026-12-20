package effort

import (
	"encoding/json"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// The values JSON.parse gives Ruby, as rubyish.ParseJSONHash gives them:
// nil, bool, string, json.Number, []any and *rubyish.Hash. These helpers
// read them as effort.rb's Ruby does.

// truthy is Ruby's truth: everything but nil and false.
func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	}
	return true
}

// asHash is v when it is a Hash (is_a?(Hash)), else nil.
func asHash(v any) *rubyish.Hash {
	h, _ := v.(*rubyish.Hash)
	return h
}

// arrayOf is Kernel#Array: nil is [], an Array itself, a Hash its [key,
// value] pairs, anything else a one-element array.
func arrayOf(v any) []any {
	switch t := v.(type) {
	case nil:
		return nil
	case []any:
		return t
	case *rubyish.Hash:
		pairs := make([]any, 0, t.Len())
		for _, k := range t.Keys() {
			pairs = append(pairs, []any{k, t.Value(k)})
		}
		return pairs
	}
	return []any{v}
}

// isString reports whether v is the string s (Ruby's v == s).
func isString(v any, s string) bool {
	str, ok := v.(string)
	return ok && str == s
}

// toS is #to_s of a parsed value. An Array joins its elements' to_s with
// ", " inside brackets only through inspect, which Ruby uses there; the
// port reads an Array or a Hash as its JSON text (a documented gap: no
// field this reads holds one).
func toS(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case bool:
		return strconv.FormatBool(t)
	case string:
		return t
	case json.Number:
		return numberToS(rubyish.NumberValue(t))
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return rubyish.FloatToS(t)
	}
	text, _ := rubyish.GenerateJSON(v)
	return text
}

func numberToS(n any) string {
	switch t := n.(type) {
	case int64:
		return strconv.FormatInt(t, 10)
	case *big.Int:
		return t.String()
	case float64:
		return rubyish.FloatToS(t)
	}
	return ""
}

// joinText is Array#join("\n") of parsed values: nested arrays join with
// the same separator, nil is "".
func joinText(items []any) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		if arr, ok := item.([]any); ok {
			parts = append(parts, joinText(arr))
			continue
		}
		parts = append(parts, toS(item))
	}
	return strings.Join(parts, "\n")
}

// toI is #to_i: nil 0, an Integer itself, a Float truncated, a String
// read as String#to_i reads it. true, false, an Array or a Hash have no
// to_i (Ruby raises NoMethodError, a documented gap): 0. Past int64 it
// saturates (Ruby's is a bignum, also a gap).
func toI(v any) int64 {
	switch t := v.(type) {
	case json.Number:
		switch n := rubyish.NumberValue(t).(type) {
		case int64:
			return n
		case *big.Int:
			if n.Sign() < 0 {
				return math.MinInt64
			}
			return math.MaxInt64
		case float64:
			return floatToI(n)
		}
	case string:
		return stringToI(t)
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return floatToI(t)
	}
	return 0
}

func floatToI(f float64) int64 {
	switch {
	case math.IsNaN(f):
		return 0
	case f >= math.MaxInt64:
		return math.MaxInt64
	case f <= math.MinInt64:
		return math.MinInt64
	}
	return int64(f)
}

// stringToI is String#to_i: leading whitespace, a sign, an optional "0d"
// and decimal digits with single underscores between them; the rest is
// ignored.
func stringToI(s string) int64 {
	i := 0
	for i < len(s) && strings.IndexByte(" \t\n\v\f\r", s[i]) >= 0 {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	if i+2 < len(s) && s[i] == '0' && (s[i+1] == 'd' || s[i+1] == 'D') && isDigit(s[i+2]) {
		i += 2
	}
	limit := uint64(math.MaxInt64) // the magnitude it saturates at: one more for a negative
	if neg {
		limit++
	}
	var n uint64
	for ; i < len(s); i++ {
		c := s[i]
		if c == '_' && i > 0 && isDigit(s[i-1]) && i+1 < len(s) && isDigit(s[i+1]) {
			continue
		}
		if !isDigit(c) {
			break
		}
		if n > (limit-uint64(c-'0'))/10 {
			n = limit
			continue
		}
		n = n*10 + uint64(c-'0')
	}
	if neg {
		return int64(-n) // two's complement: -(MaxInt64+1) is MinInt64
	}
	return int64(n)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// key is a parsed value as a Hash key: two values have one key when Ruby's
// eql? holds (1 and 1.0 differ, a Hash's order does not count).
func key(v any) string {
	switch t := v.(type) {
	case nil:
		return "n"
	case bool:
		if t {
			return "t"
		}
		return "f"
	case string:
		return "s" + strconv.Itoa(len(t)) + ":" + t
	case json.Number:
		return key(rubyish.NumberValue(t))
	case int64:
		return "i" + strconv.FormatInt(t, 10)
	case *big.Int:
		return "i" + t.String()
	case float64:
		if t == 0 {
			t = 0 // -0.0 is eql? to 0.0
		}
		return "d" + strconv.FormatFloat(t, 'g', -1, 64)
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			parts[i] = key(e)
		}
		return "a" + strconv.Itoa(len(parts)) + "[" + strings.Join(parts, ",") + "]"
	case *rubyish.Hash:
		parts := make([]string, 0, t.Len())
		for _, k := range t.Keys() {
			parts = append(parts, key(k)+"="+key(t.Value(k)))
		}
		sort.Strings(parts)
		return "h" + strconv.Itoa(len(parts)) + "{" + strings.Join(parts, ",") + "}"
	}
	return "?"
}
