package rubyish

import (
	"strings"
	"testing"
)

// TestParseFlags checks switches without an argument against Ruby 3.4's
// OptionParser (0.6) on these command lines.
func TestParseFlags(t *testing.T) {
	spec := Spec{Prog: "prog", Banner: "usage: prog", UTF8: true, Opts: []Opt{
		{Name: "base", Arg: "REF"}, {Name: "json", Flag: true}, {Name: "summary", Flag: true},
	}}
	for _, tc := range []struct {
		args       []string
		order, err string
		base       string
		rest       []string
	}{
		{args: []string{"-j"}, order: "json"},
		{args: []string{"-jb", "x"}, order: "json,base", base: "x"},
		{args: []string{"-jbx"}, order: "json,base", base: "x"},
		{args: []string{"-j-"}, order: "json"},
		{args: []string{"-j-s"}, order: "json,summary"},
		{args: []string{"-jj"}, order: "json,json"},
		{args: []string{"-j=x"}, err: "needless argument: -j=x"},
		{args: []string{"--json=x"}, err: "needless argument: --json=x"},
		{args: []string{"--js"}, order: "json"},
		{args: []string{"--su"}, order: "summary"},
		{args: []string{"-s"}, order: "summary"},
		{args: []string{"-jq"}, err: "invalid option: -q"},
		{args: []string{"--json", "a"}, order: "json", rest: []string{"a"}},
		{args: []string{"-j", "--", "-s"}, order: "json", rest: []string{"-s"}},
	} {
		p, err := Parse(tc.args, spec)
		if tc.err != "" {
			if err == nil || err.Error() != tc.err {
				t.Errorf("%q: error %v, want %q", tc.args, err, tc.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", tc.args, err)
			continue
		}
		if got := strings.Join(p.Order, ","); got != tc.order || p.Strings["base"] != tc.base || strings.Join(p.Rest, " ") != strings.Join(tc.rest, " ") {
			t.Errorf("%q: order %q base %q rest %q", tc.args, got, p.Strings["base"], p.Rest)
		}
		for _, flag := range []string{"json", "summary"} {
			if p.Flags[flag] != strings.Contains(tc.order, flag) {
				t.Errorf("%q: %s flag %v", tc.args, flag, p.Flags[flag])
			}
		}
	}
}

// TestParseKeepsWhatCameBeforeABadArgument: rigor.rb prints its fallback in
// the format the switches before an unreadable argument chose.
func TestParseKeepsWhatCameBeforeABadArgument(t *testing.T) {
	spec := Spec{Prog: "prog", Banner: "usage: prog", UTF8: true, Opts: []Opt{{Name: "base", Arg: "REF"}, {Name: "json", Flag: true}}}
	p, err := Parse([]string{"--json", "--base", "a\xff", "--json"}, spec)
	if _, ok := err.(*Raise); !ok || p == nil || strings.Join(p.Order, ",") != "json" {
		t.Fatalf("%v %+v", err, p)
	}
}
