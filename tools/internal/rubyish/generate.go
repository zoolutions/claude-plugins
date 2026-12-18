package rubyish

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

// GenerateJSON is the json gem 3.3's JSON.generate and PrettyJSON its
// JSON.pretty_generate, for the values a port builds: nil, bool, string,
// int, int64, *big.Int, float64, json.Number (an integer as written, a
// float as the Float Ruby parsed it to), []any and *Hash. Strings escape
// only '"', '\\' and the control characters; "/", "<", U+2028 and the like
// stay raw. A string that is not UTF-8, NaN or an infinity is an error, as
// the gem raises GeneratorError.
func GenerateJSON(v any) (string, error) {
	var sb strings.Builder
	err := generate(&sb, v, "", "")
	return sb.String(), err
}

// PrettyJSON is JSON.pretty_generate: two-space indent, "{}" and "[]" for
// empty containers.
func PrettyJSON(v any) (string, error) {
	var sb strings.Builder
	err := generate(&sb, v, "  ", "")
	return sb.String(), err
}

func generate(sb *strings.Builder, v any, indent, depth string) error {
	switch t := v.(type) {
	case nil:
		sb.WriteString("null")
	case bool:
		sb.WriteString(strconv.FormatBool(t))
	case string:
		return writeJSONString(sb, t)
	case int:
		sb.WriteString(strconv.Itoa(t))
	case int64:
		sb.WriteString(strconv.FormatInt(t, 10))
	case *big.Int:
		sb.WriteString(t.String())
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return fmt.Errorf("%s not allowed in JSON", FloatToS(t))
		}
		sb.WriteString(JSONFloat(t))
	case json.Number:
		return generate(sb, NumberValue(t), indent, depth)
	case []any:
		if len(t) == 0 {
			sb.WriteString("[]")
			return nil
		}
		sb.WriteByte('[')
		inner := depth + indent
		for i, e := range t {
			if i > 0 {
				sb.WriteByte(',')
			}
			newline(sb, indent, inner)
			if err := generate(sb, e, indent, inner); err != nil {
				return err
			}
		}
		newline(sb, indent, depth)
		sb.WriteByte(']')
	case *Hash:
		if t.Len() == 0 {
			sb.WriteString("{}")
			return nil
		}
		sb.WriteByte('{')
		inner := depth + indent
		for i, k := range t.Keys() {
			if i > 0 {
				sb.WriteByte(',')
			}
			newline(sb, indent, inner)
			if err := writeJSONString(sb, k); err != nil {
				return err
			}
			sb.WriteByte(':')
			if indent != "" {
				sb.WriteByte(' ')
			}
			if err := generate(sb, t.Value(k), indent, inner); err != nil {
				return err
			}
		}
		newline(sb, indent, depth)
		sb.WriteByte('}')
	default:
		return fmt.Errorf("rubyish: cannot generate JSON for %T", v)
	}
	return nil
}

func newline(sb *strings.Builder, indent, depth string) {
	if indent != "" {
		sb.WriteByte('\n')
		sb.WriteString(depth)
	}
}

var errMalformed = errors.New("source sequence is illegal/malformed utf-8")

func writeJSONString(sb *strings.Builder, s string) error {
	if !utf8.ValidString(s) {
		return errMalformed
	}
	sb.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			sb.WriteString(`\"`)
		case c == '\\':
			sb.WriteString(`\\`)
		case c == '\b':
			sb.WriteString(`\b`)
		case c == '\f':
			sb.WriteString(`\f`)
		case c == '\n':
			sb.WriteString(`\n`)
		case c == '\r':
			sb.WriteString(`\r`)
		case c == '\t':
			sb.WriteString(`\t`)
		case c < 0x20:
			fmt.Fprintf(sb, `\u%04x`, c)
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte('"')
	return nil
}

// NumberValue is the Ruby number JSON.parse makes of a json.Number: an
// Integer (int64, or *big.Int past it) when it has no fraction or
// exponent, else a Float (±Inf past float64, as Ruby's).
func NumberValue(n json.Number) any {
	s := string(n)
	if strings.ContainsAny(s, ".eE") {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i
	}
	b, _ := new(big.Int).SetString(s, 10)
	return b
}
