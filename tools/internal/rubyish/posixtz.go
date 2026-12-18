package rubyish

import (
	"strconv"
	"strings"
)

// posixRule rewrites a POSIX TZ string ("std offset [dst [offset] [,rule]]")
// into one Go's parser reads as the C library does, or reports that the C
// library rejects it (and so is UTC). Each name comes back quoted, since Go
// wants three letters of an unquoted name and stops it only at a digit or
// a sign. macOS takes names of any length, quoted or not, but no sign on a
// rule's time; glibc wants three or more letters (an unquoted name letters
// only) and takes signed times.
func posixRule(s string, apple bool) (string, bool) {
	var out strings.Builder
	rest := s
	for i := 0; i < 2; i++ {
		name, after, ok := posixName(rest, apple)
		if !ok {
			return "", false
		}
		if i == 1 && name == "" && after == rest {
			break // no DST
		}
		out.WriteString("<" + name + ">")
		offset := after
		for offset != "" && strings.IndexByte("+-0123456789:", offset[0]) >= 0 {
			offset = offset[1:]
		}
		if i == 0 && offset == after {
			return "", false // standard time needs its offset
		}
		written, ok := posixOffset(after[:len(after)-len(offset)], apple)
		if !ok {
			return "", false
		}
		out.WriteString(written)
		rest = offset
		if rest == "" || rest[0] == ',' {
			break
		}
	}
	if apple && !appleRuleTimes(rest) {
		return "", false
	}
	out.WriteString(rest)
	return out.String(), true
}

// posixOffset is an offset as the C library takes it: glibc caps its
// hours at 24 ("25:30" is 24:30); macOS takes up to 167 hours as written.
func posixOffset(offset string, apple bool) (string, bool) {
	sign := strings.TrimRight(offset, "0123456789:")
	tail := strings.TrimLeft(offset[len(sign):], "0123456789")
	hours, err := strconv.Atoi(offset[len(sign) : len(offset)-len(tail)])
	switch {
	case err != nil:
		return offset, true // Go's parser rejects it, as the C library does
	case apple:
		return offset, hours <= 167
	case hours > 24:
		return sign + "24" + tail, true
	}
	return offset, true
}

// appleRuleTimes reports whether every "/time" of the rules is one macOS
// takes: unsigned, under a week (167 hours at most).
func appleRuleTimes(rules string) bool {
	for _, part := range strings.Split(rules, "/")[1:] {
		digits := len(part) - len(strings.TrimLeft(part, "0123456789"))
		if digits == 0 {
			return false
		}
		hours := 0
		for _, d := range part[:digits] {
			if hours = hours*10 + int(d-'0'); hours > 167 {
				return false
			}
		}
	}
	return true
}

// posixName reads a zone name, quoted ("<+03>") or not ("CET").
func posixName(s string, apple bool) (name, rest string, ok bool) {
	if strings.HasPrefix(s, "<") {
		end := strings.IndexByte(s, '>')
		if end < 0 {
			return "", "", false
		}
		name, rest = s[1:end], s[end+1:]
		return name, rest, apple || len(name) >= 3
	}
	end := strings.IndexFunc(s, func(r rune) bool {
		if apple {
			return strings.ContainsRune("+-,0123456789", r)
		}
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	})
	if end < 0 {
		end = len(s)
	}
	name, rest = s[:end], s[end:]
	return name, rest, apple || len(name) >= 3
}
