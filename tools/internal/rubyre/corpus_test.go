package rubyre

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
)

type corpus struct {
	Lines    []string
	Patterns []struct {
		Pattern string
		Ruby    json.RawMessage // [bool per line] or "error"
		Message string
	}
}

// TestCorpus: every pattern Ruby 3.4 read (tools/parity/gen_regexp_cases.rb)
// matches the same lines here, or is rejected as a documented construct;
// every pattern Ruby refused is refused here too.
func TestCorpus(t *testing.T) {
	raw, err := os.ReadFile("testdata/signal_patterns.json")
	if err != nil {
		t.Fatal(err)
	}
	var c corpus
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	accepted, rejected := 0, 0
	for _, p := range c.Patterns {
		re, err := Compile(p.Pattern)
		if string(p.Ruby) == `"error"` {
			var e *Error
			if err == nil {
				t.Errorf("%q: Ruby refuses it (%s), Go accepts it", p.Pattern, p.Message)
			} else if errors.As(err, &e) && e.Construct == "" && err.Error() != p.Message {
				t.Errorf("%q: Ruby: %s; Go: %v", p.Pattern, p.Message, err)
			}
			continue
		}
		var want []bool
		if jerr := json.Unmarshal(p.Ruby, &want); jerr != nil {
			t.Fatal(jerr)
		}
		if err != nil {
			var e *Error
			if !errors.As(err, &e) || e.Construct == "" {
				t.Errorf("%q: Ruby accepts it, Go fails it undocumented: %v", p.Pattern, err)
			}
			rejected++
			continue
		}
		accepted++
		for i, line := range c.Lines {
			got, merr := re.MatchString(line)
			if merr != nil || got != want[i] {
				src, _ := Translated(p.Pattern)
				t.Errorf("%q on %q: Go %v (%v), Ruby %v\n  translated: %.300s", p.Pattern, line, got, merr, want[i], src)
			}
		}
	}
	t.Logf("%d patterns accepted and equal on %d lines, %d rejected as documented", accepted, len(c.Lines), rejected)
	if accepted < 200 {
		t.Errorf("only %d patterns accepted", accepted)
	}
}
