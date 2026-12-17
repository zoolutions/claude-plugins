package rubyish

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
)

var testOpts = []Opt{
	{Name: "notes", Arg: "FILE"},
	{Name: "estimate", Arg: "FILE"},
	{Name: "issue", Arg: "N", Integer: true},
	{Name: "repo", Arg: "OWNER/NAME"},
	{Name: "validator", Arg: "N", Integer: true},
	{Name: "review", Arg: "N", Integer: true},
}

const testHelp = "usage: prog [opts]\n        --notes FILE\n        --estimate FILE\n        --issue N\n" +
	"        --repo OWNER/NAME\n        --validator N\n        --review N\n"

// describe renders Parse's outcome as the Ruby probe printed it: the options
// set and the leftover arguments, the ParseError message, or the exit.
func describe(p *Parsed, err error) string {
	var ex *Exit
	var pe *Error
	switch {
	case errors.As(err, &ex):
		return fmt.Sprintf("exit %d stdout=%q stderr=%q", ex.Code, ex.Stdout, ex.Stderr)
	case errors.As(err, &pe):
		return "error " + pe.Msg
	case err != nil:
		return "unexpected " + err.Error()
	}
	var set []string
	for k, v := range p.Strings {
		set = append(set, k+"="+v)
	}
	for k, v := range p.Integers {
		set = append(set, k+"="+v.String())
	}
	sort.Strings(set)
	return fmt.Sprintf("ok %s rest=%q", strings.Join(set, ","), p.Rest)
}

// Each row is what Ruby 3.4's OptionParser did with the same declarations
// (`o.on("--notes FILE")`, `o.on("--issue N", Integer)`, ...).
func TestParseMatchesOptionParser(t *testing.T) {
	help := fmt.Sprintf("exit 0 stdout=%q stderr=\"\"", testHelp)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--notes", "n.md"}, `ok notes=n.md rest=[]`},
		{[]string{"--notes=n.md"}, `ok notes=n.md rest=[]`},
		{[]string{"--no", "n.md"}, `ok notes=n.md rest=[]`},
		{[]string{"--n", "n.md"}, `ok notes=n.md rest=[]`},
		{[]string{"--NOTES", "n.md"}, `ok notes=n.md rest=[]`},
		{[]string{"--Notes", "x"}, `ok notes=x rest=[]`},
		{[]string{"--val", "3"}, `ok validator=3 rest=[]`},
		{[]string{"--v", "3"}, `ok validator=3 rest=[]`},
		{[]string{"--VALIDATOR", "3"}, `ok validator=3 rest=[]`},
		{[]string{"--re", "2"}, `error ambiguous option: --re`},
		{[]string{"--r", "2"}, `error ambiguous option: --r`},
		{[]string{"-n", "n.md"}, `ok notes=n.md rest=[]`},
		{[]string{"-nn.md"}, `ok notes=n.md rest=[]`},
		{[]string{"-n=n.md"}, `ok notes==n.md rest=[]`},
		{[]string{"-v3"}, `ok validator=3 rest=[]`},
		{[]string{"-v=3"}, `error invalid argument: -v=3`},
		{[]string{"-v", "3"}, `ok validator=3 rest=[]`},
		{[]string{"-i", "a/b"}, `error invalid argument: -i a/b`},
		{[]string{"-ia/b"}, `error invalid argument: -ia/b`},
		{[]string{"--issue", "a/b"}, `error invalid argument: --issue a/b`},
		{[]string{"--issue=a/b"}, `error invalid argument: --issue=a/b`},
		{[]string{"--validator", "010"}, `ok validator=8 rest=[]`},
		{[]string{"--validator", "08"}, `error invalid argument: --validator 08`},
		{[]string{"--validator", "0o7"}, `error invalid argument: --validator 0o7`},
		{[]string{"--validator", "0x10"}, `ok validator=16 rest=[]`},
		{[]string{"--validator", "0X1F"}, `ok validator=31 rest=[]`},
		{[]string{"--validator", "0b11"}, `ok validator=3 rest=[]`},
		{[]string{"--validator", "0B1"}, `ok validator=1 rest=[]`},
		{[]string{"--validator", "1_0"}, `ok validator=10 rest=[]`},
		{[]string{"--validator", "1__0"}, `error invalid argument: --validator 1__0`},
		{[]string{"--validator", "+3"}, `ok validator=3 rest=[]`},
		{[]string{"--validator", "-3"}, `ok validator=-3 rest=[]`},
		{[]string{"--validator", "99999999999999999999"}, `ok validator=99999999999999999999 rest=[]`},
		{[]string{"--validator", "3.0"}, `error invalid argument: --validator 3.0`},
		{[]string{"--validator", "many"}, `error invalid argument: --validator many`},
		{[]string{"--validator", ""}, `error invalid argument: --validator `},
		{[]string{"--validator", " 3"}, `error invalid argument: --validator  3`},
		{[]string{"--validator=-2"}, `ok validator=-2 rest=[]`},
		{[]string{"--validator", "-2"}, `ok validator=-2 rest=[]`},
		{[]string{"--validator"}, `error missing argument: --validator`},
		{[]string{"--notes"}, `error missing argument: --notes`},
		{[]string{"-n"}, `error missing argument: -n`},
		{[]string{"--bogus"}, `error invalid option: --bogus`},
		{[]string{"--bogus=1"}, `error invalid option: --bogus=1`},
		{[]string{"--no-notes"}, `error invalid option: --no-notes`}, // Ruby adds "Did you mean?  notes"
		{[]string{"--é"}, `error invalid option: --é`},
		{[]string{"-x"}, `error invalid option: -x`},
		{[]string{"-é"}, `error invalid option: -é`},
		{[]string{"-abc"}, `error invalid option: -abc`},
		{[]string{"-V"}, `error invalid option: -V`},
		{[]string{"-5"}, `error invalid option: -5`},
		{[]string{"-r", "1"}, `error ambiguous option: -r`},
		{[]string{"-validator", "3"}, `error invalid argument: -validator`},
		{[]string{"--="}, `error needless argument: --=`},
		{[]string{"--=5"}, `error needless argument: --=5`},
		{[]string{"--help"}, help},
		{[]string{"--he"}, help},
		{[]string{"-h"}, help},
		{[]string{"-h3"}, help},
		{[]string{"--help=1"}, `error needless argument: --help=1`},
		{[]string{"--version"}, `exit 1 stdout="" stderr="prog: version unknown\n"`},
		{[]string{"--vers"}, `exit 1 stdout="" stderr="prog: version unknown\n"`},
		{[]string{"--version=2"}, `exit 1 stdout="" stderr="prog: no version found in package 2\n"`},
		{[]string{"a", "b"}, `ok  rest=["a" "b"]`},
		{[]string{"--notes", "a", "extra"}, `ok notes=a rest=["extra"]`},
		{[]string{"--", "--notes"}, `ok  rest=["--notes"]`},
		{[]string{"-"}, `ok  rest=["-"]`},
		{[]string{"--"}, `ok  rest=[]`},
		{[]string{"--e", "x"}, `ok estimate=x rest=[]`},
		{[]string{"--es", "x"}, `ok estimate=x rest=[]`},
		{[]string{"--i", "7"}, `ok issue=7 rest=[]`},
		{[]string{"-e", "x"}, `ok estimate=x rest=[]`},
		{[]string{"--notes=n.md=x"}, `ok notes=n.md=x rest=[]`},
		{[]string{"--notes=a", "--notes", "b"}, `ok notes=b rest=[]`},
	} {
		p, err := Parse(tc.args, testOpts, "prog", "usage: prog [opts]")
		if got := describe(p, err); got != tc.want {
			t.Errorf("Parse(%q)\n got %s\nwant %s", tc.args, got, tc.want)
		}
	}
}

func TestParseLeavesArgsAlone(t *testing.T) {
	args := []string{"--notes", "n.md", "x"}
	if _, err := Parse(args, testOpts, "prog", "b"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(args, []string{"--notes", "n.md", "x"}) {
		t.Errorf("Parse changed its argument: %q", args)
	}
}

func TestErrorTexts(t *testing.T) {
	if (&Error{Msg: "invalid option: -x"}).Error() != "invalid option: -x" || (&Exit{Code: 1}).Error() != "exit 1" {
		t.Error("Error() texts")
	}
}

func TestInteger(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string // "" when OptionParser refuses it
	}{
		{"0", "0"}, {"-0", "0"}, {"+4", "4"}, {"010", "8"}, {"0_7", "7"}, {"08", ""}, {"0o7", ""},
		{"0x1f", "31"}, {"0x1_f", "31"}, {"0x", ""}, {"0b", ""}, {"0b2", ""}, {"1_000", "1000"}, {"_1", ""}, {"1_", ""},
		{"٣", ""}, {"２", ""}, {"1e3", ""}, {"", ""}, {"-", ""}, {"0xG", ""},
	} {
		v, ok := Integer(tc.in)
		got := ""
		if ok {
			got = v.String()
		}
		if got != tc.want {
			t.Errorf("Integer(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
