package machine

// The few Ruby behaviours machine.rb leans on, reproduced for parity. They
// stay in this package: the shared rubyish package is not a dependency of
// machine-tools (issue #73).

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// isSpace is Ruby's \s and the whitespace of String#split(" ") and #strip:
// ASCII only, \v included. Go's regexp \s lacks \v and strings.Fields splits
// on Unicode spaces too, so neither is used on a command line.
func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\v' || b == '\f' || b == '\r'
}

// space and nonSpace are Ruby's \s and \S inside a Go regexp.
const (
	space    = `[ \t\n\v\f\r]`
	nonSpace = `[^ \t\n\v\f\r]`
)

// fields is String#split(" ") (awk style): runs of ASCII whitespace
// separate, leading and trailing ones give no empty field.
func fields(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		j := i
		for j < len(s) && !isSpace(s[j]) {
			j++
		}
		if j > i {
			out = append(out, s[i:j])
		}
		i = j
	}
	return out
}

// splitN is str.strip.split(/\s+/, n): at most n fields, the last keeping
// the rest of the text as it is.
func splitN(s string, n int) []string {
	s = strip(s)
	var out []string
	for len(s) > 0 {
		if len(out) == n-1 {
			return append(out, s)
		}
		j := 0
		for j < len(s) && !isSpace(s[j]) {
			j++
		}
		out = append(out, s[:j])
		for j < len(s) && isSpace(s[j]) {
			j++
		}
		s = s[j:]
	}
	return out
}

// strip is String#strip: ASCII whitespace and NUL at both ends.
func strip(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return r == 0 || (r < 0x80 && isSpace(byte(r))) })
}

// chomp is String#chomp: one trailing "\r\n", "\n" or "\r".
func chomp(s string) string {
	switch {
	case strings.HasSuffix(s, "\r\n"):
		return s[:len(s)-2]
	case strings.HasSuffix(s, "\n"), strings.HasSuffix(s, "\r"):
		return s[:len(s)-1]
	}
	return s
}

// splitDrop is String#split(sep) with a string separator: trailing empty
// fields dropped, so "" gives none.
func splitDrop(s, sep string) []string {
	parts := strings.Split(s, sep)
	for len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

// lines is String#each_line: each line keeps its "\n".
func lines(s string) []string {
	var out []string
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return append(out, s)
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}

// basename is File.basename: "" stays "", trailing slashes go, "/" stays.
func basename(s string) string {
	if s == "" {
		return ""
	}
	t := strings.TrimRight(s, "/")
	if t == "" {
		return "/"
	}
	return t[strings.LastIndexByte(t, '/')+1:]
}

// toI is String#to_i: leading whitespace, a sign, then digits with single
// underscores between them; anything else ends it, and no digit is 0.
// Past int64 it saturates, which only ever compares as "huge".
func toI(s string) int64 {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	var n int64
	for prev := byte(0); i < len(s); i++ {
		c := s[i]
		if c == '_' && prev >= '0' && prev <= '9' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
			prev = c
			continue
		}
		if c < '0' || c > '9' {
			break
		}
		if n > (math.MaxInt64-int64(c-'0'))/10 {
			n = math.MaxInt64
		} else {
			n = n*10 + int64(c-'0')
		}
		prev = c
	}
	if neg {
		return -n
	}
	return n
}

// toF is String#to_f: the longest leading float, digits joined by single
// underscores, a fraction only with a digit after the point; 0.0 for none.
func toF(s string) float64 {
	i := 0
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	var b strings.Builder
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		b.WriteByte(s[i])
		i++
	}
	digits := func() int {
		n := 0
		for i < len(s) {
			if s[i] >= '0' && s[i] <= '9' {
				b.WriteByte(s[i])
				n++
				i++
			} else if s[i] == '_' && n > 0 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
				i++
			} else {
				break
			}
		}
		return n
	}
	whole := digits()
	if i+1 < len(s) && s[i] == '.' && s[i+1] >= '0' && s[i+1] <= '9' {
		b.WriteByte('.')
		i++
		digits()
	} else if whole == 0 {
		return 0
	}
	if i+1 < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && s[j] >= '0' && s[j] <= '9' {
			b.WriteString("e" + s[i+1:j])
			i = j
			digits()
		}
	}
	f, _ := strconv.ParseFloat(b.String(), 64)
	return f
}

// floatString is Float#to_s: the shortest digits that read back, ".0" on a
// whole number, exponent form below 1e-4 and from 1e15 on.
func floatString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	e := strconv.FormatFloat(f, 'e', -1, 64) // -d.ddde±XX
	mant, exp, _ := strings.Cut(e, "e")
	x, _ := strconv.Atoi(exp)
	if x < -4 || x > 14 {
		if !strings.Contains(mant, ".") {
			mant += ".0"
		}
		sign := "+"
		if x < 0 {
			sign, x = "-", -x
		}
		return mant + "e" + sign + strconv.FormatInt(int64(x)/10, 10) + strconv.FormatInt(int64(x)%10, 10)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// roundHalfUp is Float#round(digits) for 0 < digits <= 14: half away from
// zero, corrected for the binary error of x * 10**digits, as float.c's
// round_half_up does, so 1.005.round(2) is 1.01.
func roundHalfUp(x float64, digits int) float64 {
	if x == 0 || math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	s := math.Pow(10, float64(digits))
	f := math.Round(x * s)
	if x > 0 && (f+0.5)/s <= x {
		f++
	} else if x < 0 && (f-0.5)/s >= x {
		f--
	}
	return f / s
}

// roundInt is Float#round: half away from zero, to an integer.
func roundInt(x float64) int64 {
	return int64(math.Round(x))
}

// sum is Array#sum over floats: Kahan-Babuska compensated, as array.c does.
func sum(xs []float64) float64 {
	f, c := 0.0, 0.0
	for _, x := range xs {
		if math.IsNaN(f) {
			continue
		}
		if math.IsNaN(x) {
			f = x
			continue
		}
		if math.IsInf(x, 0) {
			if math.IsInf(f, 0) && math.Signbit(x) != math.Signbit(f) {
				f = math.NaN()
			} else {
				f = x
			}
			continue
		}
		if math.IsInf(f, 0) {
			continue
		}
		t := f + x
		if math.Abs(f) >= math.Abs(x) {
			c += (f - t) + x
		} else {
			c += (x - t) + f
		}
		f = t
	}
	return f + c
}

// jsonString is a string as the json gem writes it: '"' and '\' escaped,
// control characters as \b \f \n \r \t or \u00xx, everything else (U+2028,
// "/", "<") as it is. Invalid UTF-8, where the gem raises, is written as is.
func jsonString(s string) string {
	var b strings.Builder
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
				b.WriteString(`\u00`)
				b.WriteByte("0123456789abcdef"[c>>4])
				b.WriteByte("0123456789abcdef"[c&0xf])
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// bigClamp is a parsed integer past int64 held at its edge: such a number
// only ever compares as "huge" here.
func bigClamp(v *big.Int) int64 {
	if v.IsInt64() {
		return v.Int64()
	}
	if v.Sign() < 0 {
		return math.MinInt64
	}
	return math.MaxInt64
}
