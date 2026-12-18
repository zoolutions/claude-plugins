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

var testSpec = Spec{Opts: testOpts, Prog: "prog", Banner: "usage: prog [opts]", UTF8: true}

// zshScript is what --*-completion-zsh=name prints for testOpts.
func zshScript(name string) string {
	return "#compdef " + name + "\n\ntypeset -A opt_args\nlocal context state line\n\n_arguments -s -S \\\n" +
		"  \"--notes[]\" \\\n  \"--estimate[]\" \\\n  \"--issue[]\" \\\n  \"--repo[]\" \\\n" +
		"  \"--validator[]\" \\\n  \"--review[]\" \\\n  '*:file:_files' && return 0\n"
}

const testHelp = "usage: prog [opts]\n        --notes FILE\n        --estimate FILE\n        --issue N\n" +
	"        --repo OWNER/NAME\n        --validator N\n        --review N\n"

// describe renders Parse's outcome as the Ruby probe printed it: the options
// set and the leftover arguments, the ParseError message, or the exit.
func describe(p *Parsed, err error) string {
	var ex *Exit
	var pe *Error
	var re *Raise
	switch {
	case errors.As(err, &ex):
		return fmt.Sprintf("exit %d stdout=%q stderr=%q", ex.Code, ex.Stdout, ex.Stderr)
	case errors.As(err, &pe):
		return "error " + pe.Msg
	case errors.As(err, &re):
		return "raise " + re.Msg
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
		// The short -h is help unless "=" follows it.
		{[]string{"-h="}, `error needless argument: -h=`},
		{[]string{"-h=x"}, `error needless argument: -h=x`},
		{[]string{"-hx"}, help},
		{[]string{"-h-"}, help},
		{[]string{"-*"}, `error ambiguous option: -*`},
		// Completion: each word cut short, "_" read as "-", Unicode case folding.
		{[]string{"--n-x"}, `error invalid option: --n-x`},
		{[]string{"--val_"}, `error invalid option: --val_`},
		{[]string{"--va-l", "1"}, `error invalid option: --va-l`},
		{[]string{"--v.", "1"}, `error invalid option: --v.`},
		{[]string{"--v-", "1"}, `error invalid option: --v-`},
		{[]string{"--re-v", "1"}, `error invalid option: --re-v`},
		{[]string{"--ISS", "1"}, `ok issue=1 rest=[]`},
		{[]string{"--i\u017f", "1"}, `ok issue=1 rest=[]`},
		{[]string{"--e\u017f", "x"}, `ok estimate=x rest=[]`},
		{[]string{"--\u017f"}, "error invalid option: --\u017f"},
		{[]string{"--e\ufb06", "x"}, `ok estimate=x rest=[]`},
		{[]string{"--e\ufb05", "x"}, `ok estimate=x rest=[]`},
		{[]string{"--e\ufb06imate", "x"}, `ok estimate=x rest=[]`},
		{[]string{"--i\u00df", "1"}, `ok issue=1 rest=[]`},
		{[]string{"--i\u1e9e", "1"}, `ok issue=1 rest=[]`},
		{[]string{"--i\u00dfue", "1"}, `ok issue=1 rest=[]`},
		{[]string{"--\ufb06"}, "error invalid option: --\ufb06"},
		{[]string{"--V\ufb06"}, "error invalid option: --V\ufb06"},
		{[]string{"--eST", "x"}, `ok estimate=x rest=[]`},
		{[]string{"--v\u00e9", "1"}, "error invalid option: --v\u00e9"},
		{[]string{"--\nnotes", "x"}, "error invalid option: --\nnotes"}, // Ruby adds "Did you mean?  notes"
		{[]string{"-\n"}, "error invalid option: -\n"},
		{[]string{"--*", "x"}, `error ambiguous option: --*`},
		{[]string{"--*-c"}, `error ambiguous option: --*-c`},
		{[]string{"--*-zsh"}, `error invalid option: --*-zsh`},
		{[]string{"--*-b=--v"}, `error invalid option: --*-b=--v`},
		// --*-completion-bash=WORD prints the long options WORD completes to.
		{[]string{"--*-completion-bash=--v"}, `exit 0 stdout="--validator\n" stderr=""`},
		{[]string{"--*-completion-bash=--"}, `exit 0 stdout="--notes\n--estimate\n--issue\n--repo\n--validator\n--review\n" stderr=""`},
		{[]string{"--*-completion-bash=-"}, `exit 0 stdout="--notes\n--estimate\n--issue\n--repo\n--validator\n--review\n" stderr=""`},
		{[]string{"--*-completion-bash="}, `exit 0 stdout="" stderr=""`},
		{[]string{"--*-completion-bash"}, `error missing argument: --*-completion-bash`},
		{[]string{"--*-completion-bash", "--v"}, `exit 0 stdout="--validator\n" stderr=""`},
		{[]string{"--*-completion-bash=--no"}, `exit 0 stdout="--notes\n" stderr=""`},
		{[]string{"--*-completion-bash=--no=x"}, `exit 0 stdout="--notes\n" stderr=""`},
		{[]string{"--*-completion-bash=--r"}, `exit 0 stdout="--repo\n--review\n" stderr=""`},
		{[]string{"--*-completion-bash=--V"}, `exit 0 stdout="--validator\n" stderr=""`},
		{[]string{"--*-completion-bash=--h"}, `exit 0 stdout="" stderr=""`},
		{[]string{"--*-completion-bash=--ver"}, `exit 0 stdout="" stderr=""`},
		{[]string{"--*-completion-bash=--n-x"}, `exit 0 stdout="" stderr=""`},
		{[]string{"--*-completion-bash=--va_"}, `exit 0 stdout="" stderr=""`},
		{[]string{"--*-completion-bash=--*"}, `exit 0 stdout="" stderr=""`},
		{[]string{"--*-completion-bash=--\u017fx"}, `exit 0 stdout="" stderr=""`},
		{[]string{"--*-completion-bash=-v"}, `exit 0 stdout="" stderr=""`},
		{[]string{"--*-completion-bash=-x"}, `exit 0 stdout="" stderr=""`},
		{[]string{"--*-completion-bash=x"}, `exit 0 stdout="" stderr=""`},
		{[]string{"--*-completion-b=--v"}, `exit 0 stdout="--validator\n" stderr=""`},
		{[]string{"--*-c-b=--v"}, `exit 0 stdout="--validator\n" stderr=""`},
		{[]string{"--*_completion_bash=--v"}, `exit 0 stdout="--validator\n" stderr=""`},
		{[]string{"--*-COMPLETION-BASH=--v"}, `exit 0 stdout="--validator\n" stderr=""`},
		{[]string{"--*-completion-ba\u017fh=--v"}, `exit 0 stdout="--validator\n" stderr=""`},
		// --*-completion-zsh[=NAME] prints a zsh completion script.
		{[]string{"--*-completion-zsh"}, "exit 0 stdout=" + fmt.Sprintf("%q", zshScript("")) + ` stderr=""`},
		{[]string{"--*-completion-zsh", "x"}, "exit 0 stdout=" + fmt.Sprintf("%q", zshScript("")) + ` stderr=""`},
		{[]string{"--*-completion-zsh="}, "exit 0 stdout=" + fmt.Sprintf("%q", zshScript("")) + ` stderr=""`},
		{[]string{"--*-completion-zsh=a:b"}, "exit 0 stdout=" + fmt.Sprintf("%q", zshScript("a:b")) + ` stderr=""`},
		// An argument that is not UTF-8 raises under a UTF-8 locale; after "--" it is left alone.
		{[]string{"--notes", "n.md", "\xff"}, `raise ArgumentError: invalid byte sequence in UTF-8`},
		{[]string{"--validator", "\xff"}, `raise ArgumentError: invalid byte sequence in UTF-8`},
		{[]string{"--notes", "\xff"}, `raise ArgumentError: invalid byte sequence in UTF-8`},
		{[]string{"--\xff"}, `raise ArgumentError: invalid byte sequence in UTF-8`},
		{[]string{"-\xff"}, `raise ArgumentError: invalid byte sequence in UTF-8`},
		{[]string{"--notes=\xff"}, `raise ArgumentError: invalid byte sequence in UTF-8`},
		{[]string{"-v\xff"}, `raise ArgumentError: invalid byte sequence in UTF-8`},
		{[]string{"x\xff"}, `raise ArgumentError: invalid byte sequence in UTF-8`},
		{[]string{"--repo", "a\xff"}, `raise ArgumentError: invalid byte sequence in UTF-8`},
		{[]string{"--", "\xff"}, `ok  rest=["\xff"]`},
		{[]string{"--bogus", "\xff"}, `error invalid option: --bogus`},
		{[]string{"--help", "\xff"}, help},
	} {
		p, err := Parse(tc.args, testSpec)
		if got := describe(p, err); got != tc.want {
			t.Errorf("Parse(%q)\n got %s\nwant %s", tc.args, got, tc.want)
		}
	}
}

func TestParseUnderTheCLocale(t *testing.T) {
	// Ruby's ARGV is then US-ASCII: no Unicode case folding, and bytes that
	// are not UTF-8 are no error.
	spec := testSpec
	spec.UTF8 = false
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--i\u017f", "1"}, "error invalid option: --i\u017f"},
		{[]string{"--i\u00df", "1"}, "error invalid option: --i\u00df"},
		{[]string{"--e\ufb06", "x"}, "error invalid option: --e\ufb06"},
		{[]string{"--ISS", "1"}, `ok issue=1 rest=[]`},
		{[]string{"--*-completion-bash=--i\u017f"}, `exit 0 stdout="" stderr=""`},
		{[]string{"--notes", "n.md", "\xff"}, `ok notes=n.md rest=["\xff"]`},
		{[]string{"--\xff"}, "error invalid option: --\xff"},
	} {
		p, err := Parse(tc.args, spec)
		if got := describe(p, err); got != tc.want {
			t.Errorf("Parse(%q)\n got %s\nwant %s", tc.args, got, tc.want)
		}
	}
}

func TestParseAShortOptionThatIsDeclared(t *testing.T) {
	// A declared option that starts with h takes -h from the built-in help.
	spec := testSpec
	spec.Opts = append([]Opt{{Name: "hours", Arg: "N", Integer: true}}, testOpts...)
	help := "exit 0 stdout=" + fmt.Sprintf("%q", "usage: prog [opts]\n        --hours N\n"+strings.TrimPrefix(testHelp, "usage: prog [opts]\n")) + ` stderr=""`
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-h", "3"}, `ok hours=3 rest=[]`},
		{[]string{"--h", "3"}, `ok hours=3 rest=[]`},
		{[]string{"-h3"}, `ok hours=3 rest=[]`},
		{[]string{"-h=3"}, `error invalid argument: -h=3`},
		{[]string{"--he", "3"}, help},
		{[]string{"--help"}, help},
	} {
		p, err := Parse(tc.args, spec)
		if got := describe(p, err); got != tc.want {
			t.Errorf("Parse(%q)\n got %s\nwant %s", tc.args, got, tc.want)
		}
	}
}

func TestParseLeavesArgsAlone(t *testing.T) {
	args := []string{"--notes", "n.md", "x"}
	if _, err := Parse(args, testSpec); err != nil {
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
