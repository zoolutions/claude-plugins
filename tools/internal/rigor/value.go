package rigor

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyre"
)

// A YAML value as Psych loads it into Ruby: nil, bool, *big.Int (Integer),
// float64 (Float), string, []any (Array) or *hash (Hash).
type value = any

// hash is a Ruby Hash: insertion-ordered, a reassigned key keeps its place.
type hash struct {
	keys  []value
	vals  []value
	index map[string]int
}

func newHash() *hash { return &hash{index: map[string]int{}} }

func (h *hash) set(k, v value) {
	id := keyID(k)
	if i, ok := h.index[id]; ok {
		h.vals[i] = v
		return
	}
	h.index[id] = len(h.keys)
	h.keys = append(h.keys, k)
	h.vals = append(h.vals, v)
}

func (h *hash) get(k string) (value, bool) {
	i, ok := h.index[keyID(k)]
	if !ok {
		return nil, false
	}
	return h.vals[i], true
}

// merge is Hash#merge!: other's pairs, in order, over h's.
func (h *hash) merge(other *hash) {
	for i, k := range other.keys {
		h.set(k, other.vals[i])
	}
}

// keyID is a value's identity as a Hash key (eql?): 1 and 1.0 differ.
func keyID(v value) string {
	switch v := v.(type) {
	case nil:
		return "n"
	case bool:
		return "b" + strconv.FormatBool(v)
	case *big.Int:
		return "i" + v.String()
	case float64:
		if v == 0 {
			v = 0 // -0.0 eql? 0.0
		}
		return "f" + strconv.FormatUint(math.Float64bits(v), 16)
	case string:
		return "s" + strconv.Quote(v) // no raw separator inside
	case []any:
		parts := make([]string, len(v))
		for i, e := range v {
			parts[i] = keyID(e)
		}
		return "a[" + strings.Join(parts, "\x00") + "]"
	case *hash:
		parts := make([]string, len(v.keys))
		for i, k := range v.keys {
			parts[i] = keyID(k) + "\x01" + keyID(v.vals[i])
		}
		sort.Strings(parts) // Hash#eql? ignores order: {a: 1, b: 2} is {b: 2, a: 1}
		return "h{" + strings.Join(parts, "\x00") + "}"
	}
	return fmt.Sprintf("?%p", v)
}

// inspect is Ruby 3.4's #inspect.
func inspect(v value) string {
	switch v := v.(type) {
	case nil:
		return "nil"
	case bool:
		return strconv.FormatBool(v)
	case *big.Int:
		return v.String()
	case float64:
		return floatToS(v)
	case string:
		return inspectString(v)
	case []any:
		parts := make([]string, len(v))
		for i, e := range v {
			parts[i] = inspect(e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *hash:
		if len(v.keys) == 0 {
			return "{}"
		}
		parts := make([]string, len(v.keys))
		for i, k := range v.keys {
			parts[i] = inspect(k) + " => " + inspect(v.vals[i])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}

// joinString is Array#join(", ") on one element: to_s, and an array joined
// in place.
func joinString(v value) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case []any:
		parts := make([]string, len(v))
		for i, e := range v {
			parts[i] = joinString(e)
		}
		return strings.Join(parts, ", ")
	}
	return inspect(v)
}

func join(list []value) string {
	return joinString(list)
}

// floatToS is Float#to_s: the shortest digits that read back, fixed
// notation for exponents from -4 to 14, ".0" on a whole number.
func floatToS(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	sign := ""
	if math.Signbit(f) {
		sign = "-"
		f = -f
	}
	if f == 0 {
		return sign + "0.0"
	}
	e := strconv.FormatFloat(f, 'e', -1, 64) // d.ddde±XX
	mant, exp, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	x, _ := strconv.Atoi(exp)
	decpt := x + 1
	switch {
	case decpt > 0 && decpt <= 15:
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
	if x < 0 {
		es, x = "-", -x
	}
	return fmt.Sprintf("%s%s.%se%s%02d", sign, digits[:1], frac, es, x)
}

// inspectString is String#inspect on a UTF-8 string.
func inspectString(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n <= 1 {
			fmt.Fprintf(&sb, `\x%02X`, s[i])
			i++
			continue
		}
		next := byte(0)
		if i+n < len(s) {
			next = s[i+n]
		}
		i += n
		switch r {
		case '"':
			sb.WriteString(`\"`)
		case '\\':
			sb.WriteString(`\\`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\t':
			sb.WriteString(`\t`)
		case '\f':
			sb.WriteString(`\f`)
		case '\v':
			sb.WriteString(`\v`)
		case '\b':
			sb.WriteString(`\b`)
		case 7:
			sb.WriteString(`\a`)
		case 0x1b:
			sb.WriteString(`\e`)
		case '#':
			if next == '$' || next == '@' || next == '{' {
				sb.WriteString(`\#`)
			} else {
				sb.WriteByte('#')
			}
		default:
			switch {
			case rubyre.IsPrint(r):
				sb.WriteRune(r)
			case r > 0xFFFF:
				fmt.Fprintf(&sb, `\u{%X}`, r)
			default:
				fmt.Fprintf(&sb, `\u%04X`, r)
			}
		}
	}
	sb.WriteByte('"')
	return sb.String()
}
