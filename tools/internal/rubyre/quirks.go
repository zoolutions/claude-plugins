package rubyre

import (
	"strings"
	"unicode"
)

// The checks for the Onigmo behaviours regexp2 cannot reproduce: what a
// look-behind may hold, and the (?i) and ".*" quirks the parity fuzz found.

func (p *parser) lookbehind(kind groupKind, f flags) node {
	child := p.body(f)
	branches, ok := child.(altNode)
	if !ok {
		branches = altNode{child}
	}
	for _, b := range branches {
		if _, fixed := p.width(b); !fixed {
			p.fail("invalid pattern in look-behind")
		}
	}
	return groupNode{kind: kind, child: child}
}

// width is the number of characters a look-behind branch always matches.
func (p *parser) width(n node) (int, bool) {
	switch n := n.(type) {
	case litNode, classNode:
		return 1, true
	case anchorNode:
		if n.kind == 'z' || n.kind == 'Z' {
			p.fail("invalid pattern in look-behind")
		}
		return 0, true
	case groupNode:
		switch n.kind {
		case nonCapture:
			return p.width(n.child)
		case ahead, notAhead, atomic:
			p.fail("invalid pattern in look-behind")
		}
		p.reject("capture or look-behind inside a look-behind")
	case repeatNode:
		w, ok := p.width(n.child)
		if !ok || n.min != n.max {
			return 0, false
		}
		return w * n.min, true
	case concatNode:
		total := 0
		for i, c := range n {
			if pairAt(n, i) > 0 {
				// Ruby refuses (?<=(?i)ss) and reads (?i)(?<=ss) its own way.
				p.reject("case-folded pair inside a look-behind under (?i)")
			}
			w, ok := p.width(c)
			if !ok {
				return 0, false
			}
			total += w
		}
		return total, true
	case altNode:
		first := -1
		for _, c := range n {
			w, ok := p.width(c)
			if !ok || first >= 0 && w != first {
				return 0, false
			}
			first = w
		}
		return first, true
	}
	return 0, false
}

// foldLetter is the lower-case ASCII letter n stands for under (?i): a raw
// folded literal, or a folded class of that one letter ([s], [ss], [sS]).
func foldLetter(n node) rune {
	switch n := n.(type) {
	case litNode:
		if n.fold && n.raw {
			return n.r | 0x20
		}
	case classNode:
		if !n.fold || len(n.set) == 0 {
			return 0
		}
		lo := n.set[0].lo | 0x20
		if lo < 'a' || lo > 'z' {
			return 0
		}
		var o charset
		for _, r := range orbit(lo) {
			o = o.add(r, r)
		}
		if equal(o, n.set) {
			return lo
		}
	}
	return 0
}

// checkPairs rejects a one-letter class followed by a letter under (?i)
// where the two spell a sequence Ruby folds to one character: Onigmo merges
// "[s]s" into a string and matches ß; "s[s]" and "[s][s]" it does not.
func (p *parser) checkPairs(seq concatNode) {
	for i := 0; i+1 < len(seq); i++ {
		_, ca := seq[i].(classNode)
		_, cb := seq[i+1].(classNode)
		a, b := foldLetter(seq[i]), foldLetter(seq[i+1])
		if ca && !cb && a != 0 && b != 0 {
			if _, ok := multiFolds[string([]rune{a, b})]; ok {
				p.reject("case-folded pair across a one-letter class under (?i)")
			}
		}
	}
}

func equal(a, b charset) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// foldsInPairs reports whether n holds a letter (?i) folds that starts or
// ends a sequence Ruby folds to one character: s, t, f, i or l, written as
// itself or as a one-letter class. A wider class ([a-z], \w) Ruby repeats
// as a class, which never matches ß.
func foldsInPairs(n node) bool {
	switch n := n.(type) {
	case litNode:
		return n.fold && strings.ContainsRune("stfilSTFIL", n.r)
	case classNode:
		l := foldLetter(n)
		return l != 0 && strings.ContainsRune("stfil", l)
	case groupNode:
		return foldsInPairs(n.child)
	case repeatNode:
		return foldsInPairs(n.child)
	case concatNode:
		for _, c := range n {
			if foldsInPairs(c) {
				return true
			}
		}
	case altNode:
		for _, c := range n {
			if foldsInPairs(c) {
				return true
			}
		}
	}
	return false
}

// checkDotStar rejects a greedy unbounded "." repeat that follows only
// zero-width assertions: Onigmo then tries the match at line starts only,
// so \B.+x misses "_ax" and (?m)\z.* misses "ab".
func (p *parser) checkDotStar(seq concatNode) {
	asserted := false
	for _, n := range seq {
		zero, assert := zeroWidth(n)
		if !zero {
			if asserted && leadsWithDotStar(n) {
				p.reject("\".*\" after an anchor or look-around")
			}
			return
		}
		asserted = asserted || assert
	}
}

// zeroWidth reports whether n never consumes a character, and whether it
// asserts something other than \A or ^.
func zeroWidth(n node) (zero, assert bool) {
	switch n := n.(type) {
	case repeatNode:
		if n.max == 0 {
			return true, false // Onigmo drops it: (?:\B){0}.+x matches "_ax"
		}
		if canConsume(n.child) {
			return false, false
		}
		_, assert = zeroWidth(n.child)
		return true, assert
	case anchorNode:
		return true, n.kind != 'A' && n.kind != '^'
	case groupNode:
		if n.kind >= ahead {
			return true, true
		}
		return zeroWidth(n.child)
	case concatNode:
		for _, c := range n {
			z, a := zeroWidth(c)
			if !z {
				return false, false
			}
			assert = assert || a
		}
		return true, assert
	case altNode:
		for _, c := range n {
			z, a := zeroWidth(c)
			if !z {
				return false, false
			}
			assert = assert || a
		}
		return true, assert
	}
	return false, false
}

// dotBody reports whether n is "." or what Onigmo reduces to it under an
// unbounded repeat: (?:.?)* and .{1}* are .*, (.?)* and (?:.??)* are not.
func dotBody(n node) bool {
	switch n := n.(type) {
	case classNode:
		return n.any
	case groupNode:
		return n.kind == nonCapture && dotBody(n.child)
	case concatNode:
		return len(n) == 1 && dotBody(n[0])
	case repeatNode:
		return !n.lazy && n.max == 1 && dotBody(n.child)
	}
	return false
}

// leadsWithDotStar reports whether n can begin with a greedy unbounded
// repeat of ".".
func leadsWithDotStar(n node) bool {
	switch n := n.(type) {
	case repeatNode:
		return n.max == -1 && !n.lazy && dotBody(n.child) || leadsWithDotStar(n.child)
	case groupNode:
		return n.kind < ahead && leadsWithDotStar(n.child)
	case concatNode:
		for _, c := range n {
			if z, _ := zeroWidth(c); !z {
				return leadsWithDotStar(c)
			}
		}
	case altNode:
		for _, c := range n {
			if leadsWithDotStar(c) {
				return true
			}
		}
	}
	return false
}

// Onigmo searches for one part of a pattern first, a literal run (the
// "exact") or a set of first bytes (the "map"), and tries a match a fixed
// distance before it, counted in the bytes of the pattern's own characters.
// A (?i) s or k before that part is one byte in the pattern and matches ſ
// (two bytes) or K (three), so Ruby starts the match too late and misses:
// (?i:s)t, (?i)(?:s|a)t and (?i:s)(?:é|😀) do not match "ſt" or "ſ😀".
// Which part Onigmo picks depends on lengths, case, byte rarity and
// distance, so checkFoldDistance does not model it: it accepts a (?i) s or
// k only when nothing that could be that part follows its own run of
// literals written as themselves (Onigmo keeps a class or an escape apart:
// (?i)[k]ekk $ misses "KEkk ") before an unbounded step or the end.

// item is one step of a pattern read left to right, groups opened.
type item struct {
	lit      bool // one character: a literal, an escape or a one-letter class
	raw      bool // a literal written as itself, which Onigmo joins into a string
	fold     bool // a literal under (?i)
	risky    bool // matches ſ or K for an s or k written as one byte
	consumes bool
	look     bool // a look-around
	pins     bool // an unbounded repeat whose first copies Onigmo writes out as a literal (x{2,})
	open     bool // no upper bound on its width
}

func (p *parser) checkFoldDistance(tree node) {
	var items []item
	flatten(tree, &items)
	p.checkNested(tree)
	p.checkRuns(items)
}

// checkRuns applies the rule to one sequence: the pattern, or a branch of
// an alternation, which Onigmo also searches for on its own.
func (p *parser) checkRuns(items []item) {
	for i, it := range items {
		if !it.risky {
			continue
		}
		end := i + 1
		if it.raw {
			for end < len(items) && items[end].raw && items[end].fold == it.fold {
				end++
			}
		}
		for _, next := range items[end:] {
			if next.open && !next.pins {
				break
			}
			if next.consumes || next.look {
				p.reject("(?i) s or k before more of the pattern")
				return
			}
		}
	}
}

// flatten appends n's steps: a group or a one-branch alternation opened, a
// repeat, a look-around or a wider alternation as one step.
func flatten(n node, out *[]item) {
	switch n := n.(type) {
	case concatNode:
		for _, c := range n {
			flatten(c, out)
		}
	case altNode:
		if len(n) == 1 {
			flatten(n[0], out)
			return
		}
		open := true
		for _, b := range n {
			open = open && startsOpen(b)
		}
		*out = append(*out, item{consumes: true, risky: hasFoldSK(n), open: open})
	case groupNode:
		if n.kind >= ahead {
			*out = append(*out, item{look: true, risky: hasFoldSK(n.child)})
			return
		}
		// Onigmo does not join a string across a group or an isolated
		// option: (?i)s(ecret) misses "ſecret".
		*out = append(*out, item{})
		flatten(n.child, out)
		*out = append(*out, item{})
	case repeatNode:
		if n.min >= 1 && n.max != -1 {
			// Onigmo takes a literal from the first copy of a bounded
			// repeat: (?i:s)(?:tx+){1,2} misses "ſtx".
			*out = append(*out, item{})
			flatten(n.child, out)
			*out = append(*out, item{})
			return
		}
		if n.max == 0 || !canConsume(n.child) {
			// It consumes nothing however often it repeats: (?i:s)(?:\B)*t
			// misses "ſt".
			*out = append(*out, item{})
			return
		}
		open := unbounded(n)
		*out = append(*out, item{consumes: true, risky: !open && hasFoldSK(n.child), open: open, pins: open && n.min >= 2})
	case anchorNode:
		*out = append(*out, item{}) // ends a literal run
	case litNode:
		l := n.r | 0x20
		risky := n.fold && (l == 's' || l == 'k')
		*out = append(*out, item{lit: true, raw: n.raw, fold: n.fold, consumes: true, risky: risky})
	case classNode:
		if l := foldLetter(n); l != 0 {
			*out = append(*out, item{lit: true, fold: true, consumes: true, risky: l == 's' || l == 'k'})
			return
		}
		if !n.fold && !n.any && len(n.set) == 1 && n.set[0].lo == n.set[0].hi {
			// Onigmo reads a one-character class as that character.
			*out = append(*out, item{lit: true, consumes: true})
			return
		}
		*out = append(*out, item{consumes: true, risky: hasFoldSK(n)})
	}
}

// startsOpen reports whether n starts with an unbounded step Onigmo takes
// no literal from: then an alternation of such branches ends the scan.
func startsOpen(n node) bool {
	var items []item
	flatten(n, &items)
	for _, it := range items {
		if it.consumes || it.look {
			return it.open && !it.pins
		}
	}
	return false
}

// hasFoldSK reports whether n holds a step that matches ſ or K under (?i)
// for an s or k, outside any unbounded repeat.
func hasFoldSK(n node) bool {
	switch n := n.(type) {
	case litNode:
		l := n.r | 0x20
		return n.fold && (l == 's' || l == 'k')
	case classNode:
		return n.fold && !n.any && (n.set.has('s') || n.set.has('S') || n.set.has('k') || n.set.has('K') || n.set.has(0x17F) || n.set.has(0x212A))
	case groupNode:
		return hasFoldSK(n.child)
	case repeatNode:
		return !unbounded(n) && hasFoldSK(n.child)
	case concatNode:
		for _, c := range n {
			if hasFoldSK(c) {
				return true
			}
		}
	case altNode:
		for _, c := range n {
			if hasFoldSK(c) {
				return true
			}
		}
	}
	return false
}

// unbounded reports whether n can match without an upper bound on width.
func unbounded(n node) bool {
	switch n := n.(type) {
	case repeatNode:
		return n.max != 0 && canConsume(n.child) && (n.max == -1 || unbounded(n.child))
	case groupNode:
		return n.kind < ahead && unbounded(n.child)
	case concatNode:
		for _, c := range n {
			if unbounded(c) {
				return true
			}
		}
	case altNode:
		for _, c := range n {
			if unbounded(c) {
				return true
			}
		}
	}
	return false
}

// checkNested applies checkRuns to every sequence Onigmo may search inside:
// a branch of an alternation ((?i)\x73x|y and (?i)sx{1,2}|y miss "ſx"),
// a look-ahead ((?i)(?=[k](e)[x]) misses "Kex") and a repeat's body.
func (p *parser) checkNested(n node) {
	runs := func(c node) {
		var items []item
		flatten(c, &items)
		p.checkRuns(items)
	}
	switch n := n.(type) {
	case altNode:
		for _, b := range n {
			if len(n) > 1 {
				runs(b)
			}
			p.checkNested(b)
		}
	case concatNode:
		for _, c := range n {
			p.checkNested(c)
		}
	case groupNode:
		if n.kind == ahead || n.kind == notAhead {
			// A look-behind is matched backwards from a found position:
			// (?i)(?<=sx)y matches "ſxy".
			runs(n.child)
		}
		p.checkNested(n.child)
	case repeatNode:
		runs(n.child)
		p.checkNested(n.child)
	}
}

// checkPossessive rejects a greedy, unbounded repeat of a case-sensitive
// class followed by a (?i) literal whose case-folded form is outside the
// class while another case of it is inside: Onigmo makes the repeat
// possessive there, so [A-Z]+(?i:key) misses "API_KEY", which regexp2
// matches.
func (p *parser) checkPossessive(n node) {
	var steps []node
	sequence(n, &steps)
	for i, step := range steps {
		set, ok := possessiveClass(step)
		if !ok {
			continue
		}
		for _, next := range steps[i+1:] {
			if g, ok := next.(groupNode); ok && (g.kind == ahead || g.kind == notAhead) {
				// Onigmo looks into a look-ahead for the next character.
				if f, ok := foldedFirst(g.child); ok && foldsOutside(set, f) {
					p.reject("greedy class before a (?i) literal")
				}
				continue
			}
			if zero, _ := zeroWidth(next); zero {
				continue
			}
			if f, ok := foldedFirst(next); ok && foldsOutside(set, f) {
				p.reject("greedy class before a (?i) literal")
			}
			break
		}
	}
	walk(n, p.checkPossessive)
}

// possessiveClass is the characters of the class a repeat repeats, as
// Onigmo holds them, when some level of the repeat is greedy and unbounded:
// Onigmo reduces (?:x+)? to x*, and folds a (?i) bracket class but not \W.
func possessiveClass(n node) (charset, bool) {
	greedy := false
	for {
		switch r := unwrap(n).(type) {
		case repeatNode:
			greedy = greedy || r.max == -1 && !r.lazy
			n = r.child
			continue
		case classNode:
			if !greedy || r.any {
				return nil, false
			}
			if !r.fold {
				return r.set, true
			}
			set := r.set
			for c := rune('A'); c <= 'z'; c++ {
				if r.set.has(c) {
					for _, o := range orbit(c) {
						set = set.add(o, o)
					}
				}
			}
			return set, true
		}
		return nil, false
	}
}

// foldsOutside reports whether the case-folded character f is outside set
// while another character folding to it is inside.
func foldsOutside(set charset, f rune) bool {
	if set.has(f) {
		return false
	}
	for _, o := range foldOrbit(f) {
		if set.has(o) {
			return true
		}
	}
	return false
}

// sequence appends n's steps in order, groups and one-branch alternations
// opened.
func sequence(n node, out *[]node) {
	switch n := n.(type) {
	case concatNode:
		for _, c := range n {
			sequence(c, out)
		}
	case altNode:
		if len(n) == 1 {
			sequence(n[0], out)
			return
		}
		*out = append(*out, n)
	case groupNode:
		if n.kind >= ahead {
			*out = append(*out, n)
			return
		}
		sequence(n.child, out)
	default:
		*out = append(*out, n)
	}
}

// walk calls f on the sequences nested in n: alternation branches, repeat
// bodies and look-arounds.
func walk(n node, f func(node)) {
	switch n := n.(type) {
	case concatNode:
		for _, c := range n {
			walk(c, f)
		}
	case altNode:
		if len(n) == 1 {
			walk(n[0], f)
			return
		}
		for _, b := range n {
			f(b)
		}
	case groupNode:
		if n.kind >= ahead {
			f(n.child)
			return
		}
		walk(n.child, f)
	case repeatNode:
		f(n.child)
	}
}

func unwrap(n node) node {
	for {
		switch g := n.(type) {
		case groupNode:
			if g.kind >= ahead {
				return n
			}
			n = g.child
		case concatNode:
			if len(g) != 1 {
				return n
			}
			n = g[0]
		default:
			return n
		}
	}
}

// foldedFirst is the first character of n's case-folded text, for a (?i)
// literal, a one-letter (?i) class or a repeat of one at least once.
func foldedFirst(n node) (rune, bool) {
	switch n := unwrap(n).(type) {
	case litNode:
		if n.fold {
			return caseFold(n.r), true
		}
	case classNode:
		if l := foldLetter(n); l != 0 {
			return l, true
		}
	case repeatNode:
		if n.min >= 1 {
			return foldedFirst(n.child)
		}
	case groupNode:
		if n.kind == ahead {
			return foldedFirst(n.child)
		}
	case concatNode:
		for _, c := range n {
			if g, ok := c.(groupNode); ok && g.kind == ahead {
				if f, ok := foldedFirst(g.child); ok {
					return f, true
				}
				continue
			}
			if zero, _ := zeroWidth(c); zero {
				continue
			}
			return foldedFirst(c)
		}
	}
	return 0, false
}

// caseFold is the first character of r's Unicode case folding.
func caseFold(r rune) rune {
	switch r {
	case 0x17F, 0xDF, 0x1E9E, 0xFB05, 0xFB06:
		return 's'
	case 0x212A:
		return 'k'
	case 0xFB00, 0xFB01, 0xFB02, 0xFB03, 0xFB04:
		return 'f'
	}
	return unicode.ToLower(r)
}

// foldOrbit is every character that case-folds to f.
func foldOrbit(f rune) []rune {
	o := []rune{f}
	for r := unicode.SimpleFold(f); r != f; r = unicode.SimpleFold(r) {
		o = append(o, r)
	}
	return o
}

// checkEmptyLoops rejects a repeat that needs two or more copies of a body
// that can match empty: Onigmo leaves the loop after an empty copy, so
// (?:\B|x){3}$ misses "xx", which regexp2 matches as x, empty, x.
func (p *parser) checkEmptyLoops(n node) {
	switch n := n.(type) {
	case repeatNode:
		if n.min >= 2 && nullable(n.child) {
			p.reject("repeat of two or more copies that can match empty")
		}
		p.checkEmptyLoops(n.child)
	case groupNode:
		p.checkEmptyLoops(n.child)
	case concatNode:
		for _, c := range n {
			p.checkEmptyLoops(c)
		}
	case altNode:
		for _, c := range n {
			p.checkEmptyLoops(c)
		}
	}
}

// nullable reports whether n can match the empty string.
func nullable(n node) bool {
	switch n := n.(type) {
	case litNode, classNode:
		return false
	case groupNode:
		return n.kind >= ahead || nullable(n.child)
	case repeatNode:
		return n.min == 0 || nullable(n.child)
	case concatNode:
		for _, c := range n {
			if !nullable(c) {
				return false
			}
		}
		return true
	case altNode:
		for _, c := range n {
			if nullable(c) {
				return true
			}
		}
		return false
	}
	return true // an anchor
}

// canConsume reports whether n can match at least one character.
func canConsume(n node) bool {
	switch n := n.(type) {
	case litNode, classNode:
		return true
	case groupNode:
		return n.kind < ahead && canConsume(n.child)
	case repeatNode:
		return n.max != 0 && canConsume(n.child)
	case concatNode:
		for _, c := range n {
			if canConsume(c) {
				return true
			}
		}
	case altNode:
		for _, c := range n {
			if canConsume(c) {
				return true
			}
		}
	}
	return false
}
