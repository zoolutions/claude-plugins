//go:build parity

package rigor

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestParity runs plugins/flow/skills/lfg/rigor.rb and `flow-tools rigor`
// in the same repository state with the same arguments and compares stdout
// and the exit code byte for byte. A tagged case carries a message Go does
// not reproduce word for word (libyaml's syntax error, Onigmo's error
// text): there the tier, the reason kinds and the exit code must match.
//
//	cd tools && go test -tags parity ./parity/rigor -run TestParity -v -count=1

const rigorFile = `version: 1
default: standard
critical:
  paths:
    - "app/services/payments/"
    - "db/migrate/**"
    - "app/models/{account,posting}.rb"
  signals:
    - "with_lock"
    - { pattern: "_cents\\b", paths: ["app/**"] }
    - "(?i)password"
  labels: ["risk:high"]
light:
  paths:
    - "docs/**"
    - "**/*.md"
`

const agents = "# Project\n\n## Workflow\n\n- **Verify:** `bin/check`\n- **Rigor:** `.github/review-rigor.yml`\n"

type state struct {
	name   string
	setup  func(r *fixture)
	tagged bool
	linux  bool // a name macOS's filesystem refuses
}

type fixture struct {
	t   *testing.T
	dir string
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", f.dir}, args...)...).CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return string(out)
}

func (f *fixture) write(path, text string) {
	f.t.Helper()
	full := filepath.Join(f.dir, path)
	os.MkdirAll(filepath.Dir(full), 0o755)
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) commit(msg string) { f.git("add", "-A"); f.git("commit", "-q", "-m", msg) }

func (f *fixture) configure(cfg, agentsText string) {
	if cfg != "" {
		f.write(".github/review-rigor.yml", cfg)
	}
	if agentsText != "" {
		f.write("AGENTS.md", agentsText)
	}
	f.commit("configure")
	f.git("update-ref", "refs/remotes/origin/main", "HEAD")
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, dir: t.TempDir()}
	f.git("init", "-q", "-b", "main")
	f.git("config", "user.email", "test@example.com")
	f.git("config", "user.name", "Test")
	f.git("config", "commit.gpgsign", "false")
	f.write("README.md", "hello\n")
	f.write("app/services/payments/charge.rb", "class Charge; end\n")
	f.write("app/models/account.rb", "class Account; end\n")
	f.write("app/models/user.rb", "class User; end\n")
	f.write("docs/guide.md", "guide\n")
	f.write("spec/user_spec.rb", "describe User\n")
	f.commit("base")
	f.git("update-ref", "refs/remotes/origin/main", "HEAD")
	f.git("switch", "-q", "-c", "work")
	return f
}

func withConfig(cfg string, then func(f *fixture)) func(f *fixture) {
	return func(f *fixture) {
		f.configure(cfg, agents)
		if then != nil {
			then(f)
		}
	}
}

var states = []state{
	{name: "no change", setup: withConfig(rigorFile, nil)},
	{name: "docs only", setup: withConfig(rigorFile, func(f *fixture) { f.write("docs/guide.md", "changed\n") })},
	{name: "a critical path", setup: withConfig(rigorFile, func(f *fixture) {
		f.write("docs/guide.md", "changed\n")
		f.write("app/services/payments/charge.rb", "class Charge\n  def call; end\nend\n")
	})},
	{name: "a signal in docs", setup: withConfig(rigorFile, func(f *fixture) { f.write("docs/guide.md", "with_lock\nPassWord\n") })},
	{name: "a scoped signal", setup: withConfig(rigorFile, func(f *fixture) {
		f.write("app/models/user.rb", "attribute :amount_cents\n")
		f.write("spec/user_spec.rb", "let(:amount_cents) { 1 }\n")
	})},
	{name: "many files", setup: withConfig(rigorFile, func(f *fixture) {
		for _, n := range []string{"a", "b", "c", "d"} {
			f.write("app/services/payments/"+n+".rb", n+"\n")
		}
	})},
	{name: "a large untracked text", setup: withConfig(rigorFile, func(f *fixture) { f.write("docs/huge.md", strings.Repeat("x\n", 500_001)) })},
	{name: "a large untracked binary", setup: withConfig(rigorFile, func(f *fixture) {
		f.write("docs/image.png", "\x89PNG\x00"+strings.Repeat("x", 1_000_010))
	})},
	{name: "a rename out of a critical path", setup: withConfig(rigorFile, func(f *fixture) {
		os.MkdirAll(filepath.Join(f.dir, "lib"), 0o755)
		f.git("mv", "app/services/payments/charge.rb", "lib/charge.rb")
	})},
	{name: "the rigor file edited", setup: withConfig(rigorFile, func(f *fixture) {
		f.write(".github/review-rigor.yml", strings.Replace(rigorFile, "default: standard", "default: light", 1))
	})},
	{name: "the Rigor line moved", setup: withConfig(rigorFile, func(f *fixture) {
		f.write("AGENTS.md", strings.Replace(agents, "## Workflow", "## Flow", 1))
	})},
	{name: "a heading in another case", setup: withConfig(rigorFile, func(f *fixture) {
		f.write("AGENTS.md", strings.Replace(agents, "## Workflow", "## WORKﬂOW", 1))
		f.write("docs/guide.md", "changed\n")
	})},
	{name: "no Rigor line at the base", setup: func(f *fixture) {
		f.configure(rigorFile, "# Project\n\n## Workflow\n\n- **Verify:** `bin/check`\n")
		f.write("AGENTS.md", agents)
		f.write("docs/guide.md", "changed\n")
	}},
	{name: "the rigor file missing at the base", setup: func(f *fixture) {
		f.configure("", agents)
		f.write(".github/review-rigor.yml", "version: 1\ndefault: light\n")
	}},
	{name: "no AGENTS.md", setup: func(f *fixture) { f.configure(rigorFile, "") }},
	{name: "a Rigor line outside the repository", setup: withConfig(rigorFile, nil)},
	{name: "bad YAML", tagged: true, setup: func(f *fixture) { f.configure("version: 1\ndefault: [standard\n", agents) }},
	{name: "a bad regexp", tagged: true, setup: func(f *fixture) {
		f.configure(strings.Replace(rigorFile, `"with_lock"`, `"with_(lock"`, 1), agents)
	}},
	{name: "an odd rigor file", setup: func(f *fixture) {
		f.configure("version: 1.0\ndefault: standard\n~: 1\n2: x\n[a, b]: c\n", agents)
	}},
	{name: "a Psych scalar", setup: func(f *fixture) { f.configure("version: yes\ndefault: y\n", agents) }},
	{name: "a symbol", setup: func(f *fixture) { f.configure("version: 1\ndefault: :light\n", agents) }},
	{name: "an alias", setup: func(f *fixture) { f.configure("a: &x 1\nversion: *x\ndefault: light\n", agents) }},
	{name: "a BOM", setup: func(f *fixture) { f.configure("\uFEFFversion: 1\ndefault: light\n", agents) }},
	{name: "CRLF and bare signals", setup: withConfig(
		"version: 1\r\ndefault: light\r\ncritical:\r\n  signals: with_lock\r\n", func(f *fixture) { f.write("docs/guide.md", "with_lock\r\n") })},
	{name: "Latin-1 content", setup: withConfig(rigorFile, func(f *fixture) { f.write("docs/latin.md", "caf\xe9 with_lock\n") })},
	{name: "names with spaces and quotes", setup: withConfig(rigorFile, func(f *fixture) {
		f.write("lib/sp ace.rb", "with_lock\n")
		f.write("lib/qu\"ote.rb", "x\n")
	})},
	{name: "a name that is not UTF-8", linux: true, setup: withConfig(rigorFile, func(f *fixture) { f.write("docs/bad\xff.md", "x\n") })},
	{name: "a stacked branch", setup: withConfig(rigorFile, func(f *fixture) {
		f.git("switch", "-q", "-c", "parent", "origin/main")
		f.write("app/services/payments/charge.rb", "class Charge; def call; end; end\n")
		f.commit("parent")
		f.git("update-ref", "refs/remotes/origin/parent", "HEAD")
		f.git("switch", "-q", "-c", "child")
		f.write("docs/guide.md", "child\n")
		f.commit("child")
	})},
	{name: "commits since a sha", setup: withConfig(rigorFile, func(f *fixture) {
		f.write("spec/user_spec.rb", "describe User do\nend\n")
		f.commit("work")
		f.git("update-ref", "refs/tags/validated", "HEAD")
		f.write("docs/guide.md", "now with_lock\n")
		f.commit("docs")
		f.write("app/models/account.rb", "class Account\n  def x; end\nend\n")
		f.commit("own")
	})},
	{name: "renames and odd names since a sha", setup: withConfig(rigorFile, func(f *fixture) {
		f.write("spec/user_spec.rb", "describe User do\nend\n")
		f.commit("work")
		f.git("update-ref", "refs/tags/validated", "HEAD")
		os.MkdirAll(filepath.Join(f.dir, "lib"), 0o755)
		f.git("mv", "app/services/payments/charge.rb", "lib/charge.rb")
		f.commit("rename")
		f.write("docs/sp ace.md", "with_lock\n")
		f.write("docs/qu\"ote.md", "x\n")
		f.commit("odd names")
	})},
}

type outcome struct {
	stdout string
	code   int
}

func runSide(t *testing.T, argv []string, dir, stdin string, env []string) outcome {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, env, strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return outcome{out.String(), code}
}

// essence is what a tagged case must still agree on.
func essence(o outcome) string {
	var data struct {
		Tier    string
		Reasons []struct{ Tier, Kind string }
	}
	if json.Unmarshal([]byte(o.stdout), &data) == nil {
		b, _ := json.Marshal(data)
		return string(b)
	}
	head, _, _ := strings.Cut(o.stdout, " — ")
	return head
}

func TestParity(t *testing.T) {
	repoRoot, _ := filepath.Abs("../../..")
	script := filepath.Join(repoRoot, "plugins/flow/skills/lfg/rigor.rb")
	bin := filepath.Join(t.TempDir(), "flow-tools")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/flow-tools").CombinedOutput(); err != nil {
		t.Fatalf("build: %s", out)
	}
	env := rubyEnv(t)
	cases := 0
	compare := func(name, dir, stdin string, tagged bool, args ...string) {
		t.Helper()
		cases++
		ruby := runSide(t, append([]string{"ruby", script}, args...), dir, stdin, env)
		port := runSide(t, append([]string{bin, "rigor"}, args...), dir, stdin, env)
		same := ruby == port
		if tagged {
			same = ruby.code == port.code && essence(ruby) == essence(port)
		}
		if !same {
			t.Errorf("%s %q\n  ruby: %d %q\n  go:   %d %q", name, args, ruby.code, ruby.stdout, port.code, port.stdout)
		}
	}
	for _, s := range states {
		if s.linux && runtime.GOOS != "linux" {
			continue
		}
		f := newFixture(t)
		s.setup(f)
		if s.name == "a Rigor line outside the repository" {
			f.write("AGENTS.md", strings.Replace(agents, "`.github/review-rigor.yml`", "`../x.yml`", 1))
			f.commit("outside")
			f.git("update-ref", "refs/remotes/origin/main", "HEAD")
		}
		base := []string{"--base", "origin/main"}
		if s.name == "a stacked branch" {
			compare(s.name, f.dir, "", s.tagged, "--base", "origin/parent", "--summary")
		}
		if strings.HasSuffix(s.name, "since a sha") {
			compare(s.name, f.dir, "", s.tagged, "--since", "validated", "--json")
			compare(s.name, f.dir, "", s.tagged, "--since", "HEAD", "--summary")
		}
		for _, format := range [][]string{nil, {"--summary"}, {"--json"}} {
			compare(s.name, f.dir, "", s.tagged, append(append([]string{}, base...), format...)...)
		}
		compare(s.name, f.dir, "", s.tagged, "--labels", " risk:high, ,docs", "--summary")
	}

	f := newFixture(t)
	f.configure(rigorFile, agents)
	f.write("docs/guide.md", "changed\n")
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "r.yml"), []byte("version: 1\ndefault: light\nlight:\n  paths: [\"**\"]\n"), 0o644)
	homeEnv := append(append([]string{}, env...), "HOME="+home)
	for _, c := range []struct {
		stdin string
		args  []string
	}{
		{"", []string{"--help"}},
		{"", []string{"--nope"}},
		{"", []string{"--json=x"}},
		{"", []string{"-js"}},
		{"", []string{"-j"}},
		{"", []string{"--files", "x"}},
		{"docs/a.md \n\napp/models/posting.rb\n", []string{"--files", "-", "--json"}},
		{"docs/a.md\n", []string{"--files", "-"}},
		{"", []string{"--files", "-", "--summary"}},
		{"", []string{"--since", "HEAD", "--files", "-"}},
		{"", []string{"extra"}},
		{"", []string{"--", "--json"}},
		{"", []string{"--ba", "origin/main"}},
		{"", []string{"--base=origin/main", "--summary"}},
		{"", []string{"--base", "origin/nope", "--json"}},
		{"", []string{"--since", "deadbeef", "--summary"}},
		{"", []string{"--since", "", "--json"}},
		{"", []string{"--config", ".github/review-rigor.yml", "--summary"}},
		{"", []string{"--config", "nope.yml", "--json"}},
		{"", []string{"--config", "", "--summary"}},
		{"", []string{"--root", "docs", "--config", "../.github/review-rigor.yml", "--summary"}},
		{"", []string{"--root", "docs", "--summary"}},
		{"", []string{"--json", "--summary"}},
		{"", []string{"--summary", "--json"}},
		{"", []string{"--version"}},
		{"", []string{"--base", "origin/\xff"}},
		{"", []string{"--json", "--base", "origin/\xff"}},
		{"", []string{"--labels", "risk:high", "--json"}},
	} {
		compare("command line", f.dir, c.stdin, false, c.args...)
	}
	ruby := runSide(t, []string{"ruby", script, "--config", "~/r.yml", "--summary"}, f.dir, "", homeEnv)
	port := runSide(t, []string{bin, "rigor", "--config", "~/r.yml", "--summary"}, f.dir, "", homeEnv)
	if ruby != port {
		t.Errorf("--config ~/r.yml\n  ruby: %q\n  go:   %q", ruby.stdout, port.stdout)
	}
	compare("outside a repository", t.TempDir(), "", false, "--summary")
	compare("outside a repository", t.TempDir(), "", false, "--json")
	t.Logf("%d cases", cases+1)
	if cases < 60 {
		t.Fatalf("only %d cases", cases)
	}
}
