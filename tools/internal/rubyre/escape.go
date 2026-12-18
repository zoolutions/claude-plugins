package rubyre

// member is one thing a class or an escape can be: a character, or a set
// of them (\w, \p{L}, [:alpha:]).
type member struct {
	r     rune
	set   charset
	isSet bool
	raw   bool // a plain character, not an escape
}

// escape reads what follows a backslash outside a class.
func (p *parser) escape(f flags) node {
	if p.eof() {
		p.fail("too short escape sequence")
	}
	switch r := p.peek(); r {
	case 'b', 'B', 'A', 'z', 'Z':
		p.next()
		if r == 'z' || r == 'Z' {
			p.endAnch = true
		}
		if r != 'A' {
		}
		return anchorNode{kind: r}
	case 'k':
		if p.peekAt(1) == '<' || p.peekAt(1) == '\'' {
			p.next()
			p.namedRef()
		}
		// Otherwise Ruby reads \k as a plain k: rejected below as an escaped letter.
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		p.next()
		if isDigit(p.peek()) {
			p.reject("octal escape or multi-digit backreference")
		}
		// Onigmo's backreferences have quirks of their own: after one
		// that matched nothing, \b and \B answer the other way round.
		p.reject("backreference")
	}
	m := p.escapeMember(f, false)
	if m.isSet {
		return classNode{set: m.set, fold: f.i} // \w, \p{L} and the like do not fold
	}
	if f.i && m.r >= 0x80 {
		p.reject("non-ASCII literal under (?i)")
	}
	p.noteFold(f, m.r|0x20 == 's' || m.r|0x20 == 'k')
	return litNode{r: m.r, fold: f.i}
}

// closeAhead reports whether another "]" follows the one here; Onigmo
// counts an escaped one too.
func (p *parser) closeAhead() bool {
	for _, r := range p.src[p.pos+1:] {
		if r == ']' {
			return true
		}
	}
	return false
}

// rangeDash reports whether a "-" here makes a range: not before "]", the
// end, or "&&" (Onigmo reads the "-" as itself there).
func (p *parser) rangeDash() bool {
	next := p.peekAt(1)
	return p.peek() == '-' && next != ']' && next != -1 && !(next == '&' && p.peekAt(2) == '&')
}

// namedRef reads \k<name> or \k'name' and rejects it, as a backreference.
func (p *parser) namedRef() {
	close := map[rune]rune{'<': '>', '\'': '\''}[p.next()]
	start := p.pos
	for !p.eof() && p.peek() != close {
		p.next()
	}
	name := string(p.src[start:p.pos])
	switch {
	case p.eof() && name != "":
		p.fail("invalid group name <" + name + ">")
	case name == "":
		p.fail("group name is empty")
	}
	p.next()
	p.reject("backreference")
}

// escapeMember reads an escape that stands for a character or a set, in a
// class or out; anchors and backreferences are read by the caller.
func (p *parser) escapeMember(f flags, inClass bool) member {
	r := p.next()
	switch r {
	case 't':
		return member{r: '\t'}
	case 'n':
		return member{r: '\n'}
	case 'r':
		return member{r: '\r'}
	case 'f':
		return member{r: '\f'}
	case 'v':
		return member{r: '\v'}
	case 'a':
		return member{r: 7}
	case 'e':
		return member{r: 0x1b}
	case 'b':
		if inClass {
			return member{r: '\b'}
		}
	case 'x':
		return member{r: p.hex()}
	case 'u':
		return member{r: p.unicode()}
	case 'w', 'W', 'd', 'D', 's', 'S', 'h', 'H':
		set := map[rune]charset{'w': asciiWord, 'd': asciiDigit, 's': asciiSpace, 'h': asciiHex}[r|0x20]
		if r < 'a' {
			set = set.negate()
		}
		return member{set: set, isSet: true}
	case 'p', 'P':
		return member{set: p.property(r == 'P', f), isSet: true}
	case 'g':
		p.reject("subexpression call")
	case 'K':
		p.reject("keep")
	case 'R', 'X', 'N', 'O':
		p.reject("linebreak, grapheme, \\N or \\O escape")
	case 'G':
		p.reject("search-start anchor")
	case 'c', 'C', 'M':
		p.reject("control or meta escape")
	case '0':
		p.reject("octal escape or multi-digit backreference")
	}
	if r < 0x80 && !isWordRune(r) {
		return member{r: r} // escaped punctuation, a space or a control character: itself
	}
	p.pos--
	p.reject("escaped letter, digit or non-ASCII character Ruby reads as itself")
	return member{}
}

func isWordRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || isDigit(r) || r == '_'
}

func hexValue(r rune) int {
	switch {
	case isDigit(r):
		return int(r - '0')
	case r >= 'a' && r <= 'f':
		return int(r-'a') + 10
	case r >= 'A' && r <= 'F':
		return int(r-'A') + 10
	}
	return -1
}

// hex reads \xH or \xHH; above 0x7F is a byte that is no UTF-8 character.
func (p *parser) hex() rune {
	v, n := 0, 0
	for n < 2 && hexValue(p.peek()) >= 0 {
		v = v*16 + hexValue(p.next())
		n++
	}
	if n == 0 {
		p.fail("invalid hex escape")
	}
	if v >= 0x80 {
		p.fail("invalid multibyte escape")
	}
	return rune(v)
}

// unicode reads \uHHHH.
func (p *parser) unicode() rune {
	if p.peek() == '{' {
		p.reject("\\u{...} escape")
	}
	v := 0
	for range 4 {
		h := hexValue(p.peek())
		if h < 0 {
			p.fail("invalid Unicode escape")
		}
		p.next()
		v = v*16 + h
	}
	if v >= 0xD800 && v <= 0xDFFF {
		p.fail("invalid Unicode range")
	}
	return rune(v)
}

// propertyNames are the \p{...} names read from classes_data.go, spelled
// exactly so.
var propertyNames = map[string]bool{}

func init() {
	for key := range classData {
		if len(key) > 3 && key[:3] == `\p{` {
			propertyNames[key[3:len(key)-1]] = true
		}
	}
}

// property reads \p{Name}, \p{^Name} or \P{Name} after the p or P.
func (p *parser) property(negated bool, f flags) charset {
	if p.peek() != '{' {
		p.reject("property without braces")
	}
	p.next()
	if p.peek() == '^' {
		p.next()
		negated = !negated
	}
	start := p.pos
	for !p.eof() && p.peek() != '}' {
		p.next()
	}
	name := string(p.src[start:p.pos])
	if p.eof() {
		p.fail("invalid character property name {" + name + "}")
	}
	p.next()
	if !propertyNames[name] {
		p.reject("property name")
	}
	if f.i {
		p.reject("non-ASCII class member, property or POSIX bracket under (?i)")
	}
	set, _ := table(`\p{` + name + `}`)
	if negated {
		set = set.negate()
	}
	return set
}

// class reads a bracket expression after its '['; it returns the set, folded
// and negated as Ruby applies (?i) and ^: the explicit characters fold, \w
// and the like do not, and the negation comes last.
func (p *parser) class(f flags) (charset, bool) {
	p.depth++
	if p.depth > maxDepth {
		p.reject("nesting deeper than 200")
	}
	defer func() { p.depth-- }()
	negated := false
	if p.peek() == '^' {
		p.next()
		negated = true
	}
	if p.peek() == ']' && !p.closeAhead() {
		p.fail("empty char-class") // a leading "]" is a member only when another closes the class
	}
	var explicit, sets charset
	first := true
	// pending is the member a "-" after a nested class ranges from, as
	// Onigmo keeps it across the nested class: [a[x]-z] holds a-z.
	const none, char, set = 0, 1, 2
	pending, pendingRune := none, rune(0)
	for {
		if p.eof() {
			p.fail("premature end of char-class")
		}
		r := p.peek()
		switch {
		case r == ']' && !first:
			p.next()
			if f.i {
				if !explicit.ascii() {
					p.reject("non-ASCII class member, property or POSIX bracket under (?i)")
				}
				explicit = explicit.fold()
			}
			set := union(explicit, sets)
			if negated {
				set = set.negate()
			}
			if f.i {
				for _, m := range multiFolds {
					for _, s := range m {
						if set.has(s.lo) {
							p.reject("class holding ß or a ligature under (?i)")
						}
					}
				}
			}
			return set, true
		case r == '[':
			if p.peekAt(1) == ':' {
				sets = union(sets, p.posix(f))
				pending = set
				if p.rangeDash() {
					p.fail("unmatched range specifier in char-class")
				}
				break
			}
			p.next()
			nested, _ := p.class(f)
			sets = union(sets, nested)
			if !p.rangeDash() || pending == none {
				break // a literal "-" follows, if any
			}
			if pending == set {
				p.fail("unmatched range specifier in char-class")
			}
			p.next()
			if p.peek() == '[' {
				p.reject("\"-\" before a nested class") // [a[x]-[y]]: Onigmo's own reading
			}
			hi := p.classMember(f)
			if hi.isSet {
				p.fail("char-class value at end of range")
			}
			if hi.r < pendingRune {
				p.fail("empty range in char class")
			}
			explicit = explicit.add(pendingRune, hi.r)
			pending = none
		case r == '&' && p.peekAt(1) == '&':
			p.reject("class intersection")
		default:
			m := p.classMember(f)
			if m.isSet {
				if p.rangeDash() {
					p.fail("unmatched range specifier in char-class")
				}
				sets = union(sets, m.set)
				pending = set
				break
			}
			if p.rangeDash() {
				p.next()
				if p.peek() == '[' && p.peekAt(1) == ':' {
					p.fail("char-class value at end of range")
				}
				if p.peek() == '[' {
					p.reject("\"-\" before a nested class") // Ruby reads [a-[y]] its own way
				}
				hi := p.classMember(f)
				if hi.isSet {
					p.fail("char-class value at end of range")
				}
				if hi.r < m.r {
					p.fail("empty range in char class")
				}
				explicit = explicit.add(m.r, hi.r)
				pending = none
				break
			}
			explicit = explicit.add(m.r, m.r)
			pending, pendingRune = char, m.r
		}
		first = false
	}
}

func (p *parser) classMember(f flags) member {
	r := p.next()
	if r == '\\' {
		if p.eof() {
			p.fail("premature end of char-class")
		}
		return p.escapeMember(f, true)
	}
	return member{r: r, raw: true}
}

var posixNames = map[string]bool{"alpha": true, "digit": true, "alnum": true, "upper": true, "lower": true,
	"space": true, "punct": true, "xdigit": true, "word": true, "blank": true, "cntrl": true, "graph": true, "print": true}

// posix reads [:name:] or [:^name:] at its '['.
func (p *parser) posix(f flags) charset {
	start := p.pos
	p.pos += 2
	negated := false
	if p.peek() == '^' {
		p.next()
		negated = true
	}
	nameStart := p.pos
	for !p.eof() && p.peek() != ':' && p.peek() != ']' {
		p.next()
	}
	if p.peek() != ':' || p.peekAt(1) != ']' {
		p.pos = start
		p.reject("\"[:\" that is not a POSIX bracket") // Onigmo reads it as a nested class
	}
	name := string(p.src[nameStart:p.pos])
	p.pos += 2
	if !posixNames[name] {
		p.fail("invalid POSIX bracket type")
	}
	if f.i {
		p.reject("non-ASCII class member, property or POSIX bracket under (?i)")
	}
	set, _ := table("[:" + name + ":]")
	if negated {
		set = set.negate()
	}
	return set
}
