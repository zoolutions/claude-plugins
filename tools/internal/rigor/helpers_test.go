package rigor

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// The fixtures of test/rigor_test.rb, which these tests port one for one.
const config = `version: 1
default: standard
critical:
  paths:
    - "app/services/payments/"
    - "db/migrate/**"
    - "app/models/{account,posting}.rb"
  signals:
    - "with_lock"
    - { pattern: "_cents\\b", paths: ["app/**"] }
  labels: ["risk:high"]
light:
  paths:
    - "docs/**"
    - "**/*.md"
    - "config/locales/**/*.{fr,af}.yml"
    - ".i18n-state/"
`

const agentsMD = "# Project\n\n## Workflow\n\n- **Verify:** `bin/check`\n- **Rigor:** `.github/review-rigor.yml`\n"

const loose = "version: 1\ndefault: light\nlight:\n  paths: [\"**\"]\n"

// none, passed to configure, writes no file.
const none = "\x00none"

type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	r := &repo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.git("config", "user.email", "test@example.com")
	r.git("config", "user.name", "Test")
	r.git("config", "commit.gpgsign", "false")
	r.write("README.md", "hello\n")
	r.write("app/services/payments/charge.rb", "class Charge; end\n")
	r.write("app/models/account.rb", "class Account; end\n")
	r.write("app/models/user.rb", "class User; end\n")
	r.write("docs/guide.md", "guide\n")
	r.write("spec/user_spec.rb", "describe User\n")
	r.commit("base")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.git("switch", "-q", "-c", "work")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func (r *repo) write(path, text string) {
	r.t.Helper()
	full := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) commit(message string) {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "-m", message)
}

func (r *repo) configure(cfg, agents string) {
	r.t.Helper()
	if cfg != none {
		r.write(".github/review-rigor.yml", cfg)
	}
	if agents != none {
		r.write("AGENTS.md", agents)
	}
	r.commit("configure")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
}

func (r *repo) path(rel string) string { return filepath.Join(r.dir, rel) }

func (r *repo) classify(o Options) Result {
	r.t.Helper()
	if o.Root == "" {
		o.Root = r.dir
	}
	if o.Base == "" {
		o.Base = "origin/main"
	}
	return Classify(sys.Real{}, o)
}

// validatedSHA is rigor_test.rb's validated_sha.
func (r *repo) validatedSHA() string {
	r.configure(config, agentsMD)
	r.write("spec/user_spec.rb", "describe User do\nend\n")
	r.commit("work")
	return strings.TrimSpace(r.git("rev-parse", "HEAD"))
}

func str(s string) *string { return &s }

func reason(tier, kind, match, file string) Reason {
	return Reason{Tier: tier, Kind: kind, Match: match, File: &file}
}

func configReasonsOf(r Result) []Reason {
	var out []Reason
	for _, x := range r.Reasons {
		if x.Kind == "config" {
			out = append(out, x)
		}
	}
	return out
}

func equalReason(a, b Reason) bool {
	return a.Tier == b.Tier && a.Kind == b.Kind && a.Match == b.Match &&
		(a.File == nil) == (b.File == nil) && (a.File == nil || *a.File == *b.File)
}

func hasReason(r Result, match func(Reason) bool) bool {
	for _, x := range r.Reasons {
		if match(x) {
			return true
		}
	}
	return false
}

func wantConfigReasons(t *testing.T, r Result, want ...Reason) {
	t.Helper()
	got := configReasonsOf(r)
	if len(got) != len(want) {
		t.Fatalf("config reasons = %+v, want %+v", got, want)
	}
	for i := range got {
		if !equalReason(got[i], want[i]) {
			t.Fatalf("config reasons = %+v, want %+v", got, want)
		}
	}
}

func wantTier(t *testing.T, r Result, tier string) {
	t.Helper()
	if r.Tier != tier {
		t.Fatalf("tier = %s, want %s (%+v, warnings %q)", r.Tier, tier, r.Reasons, r.Warnings)
	}
}

func wantWarning(t *testing.T, r Result, part string) {
	t.Helper()
	if !strings.Contains(strings.Join(r.Warnings, ""), part) {
		t.Fatalf("warnings %q lack %q", r.Warnings, part)
	}
}

// binary is flow-tools, built once by TestMain for the command-line tests.
var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "rigor-bin")
	if err != nil {
		panic(err)
	}
	binary = filepath.Join(dir, "flow-tools")
	build := exec.Command("go", "build", "-o", binary, "../../cmd/flow-tools")
	if out, err := build.CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// cli runs `flow-tools rigor args...` in dir.
func cli(t *testing.T, dir, stdin string, env []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(binary, append([]string{"rigor"}, args...)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if exit, ok := err.(*exec.ExitError); ok {
		return out.String(), errb.String(), exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errb.String(), 0
}
