package worktrees

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// crash is what the script would end with a backtrace on: a gh answer of
// an unexpected shape, a path Ruby cannot expand, strings of incompatible
// encodings. Run turns it into exit 1 with nothing on stdout.
type crash struct{ msg string }

func (c crash) Error() string { return c.msg }

func raise(msg string) { panic(crash{msg}) }

// field is pr[key] on one element of gh's array: a Hash's value, or, as
// String#[] answers, the key itself when a string element contains it.
// Any other element has no [] that takes a String: Ruby raises.
func field(pr any, key string) any {
	switch t := pr.(type) {
	case *rubyish.Hash:
		return number(t.Value(key))
	case string:
		if strings.Contains(t, key) {
			return key
		}
		return nil
	case nil:
		raise("undefined method '[]' for nil")
	}
	raise("no implicit conversion of String into Integer")
	return nil
}

// number turns a json.Number into the Integer (int64, *big.Int) or Float
// Ruby parsed it to.
func number(v any) any {
	if n, ok := v.(json.Number); ok {
		return rubyish.NumberValue(n)
	}
	return v
}

// equals is Ruby's == between a parsed value and a String, or nil.
func equals(v any, s *string) bool {
	if s == nil {
		return v == nil
	}
	str, ok := v.(string)
	return ok && str == *s
}

func truthy(v any) bool { return v != nil && v != false }

// toS is #to_s, as string interpolation calls it.
func toS(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []any, *rubyish.Hash:
		return inspect(t)
	}
	return inspect(v)
}

// inspect is #inspect on a parsed value, Ruby 3.4's Hash form included.
func inspect(v any) string {
	switch t := number(v).(type) {
	case nil:
		return "nil"
	case bool:
		return strconv.FormatBool(t)
	case string:
		return rubyish.Inspect(t, rubyish.UTF8)
	case int64:
		return strconv.FormatInt(t, 10)
	case int:
		return strconv.Itoa(t)
	case *big.Int:
		return t.String()
	case float64:
		return rubyish.FloatToS(t)
	case []any:
		parts := make([]string, len(t))
		for i, e := range t {
			parts[i] = inspect(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *rubyish.Hash:
		if t.Len() == 0 {
			return "{}"
		}
		parts := make([]string, 0, t.Len())
		for _, k := range t.Keys() {
			parts = append(parts, rubyish.Inspect(k, rubyish.UTF8)+" => "+inspect(t.Value(k)))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	raise("cannot inspect")
	return ""
}

// toInt is #to_i on a parsed value: an Integer as it is, a Float
// truncated, a String as String#to_i reads it, nil 0. A bool, an Array or a
// Hash has no to_i, and an infinite Float cannot become one: Ruby raises.
func toInt(v any) *big.Int {
	switch t := number(v).(type) {
	case nil:
		return new(big.Int)
	case int64:
		return big.NewInt(t)
	case *big.Int:
		return t
	case float64:
		if math.IsInf(t, 0) || math.IsNaN(t) {
			raise("FloatDomainError")
		}
		b, _ := big.NewFloat(math.Trunc(t)).Int(nil)
		return b
	case string:
		return big.NewInt(toI(t))
	}
	raise("undefined method 'to_i'")
	return nil
}

// argument is a parsed value passed to a command: Ruby's spawn takes only
// Strings.
func argument(v any) string {
	s, ok := v.(string)
	if !ok {
		raise("no implicit conversion into String")
	}
	return s
}

// firstChars is s[0, n] on a String: its first n characters.
func firstChars(s string, n int) string {
	i := 0
	for count := 0; i < len(s) && count < n; count++ {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i]
}
