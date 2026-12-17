package budget

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

func fake(files map[string]string) *sysfake.Fake {
	f := sysfake.New()
	f.Clock = now
	f.Cwd = "/work"
	for name, text := range files {
		f.Files["/work/"+name] = []byte(text)
	}
	return f
}

func run(f *sysfake.Fake, args ...string) (stdout, stderr string, code int) {
	var out, errOut bytes.Buffer
	code = Run(f, args, strings.NewReader(""), &out, &errOut)
	return out.String(), errOut.String(), code
}

const wholeLine = "Budget: 1.4 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2\n"

func TestRunReadsTheNotesFile(t *testing.T) {
	f := fake(map[string]string{"implementation-notes.md": notes(start14, full)})
	if out, errOut, code := run(f, "--validator", "1"); out != wholeLine || errOut != "" || code != 0 {
		t.Errorf("got (%q, %q, %d)", out, errOut, code)
	}
}

func TestRunFollowsASymlinkedNotesFile(t *testing.T) {
	f := fake(map[string]string{"real.md": notes(start14, full)})
	f.Links["/work/implementation-notes.md"] = "real.md"
	if out, _, _ := run(f, "--validator", "1"); out != wholeLine {
		t.Errorf("got %q", out)
	}
}

func TestRunWithoutANotesFilePrintsNothing(t *testing.T) {
	for _, args := range [][]string{nil, {"--notes", "missing.md"}, {"--notes", ""}, {"--notes", "."}, {"--notes", "dir"}} {
		f := fake(nil)
		f.Dirs["/work/dir"] = true
		if out, errOut, code := run(f, args...); out != "" || errOut != "" || code != 0 {
			t.Errorf("%q: got (%q, %q, %d)", args, out, errOut, code)
		}
		if len(f.Runs) != 0 {
			t.Errorf("%q: ran %+v", args, f.Runs)
		}
	}
}

func TestRunScrubsInvalidUTF8(t *testing.T) {
	f := fake(map[string]string{"implementation-notes.md": notes(start14, "| Active time | 2–4 h\xff\xe3\x81 |")})
	if out, _, _ := run(f); out != "Budget: 1.4 h of 2–4 h\uFFFD\uFFFD\n" {
		t.Errorf("got %q", out)
	}
}

// --issue reaches gh only when neither the notes nor --estimate FILE (when it
// can be read) hold a table.
func TestRunTheEstimateFallbacks(t *testing.T) {
	ghBody := ghJSON(table("| Active time | 1–2 h |"))
	for _, tc := range []struct {
		name  string
		files map[string]string
		args  []string
		gh    *sys.RunResult
		want  string
		ran   [][]string
	}{
		{"the estimate file", map[string]string{"implementation-notes.md": notes("2026-12-10T11:50:00Z", ""), "plan.md": table("| Active time | 1–2 h |")},
			[]string{"--estimate", "plan.md"}, nil, "Budget: 10 min of 1–2 h\n", nil},
		{"the issue", map[string]string{"implementation-notes.md": notes(start14+" (#47)", "")},
			[]string{"--issue", "47"}, ptr(answered(ghBody)), "Budget: 1.4 h of 1–2 h\n", [][]string{ghView}},
		{"the issue in another repository", map[string]string{"implementation-notes.md": notes(start14, "")},
			[]string{"--repo", "acme/w", "--issue=0x2F"}, nil, "Budget: 1.4 h elapsed (no estimate)\n",
			[][]string{append(append([]string{}, ghView...), "-R", "acme/w")}},
		{"an empty repo is still passed", map[string]string{"implementation-notes.md": notes(start14, "")},
			[]string{"--issue", "47", "--repo", ""}, nil, "Budget: 1.4 h elapsed (no estimate)\n",
			[][]string{append(append([]string{}, ghView...), "-R", "")}},
		{"the notes' own table skips gh", map[string]string{"implementation-notes.md": notes(start14, full)},
			[]string{"--issue", "47"}, nil, strings.Replace(wholeLine, "validator 1", "validator 0", 1), nil},
		{"an unparsable notes table does not", map[string]string{"implementation-notes.md": notes(start14, "| Active time | a while |")},
			[]string{"--issue", "47"}, ptr(answered(ghBody)), "Budget: 1.4 h of 1–2 h\n", [][]string{ghView}},
		{"a readable estimate file without a table skips gh",
			map[string]string{"implementation-notes.md": notes(start14, ""), "p.md": "nothing"},
			[]string{"--issue", "47", "--estimate", "p.md"}, nil, "Budget: 1.4 h elapsed (no estimate)\n", nil},
		{"an empty estimate file is read and skips gh",
			map[string]string{"implementation-notes.md": notes(start14, ""), "p.md": ""},
			[]string{"--issue", "47", "--estimate", "p.md"}, nil, "Budget: 1.4 h elapsed (no estimate)\n", nil},
		{"an estimate file that is not there falls to gh", map[string]string{"implementation-notes.md": notes(start14, "")},
			[]string{"--issue", "47", "--estimate", "gone.md"}, ptr(answered(ghBody)), "Budget: 1.4 h of 1–2 h\n", [][]string{ghView}},
		{"gh failing leaves the elapsed time", map[string]string{"implementation-notes.md": notes(start14, "")},
			[]string{"--issue", "47"}, &sys.RunResult{ExitCode: 1}, "Budget: 1.4 h elapsed (no estimate)\n", [][]string{ghView}},
		{"a foreign stamp prints nothing, after asking gh", map[string]string{"implementation-notes.md": notes(start14+" (#12)", "")},
			[]string{"--issue", "47"}, ptr(answered(ghBody)), "", [][]string{ghView}},
		{"issue 0 still asks", map[string]string{"implementation-notes.md": notes(start14, "")},
			[]string{"--issue", "-0"}, nil, "Budget: 1.4 h elapsed (no estimate)\n",
			[][]string{{"gh", "issue", "view", "0", "--json", "body,comments"}}},
	} {
		f := fake(tc.files)
		if tc.gh != nil {
			f.Script(*tc.gh, ghView...)
		}
		out, errOut, code := run(f, tc.args...)
		if out != tc.want || errOut != "" || code != 0 {
			t.Errorf("%s: got (%q, %q, %d), want %q", tc.name, out, errOut, code, tc.want)
		}
		var ran [][]string
		for _, r := range f.Runs {
			ran = append(ran, r.Argv)
		}
		if !reflect.DeepEqual(ran, tc.ran) {
			t.Errorf("%s: ran %q, want %q", tc.name, ran, tc.ran)
		}
	}
}

func ptr(r sys.RunResult) *sys.RunResult { return &r }

// Valid JSON that is not an issue makes Ruby raise: warned, no line, exit 0.
func TestRunWarnsWhenGhAnswersSomethingElse(t *testing.T) {
	f := fake(map[string]string{"implementation-notes.md": notes(start14, "")})
	f.Script(answered("null"), ghView...)
	out, errOut, code := run(f, "--issue", "47")
	if out != "" || code != 0 || !strings.HasPrefix(errOut, "budget.rb: ") || !strings.HasSuffix(errOut, " (no budget line)\n") {
		t.Errorf("got (%q, %q, %d)", out, errOut, code)
	}
}

const usage = "usage: budget.rb [--notes FILE] [--estimate FILE | --issue N [--repo OWNER/NAME]] [--validator N] [--review N]\n"

func TestRunCommandLine(t *testing.T) {
	help := usage + "        --notes FILE\n        --estimate FILE\n        --issue N\n        --repo OWNER/NAME\n" +
		"        --validator N\n        --review N\n"
	for _, tc := range []struct {
		args         []string
		out, errOut  string
		code         int
		notesInNotes bool
	}{
		{[]string{"--validator", "many"}, "", "budget.rb: invalid argument: --validator many\n", 2, false},
		{[]string{"--validator=many"}, "", "budget.rb: invalid argument: --validator=many\n", 2, false},
		{[]string{"--bogus"}, "", "budget.rb: invalid option: --bogus\n", 2, false},
		{[]string{"--notes"}, "", "budget.rb: missing argument: --notes\n", 2, false},
		{[]string{"--r", "x"}, "", "budget.rb: ambiguous option: --r\n", 2, false},
		{[]string{"extra", "more"}, "", "budget.rb: invalid argument: extra more\n", 2, false},
		{[]string{"--notes", "n.md", "extra"}, "", "budget.rb: invalid argument: extra\n", 2, false},
		{[]string{"--", "--notes"}, "", "budget.rb: invalid argument: --notes\n", 2, false},
		{[]string{"--"}, "", "", 0, false},
		{[]string{"--help"}, help, "", 0, false},
		{[]string{"-h"}, help, "", 0, false},
		{[]string{"--help=1"}, "", "budget.rb: needless argument: --help=1\n", 2, false},
		{[]string{"--version"}, "", "budget.rb: version unknown\n", 1, false},
		{[]string{"-n", "n.md", "-v", "1"}, wholeLine, "", 0, true},
		{[]string{"--valid", "0x1", "--no=n.md"}, wholeLine, "", 0, true},
		{[]string{"-n=n.md"}, "", "", 0, true}, // the file "=n.md"
		{[]string{"-v=3"}, "", "budget.rb: invalid argument: -v=3\n", 2, false},
	} {
		f := fake(nil)
		if tc.notesInNotes {
			f.Files["/work/n.md"] = []byte(notes(start14, full))
		}
		if out, errOut, code := run(f, tc.args...); out != tc.out || errOut != tc.errOut || code != tc.code {
			t.Errorf("%q: got (%q, %q, %d), want (%q, %q, %d)", tc.args, out, errOut, code, tc.out, tc.errOut, tc.code)
		}
	}
}

func TestRunArgumentsThatAreNotUTF8(t *testing.T) {
	// Under a UTF-8 locale Ruby's OptionParser raises ArgumentError on them,
	// which the script warns about; under C they are bytes, and a stray one
	// is a usage error.
	for _, tc := range []struct {
		os, locale, stderr string
		code               int
	}{
		{"darwin", "en_US.UTF-8", "budget.rb: ArgumentError: invalid byte sequence in UTF-8 (no budget line)\n", 0},
		{"darwin", "en_US.utf8", "budget.rb: invalid argument: \xff\n", 2},
		{"linux", "C.UTF-8", "budget.rb: ArgumentError: invalid byte sequence in UTF-8 (no budget line)\n", 0},
		{"linux", "en_US.UTF-8", "budget.rb: invalid argument: \xff\n", 2}, // not installed
		{"linux", "C", "budget.rb: invalid argument: \xff\n", 2},
	} {
		f := fake(map[string]string{"n.md": notes(start14, full)})
		f.OS = tc.os
		f.Env["LANG"] = tc.locale
		f.Files["/usr/share/locale/en_US.UTF-8/LC_CTYPE"] = []byte("ctype")
		if out, errOut, code := run(f, "--notes", "n.md", "\xff"); out != "" || errOut != tc.stderr || code != tc.code {
			t.Errorf("%s %s: got (%q, %q, %d)", tc.os, tc.locale, out, errOut, code)
		}
	}
}
