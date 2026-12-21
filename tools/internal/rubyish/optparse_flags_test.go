package rubyish

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"testing"
)

var digits = regexp.MustCompile(`\A[0-9]+\z`)

var flagSpec = Spec{Prog: "t", Banner: "Usage: t [<pr>] [options]", UTF8: true, Opts: []Opt{
	{Name: "pr", Arg: "N", Check: func(v string) error {
		if !digits.MatchString(v) {
			return errors.New("not a number")
		}
		return nil
	}},
	{Name: "session", Arg: "ID", Desc: "a session id"},
	{Name: "json", Flag: true},
	{Name: "write", Flag: true, Desc: "replace it"},
}}

// outcome is the Ruby probe's line: the options, the sessions, the rest, or
// the ParseError's message.
func outcome(p *Parsed, err error) string {
	var pe *Error
	if errors.As(err, &pe) {
		return "error " + pe.Msg
	}
	if err != nil {
		return "raise " + err.Error()
	}
	o := map[string]string{}
	for k, v := range p.Strings {
		if k != "session" { // the probe kept it only as a list
			o[k] = v
		}
	}
	for k, v := range p.Flags {
		o[k] = fmt.Sprint(v)
	}
	return fmt.Sprintf("ok %v %q %q", o, p.Lists["session"], p.Rest)
}

// Ruby's answers (OptionParser of Ruby 3.4) to the same spec.
func TestParseFlagsDescriptionsChecksAndLists(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"-jw", "5"}, `ok map[json:true write:true] [] ["5"]`},
		{[]string{"-wj"}, `ok map[json:true write:true] [] []`},
		{[]string{"--json=1"}, "error needless argument: --json=1"},
		{[]string{"-j=1"}, "error needless argument: -j=1"},
		{[]string{"--pr", "x"}, "error invalid argument: --pr x"},
		{[]string{"-jx"}, "error invalid option: -x"},
		{[]string{"--session", "a", "--session", "b", "-s", "c"}, `ok map[] ["a" "b" "c"] []`},
		{[]string{"-j-w"}, `ok map[json:true write:true] [] []`},
		{[]string{"-j-", "5"}, `ok map[json:true] [] ["5"]`},
		{[]string{"--write="}, "error needless argument: --write="},
		{[]string{"-p5", "-j"}, `ok map[json:true pr:5] [] []`},
	} {
		if got := outcome(Parse(c.args, flagSpec)); got != c.want {
			t.Errorf("%q: got %s, want %s", c.args, got, c.want)
		}
	}
}

// Ruby under POSIXLY_CORRECT (order!, not permute!).
func TestParseStopsAtTheFirstNonOptionUnderPOSIXLYCORRECT(t *testing.T) {
	posix := flagSpec
	posix.Posix = true
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"5", "--write"}, `ok map[] [] ["5" "--write"]`},
		{[]string{"--write", "5", "--", "--write"}, `ok map[write:true] [] ["5" "--" "--write"]`},
		{[]string{"--write", "--", "5"}, `ok map[write:true] [] ["5"]`},
		{[]string{"-", "--write"}, `ok map[] [] ["-" "--write"]`},
	} {
		if got := outcome(Parse(c.args, posix)); got != c.want {
			t.Errorf("%q: got %s, want %s", c.args, got, c.want)
		}
	}
}

func TestHelpPrintsDescriptionsAtColumn38(t *testing.T) {
	_, err := Parse([]string{"-h"}, flagSpec)
	var ex *Exit
	want := "Usage: t [<pr>] [options]\n        --pr N\n        --session ID                 a session id\n        --json\n" +
		"        --write                      replace it\n"
	if !errors.As(err, &ex) || ex.Code != 0 || ex.Stdout != want {
		t.Errorf("help = %#v", err)
	}
	// An option is run as it is read: a bad value before -h fails first.
	if _, err := Parse([]string{"--pr", "x", "-h"}, flagSpec); !reflect.DeepEqual(outcome(nil, err), "error invalid argument: --pr x") {
		t.Errorf("--pr x -h: %v", err)
	}
	if _, err := Parse([]string{"-h", "--pr", "x"}, flagSpec); !errors.As(err, &ex) || ex.Code != 0 {
		t.Errorf("-h --pr x: %v", err)
	}
}

func TestAFlagWhoseCheckFailsIsAnInvalidArgument(t *testing.T) {
	spec := Spec{Prog: "t", Banner: "Usage: t", UTF8: true, Opts: []Opt{
		{Name: "json", Flag: true, Check: func(string) error { return errors.New("no") }},
	}}
	for _, args := range [][]string{{"--json"}, {"-j"}} {
		_, err := Parse(args, spec)
		var pe *Error
		if !errors.As(err, &pe) || pe.Msg != "invalid argument: "+args[0] {
			t.Errorf("Parse(%q) = %v", args, err)
		}
	}
}
