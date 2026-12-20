package rubyish

import (
	"math"
	"math/big"
	"testing"
)

const parsedText = `{"b":1,"a":{"z":[1,2.5,null,true,"x\u001f\u00e9<>&"],"y":{}},"c":[]}`

func TestParseJSONHashKeepsKeyOrderAndGeneratesAsRuby(t *testing.T) {
	v, err := ParseJSONHash([]byte(parsedText))
	if err != nil {
		t.Fatal(err)
	}
	h := v.(*Hash)
	if keys := h.Keys(); len(keys) != 3 || keys[0] != "b" || keys[1] != "a" || keys[2] != "c" {
		t.Errorf("keys %q", keys)
	}
	compact, err := GenerateJSON(h)
	if want := `{"b":1,"a":{"z":[1,2.5,null,true,"x\u001fé<>&"],"y":{}},"c":[]}`; err != nil || compact != want {
		t.Errorf("generate = %s %v", compact, err)
	}
	pretty, err := PrettyJSON(h)
	want := "{\n  \"b\": 1,\n  \"a\": {\n    \"z\": [\n      1,\n      2.5,\n      null,\n      true,\n      \"x\\u001fé<>&\"\n    ],\n" +
		"    \"y\": {}\n  },\n  \"c\": []\n}"
	if err != nil || pretty != want {
		t.Errorf("pretty_generate = %s %v", pretty, err)
	}
}

func TestParseJSONHashRefusesADuplicateKey(t *testing.T) {
	if _, err := ParseJSONHash([]byte(`{"a":1,"a":2}`)); err == nil {
		t.Error("json 3.3 raises ParserError on a duplicate key")
	}
}

func TestHashSetKeepsAKeysPlace(t *testing.T) {
	h := NewHash()
	h.Set("a", 1)
	h.Set("b", 2)
	h.Set("a", 3)
	if text, _ := GenerateJSON(h); text != `{"a":3,"b":2}` {
		t.Errorf("got %s", text)
	}
	var none *Hash
	if none.Value("x") != nil || none.Len() != 0 || len(none.Keys()) != 0 {
		t.Error("a nil Hash is empty")
	}
}

func TestGenerateJSONEscapesAsRuby(t *testing.T) {
	big, _ := new(big.Int).SetString("12345678901234567890123", 10)
	for _, c := range []struct {
		v    any
		want string
	}{
		{[]any{"\u2028\u0000\u007f/"}, "[\"\u2028\\u0000\u007f/\"]"}, {[]any{big}, "[12345678901234567890123]"},
		{[]any{int64(-5), 1e20, math.Copysign(0, -1)}, "[-5,1e+20,-0.0]"},
	} {
		if got, err := GenerateJSON(c.v); err != nil || got != c.want {
			t.Errorf("generate(%v) = %q %v, want %q", c.v, got, err, c.want)
		}
	}
	for _, bad := range []any{[]any{"\xff"}, []any{math.NaN()}, []any{math.Inf(1)}} {
		if _, err := GenerateJSON(bad); err == nil {
			t.Errorf("generate(%v) succeeded: Ruby raises GeneratorError", bad)
		}
	}
}
