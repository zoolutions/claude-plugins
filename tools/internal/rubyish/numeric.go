package rubyish

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// KernelFloat is Kernel#Float(s, exception: false) on a String: false where Ruby
// returns nil. It ports rb_cstr_to_dbl_raise (object.c) and the strtod of
// missing/dtoa.c line by line, quirks included: underscores between digits,
// hex with or without a p exponent, ".5" and "5.", Infinity past the range
// (never "inf" or "NaN"), and two truncations. A string strtod cannot read
// to its end (an underscore, trailing whitespace) is copied into a 60-byte
// buffer first, and digits past it are dropped ("1"+"0"*70+" " is 1e59);
// strtod itself ignores fraction digits past the 60th significant one.
func KernelFloat(s string) (float64, bool) {
	if strings.IndexByte(s, 0) >= 0 {
		return 0, false // "string for Float contains null byte"
	}
	at := func(i int) byte { return byteAt(s, i) }
	p := 0
	for isSpace(at(p)) {
		p++
	}
	d, end := strtod(s, p)
	if end == p {
		return 0, false
	}
	if at(end) == 0 {
		return d, true
	}
	buf, ok := floatBuffer(s, p, end)
	if !ok {
		return 0, false
	}
	d, end = strtod(buf, 0)
	if end == 0 {
		return 0, false
	}
	for byteAt(buf, end) != 0 && isSpace(byteAt(buf, end)) {
		end++
	}
	if byteAt(buf, end) != 0 {
		return 0, false
	}
	return d, true
}

// floatBuffer is the copy rb_cstr_to_dbl_raise makes when strtod stopped at
// end, before the string's: underscores between digits removed, at most 60
// bytes of mantissa and 69 in all. false is a string Float refuses. As in
// Ruby 3.4.3 and later, a "0x" prefix stays in the copy and makes hex digits
// the digits and p the exponent letter.
func floatBuffer(s string, p, end int) (string, bool) {
	const initE, lastE = 60, 69 // DBL_DIG * 4, and sizeof(buf) - 1
	at := func(i int) byte { return byteAt(s, i) }
	var buf []byte
	var prev byte
	e := initE
	dotSeen := 0
	base, expLetter := 10, byte('e')
	if c := at(p); c == '+' || c == '-' {
		prev = c
		buf = append(buf, c)
		p++
	}
	if at(p) == '0' {
		prev = '0'
		buf = append(buf, '0')
		p++
		if c := at(p); c == 'x' || c == 'X' {
			prev = 'x'
			buf = append(buf, 'x')
			base, expLetter = 16, 'p'
			p++
		}
		for at(p) == '0' {
			p++
		}
	}
	for p < end && len(buf) < e {
		prev = at(p)
		buf = append(buf, prev)
		p++
	}
	for at(p) != 0 {
		if at(p) == '_' {
			// remove an underscore between digits
			if len(buf) == 0 || !isDigitIn(prev, base) {
				return "", false
			}
			p++
			if !isDigitIn(at(p), base) {
				return "", false
			}
		}
		prev = at(p)
		p++
		if e == initE && lower(prev) == expLetter {
			e = lastE
			buf = append(buf, prev)
			if c := at(p); c == '+' || c == '-' {
				prev = c
				buf = append(buf, c)
				p++
			}
			if at(p) == '0' {
				prev = '0'
				buf = append(buf, '0')
				for p++; at(p) == '0'; p++ {
				}
			}
			base = 10 // the binary exponent is decimal
			continue
		} else if isSpace(prev) {
			for isSpace(at(p)) {
				p++
			}
			if at(p) != 0 {
				return "", false
			}
		} else if prev == '.' {
			if dotSeen > 0 {
				return "", false
			}
			dotSeen++
		} else if !isDigitIn(prev, base) {
			return "", false
		}
		if len(buf) < e {
			buf = append(buf, prev)
		}
	}
	return string(buf), true
}

// strtod is ruby_strtod from s[start:], read as a C string (a NUL, or the
// end of s, ends it): the value and the index after what it read, start
// when it read nothing.
func strtod(s string, start int) (float64, int) {
	at := func(i int) byte { return byteAt(s, i) }
	sign := false
	i := start
lead:
	for ; ; i++ {
		switch at(i) {
		case '-':
			sign = true
			fallthrough
		case '+':
			if i++; at(i) != 0 {
				break lead
			}
			return 0, start
		case 0:
			return 0, start
		case '\t', '\n', '\v', '\f', '\r', ' ':
			continue
		default:
			break lead
		}
	}
	signed := func(v float64) float64 {
		if sign {
			return -v
		}
		return v
	}
	nz0 := false
	if at(i) == '0' {
		if c := at(i + 1); c == 'x' || c == 'X' {
			v, end, ok := strtodHex(s, i+1)
			if !ok {
				return 0, start
			}
			return signed(v), end
		}
		nz0 = true
		for i++; at(i) == '0'; i++ {
		}
		if at(i) == 0 {
			return signed(0), i
		}
	}
	var digits []byte
	nf, nz := 0, 0
	c := at(i)
	for ; isDigit(c); c = at(i) {
		digits = append(digits, c)
		i++
	}
	if c == '.' {
		i++
		c = at(i)
		if isDigit(c) {
			if len(digits) == 0 {
				for ; c == '0'; c = at(i) {
					nz++
					i++
				}
				if c > '0' && c <= '9' {
					nf += nz
					nz = 0
				}
			}
			if len(digits) > 0 || c > '0' && c <= '9' {
				for ; isDigit(c); c = at(i) {
					nz++
					if len(digits) <= 60 && c != '0' { // nd > DBL_DIG * 4: the rest is ignored
						nf += nz
						for range nz - 1 {
							digits = append(digits, '0')
						}
						digits = append(digits, c)
						nz = 0
					}
					i++
				}
			}
		}
	}
	e := 0
	if c == 'e' || c == 'E' {
		if len(digits) == 0 && nz == 0 && !nz0 {
			return 0, start
		}
		mark := i
		esign := false
		i++
		c = at(i)
		switch c {
		case '-':
			esign = true
			fallthrough
		case '+':
			i++
			c = at(i)
		}
		if isDigit(c) {
			for c == '0' {
				i++
				c = at(i)
			}
			if c > '0' && c <= '9' {
				s1 := i
				l := int(c - '0')
				for i++; isDigit(at(i)); i++ {
					if i-s1 <= 8 {
						l = 10*l + int(at(i)-'0')
					}
				}
				if i-s1 > 8 || l > 19999 { // so large that e might overflow
					e = 19999
				} else {
					e = l
				}
				if esign {
					e = -e
				}
			}
		} else {
			i = mark
		}
	}
	if len(digits) == 0 {
		if nz == 0 && !nz0 {
			return 0, start
		}
		return signed(0), i
	}
	// The digits are correctly rounded, as dtoa's bignum loop does.
	v, _ := strconv.ParseFloat(string(digits)+"e"+strconv.Itoa(e-nf), 64)
	return signed(v), i
}

// strtodHex is strtod's hex branch from the x of "0x": the value, the
// index after it, and false where strtod gives up (ret0). It sums the
// digits in float64 as dtoa does, so a long mantissa rounds as Ruby's does.
func strtodHex(s string, x int) (float64, int, bool) {
	at := func(i int) byte { return byteAt(s, i) }
	adj, aadj := 0.0, 1.0
	nd0 := -4
	i := x + 1
	c := at(i)
	if c == 0 || hexVal(c) < 0 && c != '.' {
		return 0, 0, false
	}
	digit := hexVal(c) >= 0
	if c == '0' {
		for i++; at(i) == '0'; i++ {
		}
		if at(i) == 0 {
			return 0, i, true
		}
		digit = hexVal(at(i)) >= 0
	}
	if digit {
		for {
			adj += aadj * float64(hexVal(at(i)))
			nd0 += 4
			aadj /= 16
			if i++; at(i) == 0 || hexVal(at(i)) < 0 {
				break
			}
		}
	}
	if at(i) == '.' {
		if i++; at(i) != 0 && hexVal(at(i)) >= 0 {
			if nd0 < 0 {
				for ; at(i) == '0'; i++ {
					nd0 -= 4
				}
			}
			for ; at(i) != 0 && hexVal(at(i)) >= 0; i++ {
				adj += aadj * float64(hexVal(at(i)))
				if aadj /= 16; aadj == 0 {
					for i++; at(i) != 0 && hexVal(at(i)) >= 0; i++ {
					}
					break
				}
			}
		}
	}
	if c := at(i); c == 'P' || c == 'p' {
		i++
		dsign := 0x2C - int(at(i)) // +: 2B, -: 2D
		if dsign == 1 || dsign == -1 {
			i++
		} else {
			dsign = 1
		}
		c = at(i)
		if !isDigit(c) {
			return 0, 0, false
		}
		nd := 0
		for {
			nd = nd*10 + int(c-'0')
			i++
			c = at(i)
			if nd+dsign*nd0 > 2095 {
				for isDigit(c) {
					i++
					c = at(i)
				}
				break
			}
			if !isDigit(c) {
				break
			}
		}
		nd0 += nd * dsign
	}
	return math.Ldexp(adj, nd0), i, true
}

// KernelInteger is Kernel#Integer(s, exception: false) on a String: false where
// Ruby returns nil. It ports rb_int_parse_cstr (bignum.c) with base 0:
// surrounding whitespace, a sign, the 0x, 0b, 0o and 0d prefixes, a
// leading 0 for octal ("010" is 8, "08" is refused), one underscore between
// digits, and bignums. s is read as Ruby's string memory, NUL-terminated:
// an embedded NUL ends the digits after an underscore ("1_2\x00" is 12).
func KernelInteger(s string) (*big.Int, bool) {
	at := func(i int) byte { return byteAt(s, i) }
	i, n := 0, len(s)
	adv := func(k int) bool {
		if n > 0 && n <= k {
			return false
		}
		i += k
		n -= k
		return true
	}
	negative := false
	if n != 0 {
		for isSpace(at(i)) {
			if !adv(1) {
				return nil, false
			}
		}
		switch at(i) {
		case '+':
			if !adv(1) {
				return nil, false
			}
		case '-':
			if !adv(1) {
				return nil, false
			}
			negative = true
		}
	}
	base := 10
	if at(i) == '0' && n > 1 {
		prefixed := true
		switch at(i + 1) {
		case 'x', 'X':
			base = 16
		case 'b', 'B':
			base = 2
		case 'o', 'O':
			base = 8
		case 'd', 'D':
			base = 10
		default:
			base, prefixed = 8, false
		}
		if prefixed && !adv(2) {
			return nil, false
		}
	}
	if n == 0 {
		return nil, false
	}
	if at(i) == '0' && n != 1 { // squeeze preceding 0s
		us := 0
		end := i + n
		var c byte
		for {
			i++
			c = at(i)
			if c != '0' && c != '_' {
				break
			}
			if c == '_' {
				if us++; us >= 2 {
					break
				}
			} else {
				us = 0
			}
			if i == end {
				break
			}
		}
		if c == 0 || isSpace(c) {
			i--
		}
		n = end - i
	}
	if d := digitVal(at(i)); d < 0 || d >= base {
		return nil, false
	}
	// ruby_scan_digits; the bignum scan when an underscore follows or the
	// digits overflow an unsigned long. The two treat a NUL differently.
	end := i
	for k := n; k > 0; k-- {
		if d := digitVal(at(end)); d < 0 || d >= base {
			break
		}
		end++
	}
	v := bigOf(s[i:end], base, negative)
	if at(end) == '_' || v.BitLen() > 64 {
		return bigScan(s, i, n, base, negative)
	}
	for ; end < i+n; end++ {
		if !isSpace(at(end)) {
			return nil, false // trailing garbage
		}
	}
	return v, true
}

// bigScan is str2big_scan_digits with badcheck, then the value.
func bigScan(s string, i, n, base int, negative bool) (*big.Int, bool) {
	at := func(k int) byte { return byteAt(s, k) }
	if at(i) == '_' {
		return nil, false
	}
	var digits []byte
	underscore := false
	k := i
	for {
		c := at(k)
		k++
		if c == 0 {
			break
		}
		if c == '_' {
			if underscore {
				return nil, false
			}
			underscore = true
		} else if d := digitVal(c); d < 0 || d >= base {
			break
		} else {
			underscore = false
			digits = append(digits, c)
		}
		if n--; n == 0 {
			break
		}
	}
	if underscore {
		return nil, false
	}
	if n != 0 {
		k--
		for at(k) != 0 && isSpace(at(k)) {
			k++
			if n--; n == 0 {
				break
			}
		}
		if n != 0 && at(k) != 0 {
			return nil, false
		}
	}
	return bigOf(string(digits), base, negative), true
}

func bigOf(digits string, base int, negative bool) *big.Int {
	v, _ := new(big.Int).SetString(digits, base)
	if negative {
		v.Neg(v)
	}
	return v
}

// ToF is Integer#to_f, and the conversion Float * Integer and Float /
// Integer make: the nearest float64, ties to even, ±Inf past the range
// (checked against Ruby's big2dbl on 3,000 random bignums).
func ToF(x *big.Int) float64 {
	f, _ := new(big.Float).SetInt(x).Float64()
	return f
}

func byteAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// isSpace is Ruby's ISSPACE: ASCII whitespace, \v included.
func isSpace(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isDigitIn is Ruby's is_digit_char: a digit, or a letter, below base.
func isDigitIn(c byte, base int) bool { d := digitVal(c); return d >= 0 && d < base }

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func hexVal(c byte) int {
	switch {
	case isDigit(c):
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// digitVal is ruby_digit36_to_number_table.
func digitVal(c byte) int {
	switch {
	case isDigit(c):
		return int(c - '0')
	case c >= 'a' && c <= 'z':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'Z':
		return int(c-'A') + 10
	}
	return -1
}
