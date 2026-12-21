package rubyish

import (
	"encoding/json"
	"os"
	"testing"
)

// TestFNMatchCorpus: every triple Ruby 3.4 answered (tools/parity/gen_glob_cases.rb).
func TestFNMatchCorpus(t *testing.T) {
	raw, err := os.ReadFile("testdata/glob_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Pattern, Path string
		Expected      bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 500 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		got, err := FNMatch(c.Pattern, c.Path)
		if err != nil || got != c.Expected {
			t.Errorf("FNMatch(%q, %q) = %v, %v; Ruby says %v", c.Pattern, c.Path, got, err, c.Expected)
		}
	}
}

func TestFNMatchFailsWhereRubyRaises(t *testing.T) {
	for _, c := range []struct{ pattern, path, err string }{
		{"a\x00", "a", "string contains null byte"},
		{"a", "a\x00", "path name contains null byte"},
		{"[a-c]", "\xff", "invalid byte sequence in UTF-8"},
	} {
		if _, err := FNMatch(c.pattern, c.path); err == nil || err.Error() != c.err {
			t.Errorf("FNMatch(%q, %q) error = %v, want %q", c.pattern, c.path, err, c.err)
		}
	}
	// An invalid byte steps as one character, and only a range reads it.
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{{"?", "\xff", true}, {"*", "a\xffb", true}, {"[a]", "\xff", false}, {"\xff", "\xff", false}} {
		if got, err := FNMatch(c.pattern, c.path); err != nil || got != c.want {
			t.Errorf("FNMatch(%q, %q) = %v, %v; want %v", c.pattern, c.path, got, err, c.want)
		}
	}
}
