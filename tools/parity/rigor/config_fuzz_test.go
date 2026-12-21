//go:build parity

package rigor

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/rigor"
)

// cfgAtoms build the values of a rigor file: the YAML indicators, quotes,
// escapes, tags, tabs and comments where yaml.v3 and libyaml part ways.
var cfgAtoms = []string{
	"a", "b", "x", "light", "1", " ", " ", ":", ": ", "?", "? ", ",", ", ", "[", "]", "{", "}", "-", "- ", "#", " #c",
	"\t", "'", "\"", "\\", "\\/", "\\'", "\\n", "\\x41", "\\u00e9", "\\e", "\\_", "\\N", "!", "!!str ", "!a ", "!<x> ", "&a ",
	"*a", "|", ">", "%", "@", "`", "*", "**", "/", ".", "é", "\n", "\n  ", "\n    ", "\n\t", "\n  # c\n", "\n#c\n  ",
	"\n---\n", "\n...\n", "a:", "x:", "<<", "~", "\"a\"", "'a'", "[a]", "{a: b}", "\r\n",
	"\r", "\u0085", "\u2028", "\u2029", "\f", "\x00", "\x7f", "\u0080", "\ufffe", "\u00a0", "! ", "!<!> ", "! \"1\"",
	"! 'true'", "!a!x ", "!a!x,y ", "!x,y ", "!!x,y ", "!<a,b> ", "\n---\n\f",
	"!<%21> ", "!<%21%21> ", "!%21 ", "!!%73tr ", "&a # c\n      ", "!!str # c\n  ", "\"it\\'s\"", "&a # c\n      \"it\\'s\"",
}

var cfgPrefixes = []string{"", "", "", "---\n", "--- ", "%YAML 1.1\n---\n", "%YAML 1.2\n---\n", "%TAG !a! tag:x,1:\n---\n",
	"%TAG ! tag:x,1:\n---\n", "%TAG !! tag:x,1:\n---\n",
	"\uFEFF", "# c\n", "\t# c\n", "%YAML 1.1\n", "...\n"}

var cfgKeys = []string{"paths", "labels", "signals"}

func cfgText(rng *rand.Rand) string {
	var sb strings.Builder
	sb.WriteString(cfgPrefixes[rng.IntN(len(cfgPrefixes))])
	sb.WriteString("version: 1\ndefault: standard\n")
	for _, tier := range []string{"light", "critical"} {
		if rng.IntN(3) == 0 {
			continue
		}
		sb.WriteString(tier + ":\n")
		for _, key := range cfgKeys {
			if rng.IntN(2) == 0 {
				continue
			}
			sb.WriteString("  " + key + ": ")
			switch rng.IntN(3) {
			case 0:
				sb.WriteString("[" + pick(rng, cfgAtoms, 1+rng.IntN(maxAtoms())) + "]")
			case 1:
				sb.WriteString("\n    - " + pick(rng, cfgAtoms, 1+rng.IntN(maxAtoms())))
			default:
				sb.WriteString("[\"a\", " + pick(rng, cfgAtoms, 1+rng.IntN(maxAtoms())) + "]")
			}
			sb.WriteString("\n")
		}
	}
	if rng.IntN(4) == 0 {
		sb.WriteString(pick(rng, cfgAtoms, 1+rng.IntN(maxAtoms())))
	}
	if rng.IntN(6) == 0 {
		// Every other line break libyaml counts.
		return strings.ReplaceAll(sb.String(), "\n", []string{"\r", "\r\n", "\u0085", "\u2028", "\u2029"}[rng.IntN(5)])
	}
	return sb.String()
}

// TestConfigFuzz: random rigor files through parse_config and the port.
// What Ruby refuses Go refuses (the tier never drops); what both load gives
// the same rules; a file only Go refuses is counted by its error, each
// kind a documented difference.
func TestConfigFuzz(t *testing.T) {
	o := startOracle(t)
	if a, ok := o.ask(t, map[string]any{"op": "ver"}); ok {
		t.Logf("Ruby: %s", a.R)
	}
	rng := rand.New(rand.NewPCG(seed(), 3))
	loaded, refused, failures, stricterSyntax := 0, 0, 0, 0
	stricter := map[string]int{}
	for n := range scale(20000) {
		text := cfgText(rng)
		a, ok := o.ask(t, map[string]any{"op": "cfg", "t": text})
		if !ok {
			t.Fatalf("Ruby died on %q", text)
		}
		got, err := rigor.ConfigRules(text, "cfg.yml")
		var ce *rigor.ConfigError
		isConfig := errors.As(err, &ce)
		switch {
		case a.E != "" && err == nil:
			failures++
			t.Errorf("#%d %q: Ruby refuses it (%s), Go loads it", n, text, a.E)
		case a.E != "":
			refused++
			if !isConfig {
				failures++
				t.Errorf("#%d %q: Ruby: %s; Go: %v (not a ConfigError)", n, text, a.E, err)
			} else if a.S && !ce.Syntax() && !documented(err) && !strings.Contains(err.Error(), "Alias parsing was not enabled") {
				// Psych refuses the YAML and yaml.v3 reads it: a parser gap
				// the configuration's own refusal would hide. (yaml.v3 meets
				// an alias while parsing, before Psych's later syntax error.)
				failures++
				t.Errorf("#%d %q: Ruby: %s; Go reads the YAML: %v", n, text, a.E, err)
			} else if !a.S && ce.Syntax() {
				// Psych reads the YAML and yaml.v3 does not, on a file Ruby
				// refuses anyway: the stricter YAML, with no tier at stake.
				stricterSyntax++
			} else if !a.S && !ce.Syntax() && err.Error() != a.E && !documented(err) && !sameBadSignal(err.Error(), a.E) &&
				!strings.Contains(err.Error(), "Alias parsing was not enabled") {
				// yaml.v3 refuses an unknown alias while parsing, so it is named
				// before an error Psych meets earlier in the document.
				failures++
				t.Errorf("#%d %q: Ruby: %s; Go: %v", n, text, a.E, err)
			}
		case err != nil:
			if !isConfig || !(ce.Syntax() || documented(err)) || strings.Contains(err.Error(), "cannot find this quoted scalar") {
				failures++
				t.Errorf("#%d %q: Ruby loads it; Go: %v", n, text, err)
			}
			if stricter[kind(err)] < 2 && !documented(err) {
				t.Logf("refused here only: %q: %v", text, err)
			}
			stricter[kind(err)]++
		default:
			loaded++
			gotJSON, _ := json.Marshal(got)
			var g, w any
			json.Unmarshal(gotJSON, &g)
			json.Unmarshal(a.R, &w)
			if !reflect.DeepEqual(g, w) {
				failures++
				t.Errorf("#%d %q:\nRuby %s\nGo   %s", n, text, a.R, gotJSON)
			}
		}
		if failures > 40 {
			t.Fatal("too many differences")
		}
	}
	var kinds []string
	total, syntax := 0, 0
	for k, c := range stricter {
		kinds = append(kinds, k)
		total += c
		if !strings.HasPrefix(k, "not supported: ") {
			syntax += c
		}
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		t.Logf("refused here, loaded by Ruby: %5d × %s", stricter[k], k)
	}
	t.Logf("rigor files: %d loaded and equal, %d refused by both (%d of them a syntax error only here), %d refused only here",
		loaded, refused, stricterSyntax, total)
	if loaded < scale(1500) || refused < scale(1500) {
		t.Errorf("positive control: only %d loaded and %d refused", loaded, refused)
	}
	// The YAML Ruby reads and yaml.v3 does not: "?" in a flow scalar, "\/",
	// and the guards' margin (a tab in any line's indentation).
	if syntax*20 > loaded {
		t.Errorf("%d files refused only here as syntax errors, more than 5%% of the %d loaded", syntax, loaded)
	}
}

// documented is an error only the port raises: a pattern rubyre rejects, a
// tag it does not load, a tab in indentation. The guards' fail-closed
// refusal is not: its firing means a guard lost its place in the source.
func documented(err error) bool {
	if strings.Contains(err.Error(), "cannot find this quoted scalar") {
		return false
	}
	return strings.Contains(err.Error(), ": not supported: ") || strings.Contains(err.Error(), "(flow-tools rigor)")
}

// sameBadSignal: both refuse one pattern, in Onigmo's words and in the
// port's (a documented difference in wording).
func sameBadSignal(goErr, rubyErr string) bool {
	head := func(s string) string {
		if i := strings.Index(s, `": `); i >= 0 && strings.Contains(s, "bad signal ") {
			return s[:i]
		}
		return s
	}
	return head(goErr) == head(rubyErr) && strings.Contains(goErr, "bad signal ")
}

// kind is an error's text without its position.
func kind(err error) string {
	msg := strings.TrimPrefix(err.Error(), "cfg.yml: ")
	if i := strings.Index(msg, "line "); i >= 0 {
		msg = msg[i:]
		if j := strings.Index(msg, ": "); j >= 0 {
			msg = msg[j+2:]
		}
	}
	if i := strings.Index(msg, ": not supported: "); i >= 0 {
		return "not supported: " + msg[i+len(": not supported: "):]
	}
	return msg
}
