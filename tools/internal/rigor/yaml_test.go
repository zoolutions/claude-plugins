package rigor

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

type yamlCase struct {
	YAML   string
	Rules  map[string]json.RawMessage
	Error  *string
	Syntax bool
}

// TestYAMLCorpus checks parseConfig against FlowRigor.parse_config on the
// rigor files tools/parity/gen_yaml_cases.rb ran through Ruby 3.4 (psych
// 5.2): the same rules, or the same error message. A syntax error is only
// a syntax error here too (libyaml's text is not yaml.v3's); a pattern
// rubyre refuses and a tag this port does not load are errors where Ruby
// may load the file, which only ever raises the tier.
func TestYAMLCorpus(t *testing.T) {
	raw, err := os.ReadFile("testdata/yaml_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []yamlCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	stricter := 0
	for _, c := range cases {
		rs, err := parseConfig(c.YAML, "cfg.yml")
		var ce *ConfigError
		isConfig := errors.As(err, &ce)
		switch {
		case err != nil && isConfig && (strings.Contains(ce.Msg, ": not supported: ") || strings.Contains(ce.Msg, "(flow-tools rigor)")):
			stricter++
		case c.Error != nil && c.Syntax:
			if !isConfig || !ce.syntax {
				t.Errorf("%q: Ruby: syntax error %q; Go: %v", c.YAML, *c.Error, err)
			}
		case c.Error != nil:
			if err == nil || err.Error() != *c.Error {
				t.Errorf("%q: Ruby: %q; Go: %v", c.YAML, *c.Error, err)
			}
		case err != nil:
			t.Errorf("%q: Ruby loads it; Go: %v", c.YAML, err)
		default:
			got := map[string]any{"default": rs.def}
			for _, tier := range Tiers {
				sec := rs.tiers[tier]
				signals := [][]any{}
				for _, s := range sec.signals {
					signals = append(signals, []any{s.source, orEmpty(s.scope)})
				}
				got[tier] = map[string]any{"paths": orEmpty(sec.paths), "labels": orEmpty(sec.labels), "signals": signals}
			}
			gotJSON, _ := json.Marshal(got)
			var a, b any
			json.Unmarshal(gotJSON, &a)
			wantJSON, _ := json.Marshal(c.Rules)
			json.Unmarshal(wantJSON, &b)
			if !reflect.DeepEqual(a, b) {
				t.Errorf("%q:\nRuby %s\nGo   %s", c.YAML, wantJSON, gotJSON)
			}
		}
	}
	t.Logf("%d rigor files, %d refused here where Ruby may load them", len(cases), stricter)
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
