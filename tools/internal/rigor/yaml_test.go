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
		got, err := ConfigRules(c.YAML, "cfg.yml")
		var ce *ConfigError
		isConfig := errors.As(err, &ce)
		switch {
		case c.Error == nil && err != nil && strings.Contains(err.Error(), "cannot find this quoted scalar"):
			// The guards' fail-closed refusal: a guard lost its place in the source.
			t.Errorf("%q: Ruby loads it; Go: %v", c.YAML, err)
		case err != nil && isConfig && (strings.Contains(ce.Msg, ": not supported: ") || strings.Contains(ce.Msg, "(flow-tools rigor)")):
			stricter++
		case c.Error != nil && c.Syntax:
			if !isConfig || !ce.syntax {
				t.Errorf("%q: Ruby: syntax error %q; Go: %v", c.YAML, *c.Error, err)
			}
		case c.Error != nil && isConfig && ce.syntax:
			stricter++
			t.Logf("Ruby: %q for %q; Go: %v", *c.Error, c.YAML, err)
		case c.Error != nil:
			if err == nil || err.Error() != *c.Error {
				t.Errorf("%q: Ruby: %q; Go: %v", c.YAML, *c.Error, err)
			}
		case err != nil && isConfig && ce.syntax:
			stricter++
			t.Logf("Ruby loads %q; Go: %v", c.YAML, err)
		case err != nil:
			t.Errorf("%q: Ruby loads it; Go: %v", c.YAML, err)
		default:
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

// TestYAMLThatIsNotUTF8 cannot sit in the JSON corpus: Psych reads the file
// as UTF-8, so a UTF-16 or UTF-32 one (which yaml.v3 would decode) is a
// syntax error, critical.
func TestYAMLThatIsNotUTF8(t *testing.T) {
	utf16 := func(s string, bom []byte, le bool) string {
		b := append([]byte{}, bom...)
		for _, r := range s {
			if le {
				b = append(b, byte(r), 0)
			} else {
				b = append(b, 0, byte(r))
			}
		}
		return string(b)
	}
	text := "version: 1\ndefault: light\n"
	for name, data := range map[string]string{
		"UTF-16LE": utf16(text, []byte{0xFF, 0xFE}, true),
		"UTF-16BE": utf16(text, []byte{0xFE, 0xFF}, false),
		"UTF-32":   "\x00\x00\xFE\xFF" + text,
		"Latin-1":  text + "# caf\xe9\n",
	} {
		_, err := ConfigRules(data, "cfg.yml")
		var ce *ConfigError
		if !errors.As(err, &ce) || !ce.Syntax() {
			t.Errorf("%s: %v, want a syntax error", name, err)
		}
	}
}
