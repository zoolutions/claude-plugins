package rubyre

import "strings"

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

// leadsWithDotStar reports whether n can begin with a greedy unbounded
// repeat of ".".
func leadsWithDotStar(n node) bool {
	switch n := n.(type) {
	case repeatNode:
		c, ok := n.child.(classNode)
		return ok && c.any && n.max == -1 && !n.lazy || leadsWithDotStar(n.child)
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
