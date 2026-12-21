//go:build parity

// Package rigor runs `flow-tools rigor` against plugins/flow/skills/lfg/rigor.rb:
// the regexp, glob and configuration fuzz here (Ruby answers through
// oracle.rb), the command line on real repositories in parity_test.go.
//
//	cd tools && go test -tags parity ./parity/rigor -v -count=1
package rigor

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/rubyre"
)

var reAtoms = []string{
	"a", "b", "s", "S", "t", "f", "i", "l", "k", "x", "_", " ", "-", ".", "é", "ß", "\\w", "\\W", "\\d", "\\D", "\\s",
	"\\S", "\\h", "\\H", "\\b", "\\B", "^", "$", "\\A", "\\z", "\\Z", "[a-c]", "[^a]", "[\\w-]", "[[:alpha:]]",
	"[[:^space:]]", "[st]", "[s]", "[^\\W]", "\\p{L}", "\\p{Lu}", "\\P{L}", "(", "(?:", "(?i)", "(?i:", "(?-i)", "(?m)",
	"(?x)", "(?=", "(?!", "(?<=", "(?<!", "(?>", ")", ")", ")", "|", "*", "+", "?", "*?", "+?", "??", "{2}", "{1,2}",
	"{,2}", "{2,}", "{", "}", "\\1", "\\.", "\\x73", "\\u00e9", "#", "\n", "(?<n>", "\\k<n>", "ss", "st", "ff", "fi",
	"ffi", "\\-", "[", "]", "[]a]", "[a-]", "(?#c)", "\\t", "\\v", "\\e", "\\k", "&&", "-&&", "(?<a b>", "(?<1>", "(?<)>", "(?<a)",
	"[k]", "K", "(?-i:", "[a-z]", "[A-Z]", "[A-Z_]", "kkk", "😀", "[^k]",
}

var lineAtoms = []string{"a", "b", "c", "s", "S", "ſ", "ß", "ẞ", "t", "f", "i", "l", "ﬁ", "ﬆ", "k", "K", "\u212A", "é",
	"É", "x", "_", " ", "-", ".", "1", "²", "\t", "\v", "ss", "st", "ab", "aa", "ffi", "\u0301", "]", "{"}

func pick(rng *rand.Rand, atoms []string, n int) string {
	var sb strings.Builder
	for range n {
		sb.WriteString(atoms[rng.IntN(len(atoms))])
	}
	return sb.String()
}

// TestRegexpFuzz: random patterns and lines; a pattern Ruby reads either
// matches the same lines in Go or is rejected as documented, and one Ruby
// refuses is refused in Go.
func TestRegexpFuzz(t *testing.T) {
	o := startOracle(t)
	rng := rand.New(rand.NewPCG(seed(), 1))
	// ſ and K next to another character: Onigmo's search for a later literal
	// misses them after a case-folded s or k.
	lines := []string{"ſt", "ſs", "ſa", "ſk", "ſé", "aſt", "tſ", "\u212Aa", "\u212At", "\u212A\u212A", "a\u212Aa", "x\u212A"}
	for range 60 {
		lines = append(lines, pick(rng, lineAtoms, rng.IntN(6)))
	}
	accepted, rejected, refused, failures := 0, 0, 0, 0
	for n := range scale(20000) {
		pattern := pick(rng, reAtoms, 1+rng.IntN(maxAtoms()))
		a, ok := o.ask(t, map[string]any{"op": "re", "p": pattern, "l": lines})
		re, err := rubyre.Compile(pattern)
		if !ok {
			t.Logf("Ruby died on %q; Go: %v", pattern, err)
			if err == nil {
				t.Errorf("%q: Ruby dies on it, Go accepts it", pattern)
			}
			continue
		}
		if a.E != "" {
			refused++
			if err == nil {
				failures++
				t.Errorf("#%d %q: Ruby refuses it (%s), Go accepts it", n, pattern, a.E)
			}
			continue
		}
		if err != nil {
			var e *rubyre.Error
			if !errors.As(err, &e) || e.Construct == "" {
				failures++
				t.Errorf("#%d %q: Ruby accepts it, Go fails it undocumented: %v", n, pattern, err)
			}
			rejected++
			continue
		}
		accepted++
		var want []bool
		json.Unmarshal(a.R, &want)
		for i, line := range lines {
			got, merr := re.MatchString(line)
			if merr != nil || got != want[i] {
				failures++
				src, _ := rubyre.Translated(pattern)
				t.Errorf("#%d %q on %q: Go %v (%v), Ruby %v\n  translated: %.400s", n, pattern, line, got, merr, want[i], src)
				break
			}
		}
		if failures > 40 {
			t.Fatal("too many differences")
		}
	}
	t.Logf("patterns: %d accepted and equal, %d rejected as documented, %d refused by Ruby", accepted, rejected, refused)
	if accepted < scale(5000) || refused < scale(1000) {
		t.Errorf("positive control: only %d accepted and %d refused", accepted, refused)
	}
}

var globAtoms = []string{"*", "**", "**/", "?", "[a-c]", "[!a]", "[^b]", "[]a]", "{a,b}", "{a,{b,c}}", "{,x}", "\\*",
	"\\?", "\\[", "\\{", ".", "/", "a", "b", "c", "x", ".md", "{", "}", ",", "[", "]", "-", "é", "\\", "[/]", "[a-é]"}

var segAtoms = []string{"a", "b", "c", "x", ".a", "x.md", "é", "*", "{a}", "[", "a]b", "-", "ab", "abc", "a.md", ",", "", "ü", "?"}

// TestGlobFuzz: rubyish.FNMatch against File.fnmatch? on random patterns
// and paths. rigor's three rewrites of a pattern ("**", a trailing "/" and
// "/**") are not fuzzed here: TestParity's CLI cases and classify_test.go
// cover them.
func TestGlobFuzz(t *testing.T) {
	o := startOracle(t)
	rng := rand.New(rand.NewPCG(seed(), 2))
	matched, failures := 0, 0
	for n := range scale(6000) {
		pattern := pick(rng, globAtoms, 1+rng.IntN(5))
		var paths []string
		for range 30 {
			var segs []string
			for range 1 + rng.IntN(4) {
				segs = append(segs, segAtoms[rng.IntN(len(segAtoms))])
			}
			paths = append(paths, strings.Join(segs, "/"))
		}
		a, ok := o.ask(t, map[string]any{"op": "fn", "p": pattern, "s": paths})
		if !ok || a.E != "" {
			t.Fatalf("%q: Ruby raised %s", pattern, a.E)
		}
		var want []bool
		json.Unmarshal(a.R, &want)
		for i, path := range paths {
			got, err := rubyish.FNMatch(pattern, path)
			if want[i] {
				matched++
			}
			if err != nil || got != want[i] {
				failures++
				t.Errorf("#%d FNMatch(%q, %q) = %v, %v; Ruby %v", n, pattern, path, got, err, want[i])
			}
		}
		if failures > 40 {
			t.Fatal("too many differences")
		}
	}
	t.Logf("glob pairs: %d matched in Ruby", matched)
	if matched < scale(1500) {
		t.Errorf("positive control: only %d matches", matched)
	}
}

// RIGOR_FUZZ_SEED, RIGOR_FUZZ_SCALE and RIGOR_FUZZ_ATOMS widen a local run;
// CI runs the defaults.
func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil && v > 0 {
		return v
	}
	return def
}

func seed() uint64  { return uint64(envInt("RIGOR_FUZZ_SEED", 69)) }
func maxAtoms() int { return envInt("RIGOR_FUZZ_ATOMS", 6) }

// scale is n times RIGOR_FUZZ_SCALE; a factor past 1000 would overflow the
// counts the positive controls compare with, so it stops the run.
func scale(n int) int {
	f := envInt("RIGOR_FUZZ_SCALE", 1)
	if f > 1000 {
		panic("RIGOR_FUZZ_SCALE above 1000")
	}
	return n * f
}
