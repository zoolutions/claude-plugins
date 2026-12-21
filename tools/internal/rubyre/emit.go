package rubyre

import (
	"strconv"
	"strings"
)

// maxEmit bounds the translation: case-folding expansions double it per
// overlapping pair.
const maxEmit = 1 << 20

// multiFolds are the ASCII letter sequences Ruby's (?i) also matches as one
// character (Unicode's full case folding onto ASCII).
var multiFolds = map[string]charset{
	"ss": {{0xDF, 0xDF}, {0x1E9E, 0x1E9E}}, "st": {{0xFB05, 0xFB06}},
	"ff": {{0xFB00, 0xFB00}}, "fi": {{0xFB01, 0xFB01}}, "fl": {{0xFB02, 0xFB02}},
	"ffi": {{0xFB03, 0xFB03}}, "ffl": {{0xFB04, 0xFB04}},
}

func translate(pattern string) (string, error) {
	tree, named, err := parse(pattern)
	if err != nil {
		return "", err
	}
	e := &emitter{named: named}
	if !e.node(tree) {
		return "", unsupported("case-folding expansion too large", "over "+strconv.Itoa(maxEmit)+" characters")
	}
	return e.sb.String(), nil
}

type emitter struct {
	sb    strings.Builder
	named bool
	word  string
}

func (e *emitter) write(s string) bool {
	e.sb.WriteString(s)
	return e.sb.Len() <= maxEmit
}

// wordClass is Ruby's \b word character set.
func (e *emitter) wordClass() string {
	if e.word == "" {
		set, _ := table(`\b`)
		e.word = set.emit()
	}
	return e.word
}

func (e *emitter) node(n node) bool {
	switch n := n.(type) {
	case litNode:
		return e.write(litText(n))
	case classNode:
		return e.write(n.set.emit())
	case anchorNode:
		switch n.kind {
		case '^', '$':
			return e.write(string(n.kind))
		case 'A', 'z', 'Z':
			return e.write(`\` + string(n.kind))
		case 'b':
			w := e.wordClass()
			return e.write("(?:(?<=" + w + ")(?!" + w + ")|(?<!" + w + ")(?=" + w + "))")
		case 'B':
			w := e.wordClass()
			return e.write("(?:(?<=" + w + ")(?=" + w + ")|(?<!" + w + ")(?!" + w + "))")
		}
	case groupNode:
		open := map[groupKind]string{nonCapture: "(?:", capture: "(", atomic: "(?>", ahead: "(?=",
			notAhead: "(?!", behind: "(?<=", notBehind: "(?<!"}[n.kind]
		switch {
		case n.kind == named:
			open = "(?:" // no backreference reads it, and Ruby's names are not all regexp2's
		case n.kind == capture && e.named:
			open = "(?:" // Ruby: with a named group, plain groups do not capture
		}
		return e.write(open) && e.node(n.child) && e.write(")")
	case repeatNode:
		// regexp2 multiplies a repeat of a repeat into one loop, which
		// backtracks in another order than Onigmo's two: inside an atomic
		// group (?>(?:[ab]{2,4})+)b would miss "aaaab". An empty look-ahead
		// after any body that is not one character keeps the loops apart,
		// whatever regexp2 strips around the inner one ((?:)X+, X+x{0}).
		sep := "(?=)"
		switch loopBody(n.child).(type) {
		case litNode, classNode:
			sep = ""
		}
		if !e.write("(?:") || !e.node(n.child) || !e.write(sep+")") {
			return false
		}
		q := ""
		switch {
		case n.min == 0 && n.max == -1:
			q = "*"
		case n.min == 1 && n.max == -1:
			q = "+"
		case n.min == 0 && n.max == 1:
			q = "?"
		case n.max == -1:
			q = "{" + strconv.Itoa(n.min) + ",}"
		case n.min == n.max:
			q = "{" + strconv.Itoa(n.min) + "}"
		default:
			q = "{" + strconv.Itoa(n.min) + "," + strconv.Itoa(n.max) + "}"
		}
		if n.lazy {
			q += "?"
		}
		return e.write(q)
	case concatNode:
		for i := 0; i < len(n); {
			j := i
			for j < len(n) && rawFold(n[j]) != 0 {
				j++
			}
			if j-i >= 2 {
				run := make([]rune, 0, j-i)
				for _, item := range n[i:j] {
					run = append(run, item.(litNode).r)
				}
				if !e.run(run) {
					return false
				}
				i = j
				continue
			}
			if !e.node(n[i]) {
				return false
			}
			i++
		}
		return true
	case altNode:
		if !e.write("(?:") {
			return false
		}
		for i, b := range n {
			if i > 0 && !e.write("|") {
				return false
			}
			if !e.node(b) {
				return false
			}
		}
		return e.write(")")
	}
	return true
}

func litText(n litNode) string {
	if !n.fold {
		return esc(n.r)
	}
	o := orbit(n.r)
	if len(o) == 1 {
		return esc(n.r)
	}
	var set charset
	for _, r := range o {
		set = set.add(r, r)
	}
	return set.emit()
}

// rawFold is the lower-case letter of a raw literal under (?i), else 0.
func rawFold(n node) rune {
	l, ok := n.(litNode)
	if !ok || !l.fold || !l.raw {
		return 0
	}
	return l.r
}

// run emits consecutive raw literals under (?i): each character as its
// fold class, and wherever two or three of them spell a sequence Ruby
// folds to one character (ss, ffi), that character as an alternative. The
// alternatives start with different characters, so their order never
// changes what matches.
func (e *emitter) run(r []rune) bool {
	if len(r) == 0 {
		return true
	}
	var alts [][2]int // the sequence's length and its index in multi
	for _, n := range []int{3, 2} {
		if n <= len(r) {
			if _, ok := multiFolds[lowerASCII(r[:n])]; ok {
				alts = append(alts, [2]int{n, 0})
			}
		}
	}
	if len(alts) == 0 {
		return e.write(litText(litNode{r: r[0], fold: true})) && e.run(r[1:])
	}
	if !e.write("(?:") || !e.write(litText(litNode{r: r[0], fold: true})) || !e.run(r[1:]) {
		return false
	}
	for _, a := range alts {
		if !e.write("|") || !e.write(multiFolds[lowerASCII(r[:a[0]])].emit()) || !e.run(r[a[0]:]) {
			return false
		}
	}
	return e.write(")")
}

func lowerASCII(r []rune) string {
	b := make([]byte, len(r))
	for i, c := range r {
		if c >= 'A' && c <= 'Z' {
			c |= 0x20
		}
		b[i] = byte(c)
	}
	return string(b)
}

// pairAt reports whether a sequence Ruby folds to one character starts at
// item i of a sequence: a look-behind cannot hold one.
func pairAt(seq concatNode, i int) int {
	var r []rune
	for j := i; j < len(seq) && j < i+3 && rawFold(seq[j]) != 0; j++ {
		r = append(r, rawFold(seq[j]))
		if _, ok := multiFolds[lowerASCII(r)]; ok && len(r) >= 2 {
			return len(r)
		}
	}
	return 0
}

// loopBody is n without the groups regexp2 drops when it reduces a loop.
func loopBody(n node) node {
	for {
		switch g := n.(type) {
		case groupNode:
			if g.kind == atomic || g.kind >= ahead {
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
