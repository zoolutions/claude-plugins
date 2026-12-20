package rubyre

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// The parsed pattern.
type node interface{}

type (
	// litNode is one character. raw: written as itself, not as an escape;
	// only raw characters under (?i) fold in pairs (ss matches ß).
	litNode struct {
		r         rune
		fold, raw bool
	}
	classNode struct {
		set  charset
		fold bool // parsed under (?i)
		any  bool // ".", with or without (?m)
	}
	anchorNode struct{ kind rune } // ^ $ A z Z b B
	groupNode  struct {
		kind  groupKind
		name  string
		index int // a numbered capture's number
		child node
	}
	repeatNode struct {
		child    node
		min, max int // max -1: no upper bound
		lazy     bool
	}
	concatNode []node
	altNode    []node
)

type groupKind int

const (
	nonCapture groupKind = iota
	capture
	named
	atomic
	ahead
	notAhead
	behind
	notBehind
)

type flags struct{ i, m, x bool }

const (
	maxDepth  = 200
	maxRepeat = 100000 // Onigmo's ONIG_MAX_REPEAT_NUM
)

type parser struct {
	src     []rune
	pos     int
	depth   int
	groups  int // numbered captures opened
	defined map[string]bool
	named   bool // a named group exists: plain groups do not capture
	foldSK  bool // a character folded under (?i) that matches ſ or K
	endAnch bool // \z or \Z
}

// fail stops the parse with Ruby's own error: the pattern is invalid there too.
func (p *parser) fail(msg string) { panic(&Error{Msg: msg}) }

// reject stops the parse on a construct Ruby accepts and this package does not reproduce.
func (p *parser) reject(construct string) {
	panic(unsupported(construct, "at offset "+strconv.Itoa(p.pos)))
}

func (p *parser) eof() bool { return p.pos >= len(p.src) }

func (p *parser) peek() rune {
	if p.eof() {
		return -1
	}
	return p.src[p.pos]
}

func (p *parser) peekAt(n int) rune {
	if p.pos+n >= len(p.src) {
		return -1
	}
	return p.src[p.pos+n]
}

func (p *parser) next() rune {
	r := p.peek()
	p.pos++
	return r
}

func parse(pattern string) (tree node, named bool, err error) {
	if !utf8.ValidString(pattern) {
		return nil, false, &Error{Msg: "invalid multibyte character"}
	}
	p := &parser{src: []rune(pattern), defined: map[string]bool{}}
	if trailing := len(pattern) - len(strings.TrimRight(pattern, "\\")); trailing%2 == 1 {
		// Ruby reads escapes before Onigmo sees the pattern.
		return nil, false, &Error{Msg: "too short escape sequence"}
	}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(*Error)
			if !ok {
				panic(r)
			}
			tree, named, err = nil, false, e
		}
	}()
	tree = p.alternation(flags{})
	if !p.eof() { // a ')' with nothing open
		p.fail("unmatched close parenthesis")
	}
	p.checkFoldDistance(tree)
	p.checkPossessive(tree)
	p.checkEmptyLoops(tree)
	if p.foldSK && p.endAnch {
		// Onigmo's end-anchor search starts one byte per folded s or k
		// before the end, so (?i)s\z misses "ſ" (two bytes) and K.
		p.reject("(?i) s or k with \\z or \\Z")
	}
	return tree, p.named, nil
}

// alternation reads branches up to a ')' or the end.
func (p *parser) alternation(f flags) node {
	var branches altNode
	for {
		seq, done := p.sequence(f)
		branches = append(branches, seq)
		if done || p.peek() != '|' {
			break
		}
		p.next()
	}
	if len(branches) == 1 {
		return branches[0]
	}
	return branches
}

// skipSpace skips (?x)'s white space and # comments; \v is not white space there.
func (p *parser) skipSpace(f flags) {
	for f.x && !p.eof() {
		switch p.peek() {
		case ' ', '\t', '\n', '\f', '\r':
			p.next()
		case '#':
			for !p.eof() && p.peek() != '\n' {
				p.next()
			}
		default:
			return
		}
	}
}

// sequence reads one branch. An isolated option group, (?i), applies to
// the rest of the enclosing group, its later branches included (Onigmo
// reads a(?i)b|c as a(?i:b|c)), so it ends the alternation: done.
func (p *parser) sequence(f flags) (node concatNode, done bool) {
	seq := concatNode{}
	defer func() { p.checkPairs(node); p.checkDotStar(node) }()
	for {
		p.skipSpace(f)
		if p.eof() || p.peek() == '|' || p.peek() == ')' {
			return seq, false
		}
		atom, isolated := p.atom(&f)
		if isolated != nil {
			rest := p.alternation(*isolated)
			seq = append(seq, groupNode{kind: nonCapture, child: rest})
			return seq, true
		}
		if atom == nil { // a comment: a quantifier after it binds to what precedes it
			p.skipSpace(f)
			if n := len(seq); n > 0 && p.quantifierNext() {
				seq[n-1] = p.quantifiers(f, seq[n-1])
			}
			continue
		}
		seq = append(seq, p.quantifiers(f, atom))
	}
}

// quantifiers reads every quantifier after an atom: a{2}+ is (?:a{2})+,
// a{2}? is (?:a{2})? (a fixed interval is greedy only), a{2,3}? is lazy,
// and a++, a*+, a?+ are possessive.
func (p *parser) quantifiers(f flags, atom node) node {
	for {
		for before := -1; before != p.pos; {
			before = p.pos
			p.skipSpace(f)
			p.skipComments()
		}
		start := p.pos
		var min, max int
		fixed := false
		switch p.peek() {
		case '*':
			min, max = 0, -1
			p.next()
		case '+':
			min, max = 1, -1
			p.next()
		case '?':
			min, max = 0, 1
			p.next()
		case '{':
			lo, hi, ok := p.interval()
			if !ok {
				if f.x {
					p.reject("invalid interval under (?x)")
				}
				return atom
			}
			min, max, fixed = lo, hi, lo == hi && !p.intervalHadComma(start)
		default:
			return atom
		}
		p.quantifiable(atom)
		if (min >= 2 || min == 1 && max == 1) && foldsInPairs(atom) {
			// Onigmo spells (?i)s{2} out as "ss", which matches ß, and joins
			// s{1} to the string before it: (?i)ss{1} matches ß too. A {0}
			// spells nothing.
			p.reject("repeat of s, t, f, i or l under (?i)")
		}
		lazy := false
		p.skipComments()
		if p.src[start] != '{' {
			switch p.peek() {
			case '?':
				p.next()
				lazy = true
			case '+':
				p.reject("possessive quantifier")
			}
		} else if !fixed && p.peek() == '?' {
			p.next()
			lazy = true
		}
		p.skipComments()
		if lazy && p.peek() == '+' {
			p.reject("possessive quantifier")
		}
		atom = repeatNode{child: atom, min: min, max: max, lazy: lazy}
	}
}

// comment reads the rest of a (?#...) comment.
func (p *parser) comment() {
	for !p.eof() && p.peek() != ')' {
		if p.next() == '\\' {
			p.reject("comment with a backslash")
		}
	}
	if p.eof() {
		p.fail("end pattern in group")
	}
	p.next()
}

// skipComments reads the (?#...) comments here: Onigmo reads a
// quantifier, or its lazy "?", across them.
func (p *parser) skipComments() {
	for p.peek() == '(' && p.peekAt(1) == '?' && p.peekAt(2) == '#' {
		p.pos += 3
		p.comment()
	}
}

// quantifierNext reports whether a quantifier starts here.
func (p *parser) quantifierNext() bool {
	switch p.peek() {
	case '*', '+', '?':
		return true
	case '{':
		save := p.pos
		_, _, ok := p.interval()
		p.pos = save
		return ok
	}
	return false
}

func (p *parser) intervalHadComma(start int) bool {
	for i := start; i < p.pos; i++ {
		if p.src[i] == ',' {
			return true
		}
	}
	return false
}

// quantifiable rejects a quantifier on what has no width.
func (p *parser) quantifiable(atom node) {
	switch a := atom.(type) {
	case anchorNode:
		p.reject("quantified anchor or look-around")
	case groupNode:
		if a.kind >= ahead {
			p.reject("quantified anchor or look-around")
		}
	}
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

// interval reads {n}, {n,}, {,m} or {n,m} at '{' and consumes it; anything
// else is no interval (a literal brace) and consumes nothing.
func (p *parser) interval() (lo, hi int, ok bool) {
	i := p.pos + 1
	num := func() (int, bool) {
		start := i
		for i < len(p.src) && isDigit(p.src[i]) {
			i++
		}
		if i == start {
			return 0, false
		}
		v, err := strconv.Atoi(string(p.src[start:i]))
		if err != nil || v > maxRepeat {
			p.pos = i
			p.fail("too big number for repeat range")
		}
		return v, true
	}
	low, hasLow := num()
	hi, hasHi, comma := low, false, false
	if i < len(p.src) && p.src[i] == ',' {
		comma = true
		i++
		hi, hasHi = num()
	}
	if i >= len(p.src) || p.src[i] != '}' || !hasLow && (!comma || !hasHi) {
		return 0, 0, false
	}
	switch {
	case !comma:
		hi = low
	case !hasHi:
		hi = -1
	}
	if hi >= 0 && hi < low {
		p.pos = i
		p.fail("upper is smaller than lower in repeat range")
	}
	p.pos = i + 1
	return low, hi, true
}

// atom reads one atom. A comment returns nil; an isolated option group
// returns the flags for the rest.
func (p *parser) atom(f *flags) (node, *flags) {
	r := p.next()
	switch r {
	case '(':
		return p.group(*f)
	case '[':
		set, _ := p.class(*f)
		p.noteFold(*f, set.has(0x17F) || set.has(0x212A))
		return classNode{set: set, fold: f.i}, nil
	case '.':
		if f.m {
			return classNode{set: charset{{0, utf8.MaxRune}}, any: true}, nil
		}
		return classNode{set: newline.negate(), any: true}, nil
	case '^', '$':
		return anchorNode{kind: r}, nil
	case '\\':
		return p.escape(*f), nil
	case '*', '+', '?':
		p.fail("target of repeat operator is not specified")
	case '{':
		p.pos--
		if _, _, ok := p.interval(); ok {
			p.fail("target of repeat operator is not specified")
		}
		if f.x {
			p.reject("invalid interval under (?x)")
		}
		p.pos++
	}
	return p.literal(r, *f), nil
}

func (p *parser) literal(r rune, f flags) node {
	if f.i && r >= 0x80 {
		p.reject("non-ASCII literal under (?i)")
	}
	p.noteFold(f, r|0x20 == 's' || r|0x20 == 'k')
	return litNode{r: r, fold: f.i, raw: true}
}

// noteFold records a character (?i) lets match ſ or K.
func (p *parser) noteFold(f flags, sk bool) {
	if f.i && sk {
		p.foldSK = true
	}
}

// group reads what follows '('.
func (p *parser) group(f flags) (node, *flags) {
	p.depth++
	if p.depth > maxDepth {
		p.reject("nesting deeper than 200")
	}
	defer func() { p.depth-- }()
	if p.peek() == '(' && p.peekAt(1) == '?' && p.peekAt(2) == '#' {
		save := p.pos
		p.skipComments()
		if p.peek() == '?' {
			// Onigmo reads ((?#c)?a) as (?a), an option group.
			p.reject("comment then \"?\" after an opening parenthesis")
		}
		p.pos = save
	}
	if p.peek() != '?' {
		p.groups++
		index := p.groups
		child := p.body(f)
		return groupNode{kind: capture, index: index, child: child}, nil
	}
	p.next()
	switch r := p.next(); r {
	case ':':
		return groupNode{kind: nonCapture, child: p.body(f)}, nil
	case '=':
		return groupNode{kind: ahead, child: p.body(f)}, nil
	case '!':
		return groupNode{kind: notAhead, child: p.body(f)}, nil
	case '>':
		return groupNode{kind: atomic, child: p.body(f)}, nil
	case '#':
		p.comment()
		return nil, nil
	case '~':
		p.reject("absence operator")
	case '(':
		p.reject("conditional group")
	case '<':
		switch p.peek() {
		case '=':
			p.next()
			return p.lookbehind(behind, f), nil
		case '!':
			p.next()
			return p.lookbehind(notBehind, f), nil
		}
		return p.namedGroup('>', f), nil
	case '\'':
		return p.namedGroup('\'', f), nil
	case 'i', 'm', 'x', '-', 'a', 'd', 'u':
		p.pos--
		return p.options(f)
	case -1:
		p.fail("end pattern in group")
	}
	p.fail("undefined group option")
	return nil, nil
}

// body reads a group's alternation and its ')'.
func (p *parser) body(f flags) node {
	child := p.alternation(f)
	if p.peek() != ')' {
		p.fail("end pattern with unmatched parenthesis")
	}
	p.next()
	return child
}

func (p *parser) namedGroup(close rune, f flags) node {
	start := p.pos
	// Onigmo refuses a name that starts with a digit or "-", and one with a
	// ")" past its first character, which it reads to the pattern's end.
	bad := !p.eof() && (isDigit(p.peek()) || p.peek() == '-')
	paren := false
	for !p.eof() && (paren || p.peek() != close) {
		if p.next() == ')' && p.pos-1 > start {
			paren = true
		}
	}
	name := string(p.src[start:p.pos])
	switch {
	case paren:
		p.fail("invalid group name <" + name + ">")
	case p.eof() && name == "" && close == '\'':
		p.fail("group name is empty")
	case p.eof() && name == "":
		p.fail("end pattern with unmatched parenthesis")
	case p.eof():
		p.fail("invalid group name <" + name + ">")
	}
	p.next()
	switch {
	case name == "":
		p.fail("group name is empty")
	case bad:
		p.fail("invalid group name <" + name + ">")
	}
	for _, r := range name {
		if r >= 0x80 {
			p.reject("duplicate or non-ASCII group name")
		}
	}
	if p.defined[name] {
		p.reject("duplicate or non-ASCII group name")
	}
	p.defined[name] = true
	p.named = true
	child := p.body(f)
	return groupNode{kind: named, name: name, child: child}
}

// options reads (?imx-imx) or (?imx-imx:...).
func (p *parser) options(f flags) (node, *flags) {
	before := f
	on := true
	letters := 0
	for {
		r := p.next()
		switch r {
		case 'i':
			f.i = on
		case 'm':
			f.m = on
		case 'x':
			f.x = on
		case 'a', 'd', 'u':
			p.reject("charset option")
		case '-':
			on = false
			continue
		case ')':
			if letters == 0 && on {
				p.fail("undefined group option")
			}
			if p.depth > 1 && f.x != before.x {
				// Onigmo still reads "#" as a comment after the group ends.
				p.reject("isolated (?x) or (?-x) inside a group")
			}
			return nil, &f
		case ':':
			return groupNode{kind: nonCapture, child: p.body(f)}, nil
		case -1:
			p.fail("end pattern in group")
		default:
			p.fail("undefined group option")
		}
		letters++
	}
}
