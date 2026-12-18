package rubyish

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Object is a JSON object whose members keep their order, as a Ruby Hash
// does.
type Object []Member

// Member is one key and value of an Object.
type Member struct {
	Key   string
	Value any
}

// ErrMalformedUTF8 is JSON::GeneratorError's message for a string that is
// not UTF-8.
var ErrMalformedUTF8 = errors.New("source sequence is illegal/malformed utf-8")

// PrettyJSON is JSON.pretty_generate (json 2.9 and 3.3) for nil, bool,
// int, string, []string, []any and Object: two-space indents, "[]" and "{}"
// when empty, no trailing newline. Strings escape '"', '\\' and the control
// characters (\b \f \n \r \t by name, the rest as \u00xx); "/", DEL and
// U+2028 stay as they are. A string that is not UTF-8 is an error.
func PrettyJSON(v any) (string, error) {
	var b strings.Builder
	if err := prettyValue(&b, v, ""); err != nil {
		return "", err
	}
	return b.String(), nil
}

func prettyValue(b *strings.Builder, v any, indent string) error {
	inner := indent + "  "
	switch v := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case int:
		b.WriteString(strconv.Itoa(v))
	case string:
		return jsonString(b, v)
	case []string:
		list := make([]any, len(v))
		for i, s := range v {
			list[i] = s
		}
		return prettyValue(b, list, indent)
	case []any:
		if len(v) == 0 {
			b.WriteString("[]")
			return nil
		}
		b.WriteString("[\n")
		for i, e := range v {
			b.WriteString(inner)
			if err := prettyValue(b, e, inner); err != nil {
				return err
			}
			if i < len(v)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(indent + "]")
	case Object:
		if len(v) == 0 {
			b.WriteString("{}")
			return nil
		}
		b.WriteString("{\n")
		for i, m := range v {
			b.WriteString(inner)
			if err := jsonString(b, m.Key); err != nil {
				return err
			}
			b.WriteString(": ")
			if err := prettyValue(b, m.Value, inner); err != nil {
				return err
			}
			if i < len(v)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(indent + "}")
	default:
		return fmt.Errorf("PrettyJSON: unsupported %T", v)
	}
	return nil
}

func jsonString(b *strings.Builder, s string) error {
	if !utf8.ValidString(s) {
		return ErrMalformedUTF8
	}
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 {
				fmt.Fprintf(b, `\u%04x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return nil
}
