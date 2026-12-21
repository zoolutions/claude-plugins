package rubyish

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// FNMatch is File.fnmatch?(pattern, path, File::FNM_PATHNAME |
// File::FNM_EXTGLOB | File::FNM_DOTMATCH), ported from Ruby 3.4's dir.c
// (ruby_brace_expand, fnmatch, fnmatch_helper, bracket) for these flags only:
// braces expand first, nested, and an unbalanced "{" matches nothing; "**/"
// spans any number of whole directories, zero included, and is "*"
// elsewhere; "*", "?" and "[...]" never match "/"; "[!a]" and "[^a]" negate;
// a backslash escapes; a leading dot needs no dot in the pattern.
//
// Both are byte strings, stepped a UTF-8 character at a time (an invalid
// byte is one step), as Ruby steps a UTF-8 string. It fails where Ruby
// raises: a NUL in either, or a range in brackets tried against an invalid
// byte of the path.
func FNMatch(pattern, path string) (bool, error) {
	if strings.IndexByte(pattern, 0) >= 0 {
		return false, errors.New("string contains null byte")
	}
	if strings.IndexByte(path, 0) >= 0 {
		return false, errors.New("path name contains null byte")
	}
	m := &fnm{path: path}
	ok := m.braces(pattern)
	return ok, m.err
}

type fnm struct {
	path string
	err  error
}

// at is the byte at i, or 0 past the end: the C strings' terminator.
func at(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// mbclen is rb_enc_mbclen: a valid character's length, else 1.
func mbclen(s string, i int) int {
	r, n := utf8.DecodeRuneInString(s[i:])
	if r == utf8.RuneError && n <= 1 {
		return 1
	}
	return n
}

// braces is ruby_brace_expand with fnmatch_brace as its callback: true
// when an expansion matches.
func (m *fnm) braces(str string) bool {
	lbrace, rbrace := -1, -1
	nest := 0
	for p := 0; p < len(str); {
		if str[p] == '{' {
			if nest == 0 {
				lbrace = p
			}
			nest++
		}
		if str[p] == '}' && lbrace >= 0 {
			nest--
			if nest == 0 {
				rbrace = p
				break
			}
		}
		if str[p] == '\\' {
			p++
			if p >= len(str) {
				break
			}
		}
		p += mbclen(str, p)
	}
	switch {
	case lbrace >= 0 && rbrace >= 0:
		prefix, rest := str[:lbrace], str[rbrace+1:]
		for p := lbrace; p < rbrace; {
			p++
			t := p
			nest = 0
			for p < rbrace && !(str[p] == ',' && nest == 0) {
				if str[p] == '{' {
					nest++
				}
				if str[p] == '}' {
					nest--
				}
				if str[p] == '\\' {
					p++
					if p == rbrace {
						break
					}
				}
				p += mbclen(str, p)
			}
			if m.braces(prefix+str[t:p]+rest) || m.err != nil {
				return m.err == nil
			}
		}
		return false
	case lbrace < 0 && rbrace < 0:
		return m.fnmatch(str)
	}
	return false
}

// fnmatch is dir.c's fnmatch under FNM_PATHNAME: segment by segment, with
// "**/" retried at each later directory.
func (m *fnm) fnmatch(pat string) bool {
	s := m.path
	p, si := 0, 0
	ptmp, stmp := -1, -1
	for {
		if at(pat, p) == '*' && at(pat, p+1) == '*' && at(pat, p+2) == '/' {
			for at(pat, p) == '*' && at(pat, p+1) == '*' && at(pat, p+2) == '/' {
				p += 3
			}
			ptmp, stmp = p, si
		}
		np, ns, ok := m.helper(pat, p, si)
		if m.err != nil {
			return false
		}
		if ok {
			p, si = np, ns
			for at(s, si) != 0 && at(s, si) != '/' {
				si += mbclen(s, si)
			}
			if at(pat, p) != 0 && at(s, si) != 0 {
				p++
				si++
				continue
			}
			if at(pat, p) == 0 && at(s, si) == 0 {
				return true
			}
		}
		if ptmp >= 0 && stmp >= 0 {
			for at(s, stmp) != 0 && at(s, stmp) != '/' {
				stmp += mbclen(s, stmp)
			}
			if at(s, stmp) != 0 {
				p = ptmp
				stmp++
				si = stmp
				continue
			}
		}
		return false
	}
}

func unescape(pat string, p int) int {
	if at(pat, p) == '\\' {
		return p + 1
	}
	return p
}

func isEnd(s string, i int) bool { c := at(s, i); return c == 0 || c == '/' }

// helper is fnmatch_helper: one path segment; it returns where the pattern
// and the path stopped.
func (m *fnm) helper(pat string, p, si int) (int, int, bool) {
	s := m.path
	ptmp, stmp := -1, -1
	for {
		switch at(pat, p) {
		case '*':
			for at(pat, p) == '*' {
				p++
			}
			if isEnd(pat, unescape(pat, p)) {
				return unescape(pat, p), si, true
			}
			if isEnd(s, si) {
				return p, si, false
			}
			ptmp, stmp = p, si
			continue
		case '?':
			if isEnd(s, si) {
				return p, si, false
			}
			p++
			si += mbclen(s, si)
			continue
		case '[':
			if isEnd(s, si) {
				return p, si, false
			}
			t, ok := m.bracket(pat, p+1, si)
			if m.err != nil {
				return p, si, false
			}
			if ok {
				p = t
				si += mbclen(s, si)
				continue
			}
			goto failed
		}
		p = unescape(pat, p)
		if isEnd(s, si) {
			return p, si, isEnd(pat, p)
		}
		if isEnd(pat, p) {
			goto failed
		}
		{
			r, n := utf8.DecodeRuneInString(pat[p:])
			if r == utf8.RuneError && n <= 1 {
				goto failed
			}
			if n <= len(s)-si && pat[p:p+n] == s[si:si+n] {
				p += n
				si += n
				continue
			}
		}
	failed:
		if ptmp >= 0 && stmp >= 0 {
			p = ptmp
			stmp += mbclen(s, stmp)
			si = stmp
			continue
		}
		return p, si, false
	}
}

// codepoint is rb_enc_codepoint: the character at i, or an error for an
// invalid byte.
func (m *fnm) codepoint(s string, i int) rune {
	r, n := utf8.DecodeRuneInString(s[i:])
	if r == utf8.RuneError && n <= 1 {
		m.err = errors.New("invalid byte sequence in UTF-8")
	}
	return r
}

// bracket is dir.c's bracket: p is just past "["; it returns the position
// past "]" and whether the path's character at si is in the class.
func (m *fnm) bracket(pat string, p, si int) (int, bool) {
	s := m.path
	pend := len(pat)
	ok, not := false, false
	if p >= pend {
		return 0, false
	}
	if pat[p] == '!' || pat[p] == '^' {
		not = true
		p++
	}
	for at(pat, p) != ']' {
		t1 := p
		if at(pat, t1) == '\\' {
			t1++
		}
		if at(pat, t1) == 0 {
			return 0, false
		}
		r := mbclen(pat, t1)
		p = t1 + r
		if p >= pend {
			return 0, false
		}
		if pat[p] == '-' && at(pat, p+1) != ']' {
			t2 := p + 1
			if at(pat, t2) == '\\' {
				t2++
			}
			if at(pat, t2) == 0 {
				return 0, false
			}
			r2 := mbclen(pat, t2)
			p = t2 + r2
			if ok {
				continue
			}
			if (r <= len(s)-si && pat[t1:t1+r] == s[si:si+r]) || (r2 <= len(s)-si && pat[t2:t2+r2] == s[si:si+r2]) {
				ok = true
				continue
			}
			c1 := m.codepoint(s, si)
			if m.err != nil {
				return 0, false
			}
			if c1 < m.codepoint(pat, t1) {
				continue
			}
			if c1 > m.codepoint(pat, t2) {
				continue
			}
		} else {
			if ok {
				continue
			}
			if r <= len(s)-si && pat[t1:t1+r] == s[si:si+r] {
				ok = true
			}
			continue
		}
		ok = true
	}
	if ok == not {
		return 0, false
	}
	return p + 1, true
}
