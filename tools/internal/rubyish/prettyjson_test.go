package rubyish

import "testing"

// The expected text is JSON.pretty_generate's (json 2.9.1 and 3.3.0).
func TestPrettyJSON(t *testing.T) {
	got, err := PrettyJSON(Object{
		{Key: "a", Value: "\x01\x1f\x7f\b\f\n\r\t\"\\/<>&\u2028\u2029é😀"},
		{Key: "b", Value: []any{}},
		{Key: "c", Value: nil},
		{Key: "d", Value: []any{Object{{Key: "x", Value: nil}}}},
		{Key: "e", Value: []string{"x"}},
		{Key: "f", Value: Object{}},
		{Key: "g", Value: true},
		{Key: "h", Value: 3},
	})
	want := "{\n  \"a\": \"\\u0001\\u001f\x7f\\b\\f\\n\\r\\t\\\"\\\\/<>&\u2028\u2029é😀\",\n  \"b\": [],\n  \"c\": null,\n" +
		"  \"d\": [\n    {\n      \"x\": null\n    }\n  ],\n  \"e\": [\n    \"x\"\n  ],\n  \"f\": {},\n  \"g\": true,\n  \"h\": 3\n}"
	if err != nil || got != want {
		t.Fatalf("got %q, %v\nwant %q", got, err, want)
	}
	if _, err := PrettyJSON(Object{{Key: "a", Value: "\xff"}}); err != ErrMalformedUTF8 {
		t.Fatalf("invalid UTF-8: %v", err)
	}
	if _, err := PrettyJSON(1.5); err == nil {
		t.Fatal("a float is not supported")
	}
}
