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

// Onigmo searches for one literal run of a pattern first, the "exact", and
// tries a match a fixed distance before it, counted in the bytes of the
// pattern's own characters. A (?i) s or k before that run is one byte in
// the pattern and matches ſ (two bytes) or K (three), so Ruby starts the
// match too late and misses: (?i:s)t and (?i)(?:s|a)t do not match "ſt".
// Ruby picks the longest required run; checkFoldDistance accepts a folded
// s or k only inside the pattern's leading run when that run is longer
// than every run a bounded distance after it, or when nothing a bounded
// distance after it is a literal run at all.

// item is one step of a pattern read left to right, groups opened.
type item struct {
	lit      bool // one character: a literal, an escape or a one-letter class
	fold     bool // a literal under (?i)
	risky    bool // matches ſ or K for an s or k written as one byte
	consumes bool
	open     bool // no upper bound on its width
	escaped  bool // a folded s or k written as an escape (\x73)
	cooked   bool // a literal written as an escape, or a bounded repeat Onigmo writes out (x{1,2})
}

func (p *parser) checkFoldDistance(tree node) {
	var items []item
	flatten(tree, &items)
	p.checkEscapedFolds(tree)
	p.checkRuns(items)
}

// checkRuns applies the rule to one sequence: the pattern, or a branch of
// an alternation, which Onigmo also searches for on its own.
func (p *parser) checkRuns(items []item) {
	type run struct{ start, end int }
	var runs []run
	for i := 0; i < len(items); {
		if !items[i].lit {
			i++
			continue
		}
		j := i
		for j < len(items) && items[j].lit && items[j].fold == items[i].fold {
			j++
		}
		runs = append(runs, run{i, j})
		i = j
	}
	// lead is the run the pattern starts with, past zero-width steps.
	lead := run{-1, -1}
	for i, it := range items {
		if it.consumes {
			if it.lit {
				for _, r := range runs {
					if r.start == i {
						lead = r
					}
				}
			}
			break
		}
	}
	// longestAfter is the longest run that starts at or after i with no
	// unbounded step between i and it.
	longestAfter := func(i int) int {
		best := 0
		for _, r := range runs {
			if r.start < i {
				continue
			}
			for k := i; k < r.start; k++ {
				if items[k].open {
					return best
				}
			}
			best = max(best, r.end-r.start)
		}
		return best
	}
	for i, it := range items {
		if !it.risky {
			continue
		}
		if i >= lead.start && i < lead.end {
			if longestAfter(lead.end) >= lead.end-lead.start {
				p.reject("(?i) s or k before a longer literal")
			}
			continue
		}
		end := i + 1
		for _, r := range runs {
			if i >= r.start && i < r.end {
				end = r.end
			}
		}
		if longestAfter(end) > 0 {
			p.reject("(?i) s or k before a longer literal")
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
		*out = append(*out, item{consumes: true, risky: hasFoldSK(n), open: unbounded(n)})
	case groupNode:
		if n.kind >= ahead {
			*out = append(*out, item{risky: hasFoldSK(n.child)})
			return
		}
		flatten(n.child, out)
	case repeatNode:
		open := unbounded(n)
		*out = append(*out, item{consumes: true, risky: !open && hasFoldSK(n.child), open: open, cooked: !open && n.min >= 1})
	case anchorNode:
		*out = append(*out, item{}) // ends a literal run
	case litNode:
		l := n.r | 0x20
		risky := n.fold && (l == 's' || l == 'k')
		*out = append(*out, item{lit: true, fold: n.fold, consumes: true, risky: risky, escaped: risky && !n.raw, cooked: !n.raw})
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
		return n.max == -1 || unbounded(n.child)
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

// checkEscapedFolds rejects, in a branch of an alternation, an escaped s
// or k under (?i) followed by a literal, or a (?i) s or k followed by an
// escape or a repeat Onigmo writes out: it leaves ſ and K out of what it
// searches for there, so (?i)\x73x|y and (?i)sx{1,2}|y miss "ſx" where
// (?i)sx|y does not.
func (p *parser) checkEscapedFolds(n node) {
	switch n := n.(type) {
	case altNode:
		for _, b := range n {
			if len(n) > 1 {
				var items []item
				flatten(b, &items)
				p.checkRuns(items)
				for i := 0; i+1 < len(items); i++ {
					if items[i].escaped && items[i+1].lit || items[i].risky && items[i+1].cooked {
						p.reject("(?i) s or k before a longer literal")
					}
				}
			}
			p.checkEscapedFolds(b)
		}
	case concatNode:
		for _, c := range n {
			p.checkEscapedFolds(c)
		}
	case groupNode:
		p.checkEscapedFolds(n.child)
	case repeatNode:
		p.checkEscapedFolds(n.child)
	}
}
