package budget

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

func ghJSON(body string, comments ...string) string {
	type comment struct {
		Body string `json:"body"`
	}
	cs := []comment{}
	for _, b := range comments {
		cs = append(cs, comment{b})
	}
	out, _ := json.Marshal(map[string]any{"body": body, "comments": cs})
	return string(out)
}

func answered(out string) sys.RunResult { return sys.RunResult{Stdout: []byte(out)} }

var ghView = []string{"gh", "issue", "view", "47", "--json", "body,comments"}

// The issue's estimate as /flow:effort finds it: the latest comment whose
// table parses, else the body.
func TestIssueTextSkipsACommentWhoseTableDoesNotParse(t *testing.T) {
	body := table("| Active time | 1–2 h |")
	good := table("| Active time | 3–5 h |")
	empty := "## Estimate\n\nTo be decided.\n"
	sized := table("| Size | M |")
	for _, tc := range []struct {
		name   string
		result sys.RunResult
		want   string
		ok     bool
	}{
		{"a comment without a table falls back to the body", answered(ghJSON(body, empty)), body, true},
		{"a parsing comment beats a later one that does not", answered(ghJSON(body, good, empty)), good, true},
		{"the latest parsing comment wins, a size alone parses", answered(ghJSON(body, good, sized)), sized, true},
		{"gh fails", sys.RunResult{ExitCode: 1, Stdout: []byte(ghJSON(body))}, "", false},
		{"gh is missing", sys.RunResult{ExitCode: -1, StartErr: errors.New("not found")}, "", false},
		{"not JSON", answered("not json"), "", false},
		{"empty output", answered(""), "", false},
		{"duplicate keys", answered(`{"body":"a","body":"b"}`), "", false},
		{"a lone surrogate", answered(`{"body":"\ud800"}`), "", false},
		{"nesting past 100", answered(`{"body":"b","comments":` + nested(101) + `}`), "", false},
		{"invalid UTF-8 is scrubbed first", answered("{\"body\":\"a\xffb\"}"), "a\uFFFDb", true},
		{"a JSON string is indexed as Ruby does", answered(`"a body"`), "body", true},
		{"a JSON string without it", answered(`"abc"`), "", true},
		{"comments null", answered(`{"body":"b","comments":null}`), "b", true},
		{"no comments key", answered(`{"body":"b"}`), "b", true},
		{"an empty comments object", answered(`{"body":"b","comments":{}}`), "b", true},
		{"a comments string is one comment", answered(`{"body":"b","comments":"x"}`), "b", true},
		{"a comment that is a string", answered(`{"body":"b","comments":["has body"]}`), "b", true},
		{"a comment without a body", answered(`{"body":"b","comments":[{}]}`), "b", true},
		{"a null body", answered(`{"body":null,"comments":[]}`), "", true},
		{"a number body", answered(`{"body":5,"comments":[]}`), "", true},
	} {
		f := sysfake.New()
		f.Script(tc.result, ghView...)
		got, ok, err := IssueText(f, n(47), nil)
		if err != nil || ok != tc.ok || got != tc.want {
			t.Errorf("%s: got (%q, %v, %v), want (%q, %v)", tc.name, got, ok, err, tc.want, tc.ok)
		}
		if len(f.Runs) != 1 || !reflect.DeepEqual(f.Runs[0].Argv, ghView) {
			t.Errorf("%s: runs %+v", tc.name, f.Runs)
		}
	}
}

func nested(depth int) string {
	s := "1"
	for i := 0; i < depth; i++ {
		s = "[" + s + "]"
	}
	return s
}

func TestIssueTextPassesTheRepo(t *testing.T) {
	f := sysfake.New()
	argv := []string{"gh", "issue", "view", "99999999999999999999", "--json", "body,comments", "-R", "acme/widgets"}
	f.Script(answered(`{"body":"x","comments":[]}`), argv...)
	repo := "acme/widgets"
	if got, ok, err := IssueText(f, bigOf("99999999999999999999"), &repo); got != "x" || !ok || err != nil {
		t.Errorf("got (%q, %v, %v)", got, ok, err)
	}
	if len(f.Runs) != 1 || !reflect.DeepEqual(f.Runs[0].Argv, argv) || f.Runs[0].Timeout != 0 {
		t.Errorf("runs %+v", f.Runs)
	}
}

// Valid JSON the script cannot index raises out of issue_text: main warns
// and prints no line at all.
func TestIssueTextRaisesWhereRubyRaises(t *testing.T) {
	for _, out := range []string{
		`null`, `5`, `5.5`, `true`, `[1]`, `[]`,
		`{"comments":[null]}`, `{"comments":[3]}`, `{"comments":[3.5]}`, `{"comments":[1e999]}`, `{"comments":[true]}`,
		`{"comments":[[1]]}`, `{"comments":{"a":1}}`, `{"comments":5}`, `{"comments":true}`,
	} {
		f := sysfake.New()
		f.Script(answered(out), ghView...)
		if _, _, err := IssueText(f, n(47), nil); err == nil {
			t.Errorf("%s: no error", out)
		}
	}
}
