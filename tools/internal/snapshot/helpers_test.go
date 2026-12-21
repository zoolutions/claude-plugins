package snapshot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// The fixtures of test/snapshot_test.rb, which these tests port one for one.
const rigorFile = `version: 1
default: standard
critical:
  paths: ["app/payments/**"]
light:
  paths: ["docs/**"]
`

const agentsMD = "# Project\n\n## Workflow\n\n- **Rigor:** `.github/review-rigor.yml`\n"

type repo struct {
	t   *testing.T
	dir string
}

// newRepo is snapshot_test.rb's setup: a repository on main with a ref
// origin/main at its one commit, and the branch work checked out.
func newRepo(t *testing.T) *repo {
	t.Helper()
	r := &repo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.git("config", "user.email", "test@example.com")
	r.git("config", "user.name", "Test")
	r.git("config", "commit.gpgsign", "false")
	r.write("app/total.rb", "def total(xs) = xs.sum\n")
	r.write("app/payments/charge.rb", "class Charge; end\n")
	r.write("docs/guide.md", "guide\n")
	r.write(".gitignore", "tmp/\n")
	r.commit("base")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.git("switch", "-q", "-c", "work")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput()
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

func (r *repo) configureRigor() { r.t.Helper(); r.configureWith(rigorFile) }

func (r *repo) configureRigorWithLabel() {
	r.t.Helper()
	r.configureWith(strings.Replace(rigorFile, "  paths: [\"app/payments/**\"]\n", "  paths: [\"app/payments/**\"]\n  labels: [\"risk:high\"]\n", 1))
}

func (r *repo) configureWith(cfg string) {
	r.t.Helper()
	r.write(".github/review-rigor.yml", cfg)
	r.write("AGENTS.md", agentsMD)
	r.git("switch", "-q", "main")
	r.commit("configure")
	r.git("update-ref", "refs/remotes/origin/main", "HEAD")
	r.git("switch", "-q", "work")
	r.git("merge", "-q", "--ff-only", "main")
}

func (r *repo) record() string {
	r.t.Helper()
	return r.recordWith(Options{})
}

func (r *repo) recordWith(o Options) string {
	r.t.Helper()
	if o.Root == "" {
		o.Root = r.dir
	}
	sha, err := Record(sys.Real{}, o)
	if err != nil {
		r.t.Fatalf("record: %v", err)
	}
	return sha
}

func (r *repo) check() Decision {
	r.t.Helper()
	return r.checkWith(Options{Base: "origin/main"})
}

func (r *repo) checkWith(o Options) Decision {
	r.t.Helper()
	if o.Root == "" {
		o.Root = r.dir
	}
	d, err := Check(sys.Real{}, o)
	if err != nil {
		r.t.Fatalf("check: %v", err)
	}
	return d
}

func (r *repo) prune() []string {
	r.t.Helper()
	refs, err := Prune(sys.Real{}, r.dir)
	if err != nil {
		r.t.Fatalf("prune: %v", err)
	}
	return refs
}

func (r *repo) indexBytes() []byte {
	r.t.Helper()
	data, err := os.ReadFile(strings.TrimSpace(r.git("rev-parse", "--path-format=absolute", "--git-path", "index")))
	if err != nil {
		r.t.Fatal(err)
	}
	return data
}

func (r *repo) treeFiles(sha string) []string {
	r.t.Helper()
	return strings.Fields(r.git("ls-tree", "-r", "--name-only", sha))
}

func (r *repo) revParse(rev string) string {
	r.t.Helper()
	return strings.TrimSpace(r.git("rev-parse", rev))
}

func str(s string) *string { return &s }

func wantMode(t *testing.T, d Decision, mode string) {
	t.Helper()
	if d.Mode != mode {
		t.Fatalf("mode = %s (%q), want %s", d.Mode, d.Reason, mode)
	}
}

func wantReason(t *testing.T, d Decision, pattern string) {
	t.Helper()
	if !matches(pattern, d.Reason) {
		t.Fatalf("reason %q does not match %s", d.Reason, pattern)
	}
}
