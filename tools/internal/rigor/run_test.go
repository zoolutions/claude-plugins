package rigor

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

func runInProcess(t *testing.T, stdin string, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Run(sys.Real{}, args, strings.NewReader(stdin), &out, &errb)
	return out.String(), errb.String(), code
}

func TestRunInProcess(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	r.write("docs/guide.md", "changed\n")
	for _, tc := range []struct {
		stdin string
		args  []string
		out   string
		code  int
	}{
		{"", []string{"--root", r.dir}, "light\n", 0},
		{"", []string{"--root", r.dir, "--summary"}, "Rigor: light — path docs/** (docs/guide.md)\n", 0},
		{"", []string{"--root", r.dir, "-j", "--summary"}, "Rigor: light — path docs/** (docs/guide.md)\n", 0},
		{"app/models/posting.rb\n\n", []string{"--root", r.dir, "--files", "-"}, "critical\n", 0},
		{"", []string{"--root", r.dir, "--labels", " risk:high, ,"}, "critical\n", 0},
		{"", []string{"--root", r.dir, "--since", "HEAD", "--summary"}, "Rigor: light — none no commits of this PR since HEAD ()\n", 0},
		{"", []string{"--root", r.dir, "--config", ".github/review-rigor.yml"}, "light\n", 0},
		{"", []string{"--files", "x"}, "", 2},
		{"", []string{"--files", "-", "--since", "x"}, "", 2},
		{"", []string{"stray"}, "", 2},
		{"", []string{"--nope"}, "", 2},
		{"", []string{"--version"}, "", 1},
	} {
		out, stderr, code := runInProcess(t, tc.stdin, tc.args...)
		if out != tc.out || code != tc.code {
			t.Errorf("%q: exit %d stdout %q stderr %q", tc.args, code, out, stderr)
		}
	}
	if out, _, _ := runInProcess(t, "", "--root", r.dir, "--json"); !strings.HasPrefix(out, "{\n  \"tier\": \"light\",\n  \"default\": \"standard\",") {
		t.Errorf("--json %q", out)
	}
}

func TestRunWithAnUnreadableArgument(t *testing.T) {
	// C.UTF-8 is built into glibc and present on macOS; en_US.UTF-8 may not be installed.
	t.Setenv("LC_ALL", "C.UTF-8")
	t.Setenv("LANG", "C.UTF-8")
	out, stderr, code := runInProcess(t, "", "--summary", "--base", "a\xff")
	if code != 0 || out != "Rigor: critical — fallback: cannot read the arguments\n" ||
		!strings.Contains(stderr, "flow-tools rigor: cannot read the arguments: invalid byte sequence in UTF-8 → critical") {
		t.Fatalf("exit %d stdout %q stderr %q", code, out, stderr)
	}
}

func TestRunPrintsAResultItCannotRenderAsAFallback(t *testing.T) {
	r := newRepo(t)
	r.configure(config, agentsMD)
	out, _, code := runInProcess(t, "docs/bad\xff.md\n", "--root", r.dir, "--files", "-", "--json")
	if code != 0 || !strings.Contains(out, `"match": "cannot print the result: source sequence is illegal/malformed utf-8"`) {
		t.Fatalf("exit %d stdout %q", code, out)
	}
}

// panicking is a machine whose commands panic: Run's own recover answers,
// past Classify's (repoRoot runs git before Classify does).
type panicking struct{ sys.Real }

func (panicking) Run(sys.RunOpts) sys.RunResult { panic("boom") }

func TestRunRecoversAPanic(t *testing.T) {
	var out, errb bytes.Buffer
	code := Run(panicking{}, []string{"--summary"}, strings.NewReader(""), &out, &errb)
	if code != 0 || out.String() != "Rigor: critical — fallback: boom\n" || !strings.Contains(errb.String(), "flow-tools rigor: boom → critical") {
		t.Fatalf("exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
}

// goneCwd is a machine whose working directory was removed: git fails in
// it and Getwd too.
type goneCwd struct{ sys.Real }

func (goneCwd) Run(sys.RunOpts) sys.RunResult {
	return sys.RunResult{ExitCode: 128, Stderr: []byte("fatal: Unable to read current working directory\n")}
}

func (goneCwd) Getwd() (string, error) {
	return "", &fs.PathError{Op: "getwd", Path: ".", Err: syscall.ENOENT}
}

// TestRunWithoutAWorkingDirectoryIsCritical: rigor.rb's repo_root raises
// from Dir.pwd, even when --config names an absolute file.
func TestRunWithoutAWorkingDirectoryIsCritical(t *testing.T) {
	loose := t.TempDir() + "/loose.yml"
	if err := (sys.Real{}).WriteFile(loose, []byte("version: 1\ndefault: light\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	code := Run(goneCwd{}, []string{"--files", "-", "--config", loose, "--summary"}, strings.NewReader("docs/a.md\n"), &out, &errb)
	if code != 0 || out.String() != "Rigor: critical — fallback: No such file or directory - getcwd\n" {
		t.Fatalf("exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
}

type brokenStdin struct{}

func (brokenStdin) Read([]byte) (int, error) { return 0, errors.New("Input/output error") }

func TestAFailingStdinStopsBeforeGit(t *testing.T) {
	fake := sysfake.New()
	var out, errb bytes.Buffer
	code := Run(fake, []string{"--files", "-", "--summary"}, brokenStdin{}, &out, &errb)
	if code != 0 || out.String() != "Rigor: critical — fallback: Input/output error\n" {
		t.Fatalf("exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
	if len(fake.Runs) != 0 {
		t.Errorf("ran %v before giving up on stdin", fake.Runs)
	}
}

func TestRunInARemovedDirectoryIsCritical(t *testing.T) {
	loose := t.TempDir() + "/loose.yml"
	if err := os.WriteFile(loose, []byte("version: 1\ndefault: light\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gone := t.TempDir() + "/gone"
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	code := Run(sys.Real{}, []string{"--files", "-", "--config", loose, "--summary"}, strings.NewReader("docs/a.md\n"), &out, &errb)
	if code != 0 || out.String() != "Rigor: critical — fallback: No such file or directory - getcwd\n" {
		t.Fatalf("exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
}

func TestPosixlyCorrectStopsAtTheFirstArgument(t *testing.T) {
	fake := sysfake.New()
	fake.Env["POSIXLY_CORRECT"] = "1"
	var out, errb bytes.Buffer
	if code := Run(fake, []string{"x", "--help"}, strings.NewReader(""), &out, &errb); code != 2 || !strings.HasPrefix(errb.String(), "flow-tools rigor: needless argument: x --help\n") {
		t.Fatalf("exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
}

func TestAnUnreadableAgentsFileNamesTheOpen(t *testing.T) {
	root := t.TempDir()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("mode 000 keeps only a non-root Unix process out")
	}
	agents := root + "/AGENTS.md"
	if err := os.WriteFile(agents, []byte("- **Rigor:** `x.yml`\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, _, err := configPathFromAgents(sys.Real{}, root); err == nil || err.Error() != "Permission denied @ rb_sysopen - "+agents {
		t.Fatalf("err = %v", err)
	}
}

func TestRunInARecreatedDirectoryIsCritical(t *testing.T) {
	loose := t.TempDir() + "/loose.yml"
	if err := os.WriteFile(loose, []byte("version: 1\ndefault: light\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	again := t.TempDir() + "/again"
	if err := os.Mkdir(again, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(again)
	if err := os.Remove(again); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(again, 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	code := Run(sys.Real{}, []string{"--files", "-", "--config", loose, "--summary"}, strings.NewReader("docs/a.md\n"), &out, &errb)
	if code != 0 || out.String() != "Rigor: critical — fallback: No such file or directory - getcwd\n" {
		t.Fatalf("exit %d stdout %q stderr %q", code, out.String(), errb.String())
	}
}
