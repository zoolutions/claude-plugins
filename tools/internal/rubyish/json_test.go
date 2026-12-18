package rubyish

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// Each row is what JSON.parse of the json gem 3.3.0 (Ruby 3.4) did with the
// same text: true when it parsed, false when it raised JSON::ParserError.
func TestParseJSONAcceptsWhatTheGemAccepts(t *testing.T) {
	for _, tc := range []struct {
		in string
		ok bool
	}{
		{`{"a":1}`, true},
		{`{"a":1,"a":2}`, false},
		{`{"a":{"b":1,"b":2}}`, false},
		{`{"":1,"":2}`, false},
		{`{"\u0061":1,"a":2}`, false},
		{`{"a\u0000":1, "a":2}`, true},
		{`["\ud800"]`, false},
		{`["\udc00"]`, false},
		{`["\ud800\u0041"]`, false},
		{`["\ud800\ud800"]`, false},
		{`["\ud83c\udf89"]`, true},
		{`[1e999]`, true},
		{`[-1e999]`, true},
		{`[1.5, 2, -0]`, true},
		{strings.Repeat("[", 100) + strings.Repeat("]", 100), true},
		{strings.Repeat("[", 101) + strings.Repeat("]", 101), true}, // an empty array does not count
		{strings.Repeat("[", 101) + "1" + strings.Repeat("]", 101), false},
		{strings.Repeat("[", 100) + "1" + strings.Repeat("]", 100), true},
		{strings.Repeat(`{"a":`, 100) + "1" + strings.Repeat("}", 100), true},
		{strings.Repeat(`{"a":`, 101) + "1" + strings.Repeat("}", 101), false},
		{`[[],[],{}]`, true},
		{`null`, true},
		{`5`, true},
		{`"s"`, true},
		{`true`, true},
		{``, false},
		{` `, false},
		{`nope`, false},
		{`{"a":1,}`, false},
		{`[1,]`, false},
		{`NaN`, false},
		{`{"a":NaN}`, false},
		{`{"a":1} x`, false},
		{"\uFEFF{}", false},
		{`{"a":"\u00e9"}`, true},
		{"\"\x01\"", false},
		{`{"a":1}  `, true},
		{`["a\`, false},
		{`[ ] `, true},
		{`01`, false},
		{`[01]`, false},
		{`-`, false},
		{`[.5]`, false},
		{`[1.]`, false},
		{`"\t"`, true},
		{`"\/"`, true},
		{`"\x"`, false},
		{`[1E2]`, true},
		{`{"a" : [ { } ] }`, true},
		{"[\v]", false},
		{"[\f]", false},
		{"[\r\n]", true},
		{`/* c */ {}`, false},
		{`{} // x`, false},
		{`[1, 2`, false},
	} {
		_, err := ParseJSON([]byte(tc.in))
		if (err == nil) != tc.ok {
			t.Errorf("ParseJSON(%.40q) error = %v, want ok=%v", tc.in, err, tc.ok)
		}
	}
}

func TestParseJSONValues(t *testing.T) {
	v, err := ParseJSON([]byte(`{"body": "b\u2013", "comments": [{"body": null}, 3, 1.5, "s", true, [1]]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"body": "b–", "comments": []any{
		map[string]any{"body": nil}, json.Number("3"), json.Number("1.5"), "s", true, []any{json.Number("1")},
	}}
	if !reflect.DeepEqual(v, want) {
		t.Errorf("ParseJSON = %#v", v)
	}
}
