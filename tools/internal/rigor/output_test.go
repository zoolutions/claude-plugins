package rigor

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

func TestSinceOnTheCommandLine(t *testing.T) {
	r := newRepo(t)
	sha := r.validatedSHA()
	r.write("app/models/account.rb", "class Account\n  def y; end\nend\n")
	r.commit("own")
	if out, _, _ := cli(t, r.dir, "", nil, "--since", sha); out != "critical\n" {
		t.Fatalf("stdout %q", out)
	}
	_, stderr, code := cli(t, r.dir, "", nil, "--since", sha, "--files", "-")
	if code != 2 || !strings.Contains(strings.ToLower(stderr), "usage") {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
}

// --- output -----------------------------------------------------------------

func TestSummaryLine(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("app/services/payments/charge.rb", "class Charge\n  def call; end\nend\n")
	if got := Summary(r.classify(Options{})); got != "Rigor: critical — path app/services/payments/ (app/services/payments/charge.rb)" {
		t.Fatalf("summary %q", got)
	}
}

func TestSummaryCountsTheRest(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	for _, name := range []string{"a", "b", "c", "d"} {
		r.write("app/services/payments/"+name+".rb", name+"\n")
	}
	if got := Summary(r.classify(Options{})); !strings.HasSuffix(got, "+2 more") {
		t.Fatalf("summary %q", got)
	}
}

func TestSummaryOfAFallbackNamesWhy(t *testing.T) {
	r := newRepo(t)
	r.configure(config, "# no workflow\n")
	if got := Summary(r.classify(Options{})); !strings.HasPrefix(got, "Rigor: critical — fallback: no Rigor line") {
		t.Fatalf("summary %q", got)
	}
}

func TestTheCommandLine(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/guide.md", "changed\n")
	out, stderr, code := cli(t, r.dir, "", nil, "--base", "origin/main")
	if code != 0 || out != "light\n" {
		t.Fatalf("exit %d stdout %q stderr %q", code, out, stderr)
	}
	out, _, _ = cli(t, r.dir, "", nil, "--base", "origin/main", "--json", "--labels", "risk:high")
	var data struct {
		Tier, Default string
		Reasons       []map[string]any
	}
	if err := json.Unmarshal([]byte(out), &data); err != nil {
		t.Fatal(err)
	}
	labelled := false
	for _, x := range data.Reasons {
		labelled = labelled || x["kind"] == "label"
	}
	if data.Tier != "critical" || data.Default != "standard" || !labelled {
		t.Fatalf("json %s", out)
	}
	if out, _, _ = cli(t, r.dir, "app/models/posting.rb\n", nil, "--files", "-"); out != "critical\n" {
		t.Fatalf("--files stdout %q", out)
	}
	if out, _, _ = cli(t, r.dir, "", nil, "--base", "origin/main", "--summary"); out != "Rigor: light — path docs/** (docs/guide.md)\n" {
		t.Fatalf("--summary stdout %q", out)
	}
}

func TestFilesFromStdinKeepTheirSpaces(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	out, _, _ := cli(t, r.dir, "docs/a.md \n\n", nil, "--files", "-", "--json")
	var data struct{ Reasons []struct{ File string } }
	if err := json.Unmarshal([]byte(out), &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Reasons) != 1 || data.Reasons[0].File != "docs/a.md " {
		t.Fatalf("json %s", out)
	}
}

func TestAnArgumentThatIsNotUTF8PrintsCritical(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	utf8Env := []string{"LC_ALL=en_US.UTF-8", "LANG=en_US.UTF-8"}
	out, _, code := cli(t, r.dir, "", utf8Env, "--base", "origin/\xFF")
	if code != 0 || out != "critical\n" {
		t.Fatalf("exit %d stdout %q", code, out)
	}
	// What was parsed before the bad argument still sets the format.
	out, _, _ = cli(t, r.dir, "", utf8Env, "--json", "--base", "origin/\xFF")
	if !strings.Contains(out, `"match": "cannot read the arguments"`) {
		t.Fatalf("stdout %q", out)
	}
	if out, _, _ = cli(t, r.dir, "", utf8Env, "--base", "origin/\xFF", "--json"); out != "critical\n" {
		t.Fatalf("stdout %q", out)
	}
}

func TestAnUnknownFlagIsAUsageError(t *testing.T) {
	r := newRepo(t)
	_, stderr, code := cli(t, r.dir, "", nil, "--nope")
	if code != 2 || !strings.Contains(strings.ToLower(stderr), "usage") {
		t.Fatalf("exit %d stderr %q", code, stderr)
	}
}

func TestOutsideARepositoryPrintsCriticalAndExitsZero(t *testing.T) {
	out, _, code := cli(t, t.TempDir(), "", nil, "--base", "origin/main")
	if code != 0 || out != "critical\n" {
		t.Fatalf("exit %d stdout %q", code, out)
	}
}

// --- beyond rigor_test.rb -------------------------------------------------

func TestUsageErrors(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"--files", "x"}, {"--json=x"}, {"extra"}, {"--ba"}, {"-z"},
	} {
		if _, stderr, code := cli(t, dir, "", nil, args...); code != 2 || !strings.Contains(stderr, "usage: rigor.rb") {
			t.Errorf("%q: exit %d stderr %q", args, code, stderr)
		}
	}
}

func TestOptionForms(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/guide.md", "changed\n")
	for _, args := range [][]string{
		{"--ba", "origin/main"}, {"--base=origin/main"}, {"-borigin/main"}, {"--summary", "--json", "--summary"},
	} {
		out, stderr, code := cli(t, r.dir, "", nil, args...)
		want := "light\n"
		if args[0] == "--summary" {
			want = "Rigor: light — path docs/** (docs/guide.md)\n"
		}
		if code != 0 || out != want {
			t.Errorf("%q: exit %d stdout %q stderr %q", args, code, out, stderr)
		}
	}
}

func TestHelp(t *testing.T) {
	out, _, code := cli(t, t.TempDir(), "", nil, "--help")
	want := "usage: rigor.rb [--base <ref> | --files - | --since <sha>] [--labels a,b] [--config <path>] [--root <dir>] [--json | --summary]\n" +
		"        --base REF\n        --files SOURCE\n        --since SHA\n        --labels LIST\n        --config PATH\n        --root DIR\n        --json\n        --summary\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d stdout %q", code, out)
	}
}

func TestJSONOfAFallbackHasNullsAndEmptyWarnings(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	out, _, _ := cli(t, r.dir, "", nil, "--json")
	want := "{\n  \"tier\": \"standard\",\n  \"default\": \"standard\",\n  \"config\": \".github/review-rigor.yml\",\n  \"reasons\": [\n    {\n      \"tier\": \"standard\",\n      \"kind\": \"default\",\n      \"match\": \"no changed files\",\n      \"file\": null\n    }\n  ],\n  \"warnings\": []\n}\n"
	if out != want {
		t.Fatalf("stdout %q", out)
	}
}

func TestJSONEscapesPaths(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	out, _, _ := cli(t, r.dir, "a\"<>&\\b\x01.rb\n", nil, "--files", "-", "--json")
	if !strings.Contains(out, `"file": "a\"<>&\\b\u0001.rb"`) {
		t.Fatalf("stdout %q", out)
	}
}

func TestARubyOnlySignalIsABadSignal(t *testing.T) {
	r := newRepo(t)
	r.configure(strings.Replace(config, `"with_lock"`, `"a++"`, 1), agentsMD)
	r.write("docs/guide.md", "changed\n")
	out, _, code := cli(t, r.dir, "", nil, "--json")
	if code != 0 || !strings.Contains(out, `bad signal \"a++\": not supported: possessive quantifier`) {
		t.Fatalf("exit %d stdout %s", code, out)
	}
}

func TestYAMLForms(t *testing.T) {
	for _, tc := range []struct{ name, yaml, want string }{
		{"version 1.0", "version: 1.0\ndefault: light\n", ""},
		{"CRLF", "version: 1\r\ndefault: light\r\nlight:\r\n  paths: [\"**\"]\r\n", ""},
		{"a BOM counts as a column, as in Psych", "\uFEFFversion: 1\ndefault: light\n", "default nil is not one of"},
		{"a bare-string signal", "version: 1\ndefault: light\ncritical:\n  signals: with_lock\n", ""},
		{"an empty signals mapping", "version: 1\ndefault: light\ncritical:\n  signals: {}\n", ""},
		{"duplicate keys, the last wins", "version: 2\nversion: 1\ndefault: light\n", ""},
		{"an alias", "base: &b {default: light}\n<<: *b\n", "Alias parsing was not enabled"},
		{"<< without aliases", "<<: {version: 1, default: light}\n", ""},
		{"y is a string", "version: 1\ndefault: y\n", `default "y" is not one of light, standard, critical`},
		{"version yes", "version: yes\ndefault: light\n", "version true, want 1"},
		{"a symbol", "version: 1\ndefault: :light\n", "Tried to load unspecified class: Symbol"},
		{"a date", "version: 1\ndefault: 2024-01-01\n", "Tried to load unspecified class: Date"},
		{"a ruby object", "version: 1\ndefault: !ruby/object:Foo {}\n", "Tried to load unspecified class: Foo"},
		{"a float version", "version: 1.5\ndefault: light\n", "version 1.5, want 1"},
		{"unknown keys", "version: 1\ndefault: light\n~: 1\n2: x\n[a, b]: c\n", "unknown keys , 2, a, b"},
		{"a section that is a list", "version: 1\ndefault: light\nlight: []\n", "light is not a mapping"},
		{"a signal hash", "version: 1\ndefault: light\ncritical:\n  signals: {pattern: x}\n", "entries are a regexp string"},
		{"paths checked before the pattern", "version: 1\ndefault: light\ncritical:\n  signals: [{paths: 1}]\n", "critical.signals paths must be a list"},
		{"an empty document", "", "not a mapping"},
		{"a float tag", "version: !!float 1\ndefault: light\n", ""},
		{"a bad float", "version: !!float abc\ndefault: light\n", "invalid value for Float(): \"abc\""},
	} {
		_, err := parseConfig(tc.yaml, "cfg.yml")
		got := ""
		if err != nil {
			got = err.Error()
		}
		if tc.want == "" && err != nil || tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("%s: error %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAPanicFallsBack(t *testing.T) {
	panicHook = func() { panic("boom") }
	defer func() { panicHook = nil }()
	res := Classify(sys.Real{}, Options{Root: t.TempDir(), Base: "origin/main"})
	wantTier(t, res, "critical")
	if res.Reasons[0].Match != "boom" {
		t.Fatalf("reasons %+v", res.Reasons)
	}
}

func TestATildeConfigExpandsHome(t *testing.T) {
	r := newRepo(t)
	home := t.TempDir()
	if err := os.WriteFile(home+"/rigor.yml", []byte(loose), 0o644); err != nil {
		t.Fatal(err)
	}
	r.write("docs/guide.md", "changed\n")
	out, _, _ := cli(t, r.dir, "", []string{"HOME=" + home}, "--config", "~/rigor.yml", "--summary")
	if !regexp.MustCompile(`^Rigor: light — path \*\* `).MatchString(out) {
		t.Fatalf("stdout %q", out)
	}
}
