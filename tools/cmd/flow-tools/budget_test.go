package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// The command-line tests of test/budget_test.rb, against the built
// flow-tools: real files, the real clock, a shell without a UTF-8 locale.

var (
	buildOnce sync.Once
	binPath   string
	buildErr  error
)

func goTool() string {
	if path, err := exec.LookPath("go"); err == nil {
		return path
	}
	return filepath.Join(runtime.GOROOT(), "bin", "go")
}

// flowTools builds this package once per test run.
func flowTools(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "flow-tools-test")
		if err != nil {
			buildErr = err
			return
		}
		binPath = filepath.Join(dir, "flow-tools")
		if out, err := exec.Command(goTool(), "build", "-o", binPath, ".").CombinedOutput(); err != nil {
			buildErr = errors.New(err.Error() + ": " + string(out))
		}
	})
	if buildErr != nil {
		t.Fatalf("go build: %v", buildErr)
	}
	return binPath
}

func TestMain(m *testing.M) {
	code := m.Run()
	if binPath != "" {
		os.RemoveAll(filepath.Dir(binPath))
	}
	os.Exit(code)
}

func runBudget(t *testing.T, dir string, env []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(flowTools(t), append([]string{"budget"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), errOut.String(), code
}

const full = "| Size | M |\n| Active time | 2–4 h |\n| Validation passes | 1–2 |\n| Review rounds | 1–2 |\n"

func notes(started, estimate string) string {
	text := "Started: " + started + "\n\n# Implementation notes\n\n## Log\n- Deviation: none yet\n"
	if estimate != "" {
		text += "\n## Estimate\n\n| | Estimate |\n|---|---|\n" + estimate + "\n"
	}
	return text
}

// ago is a stamp d before now. It builds flow-tools first, so the build's
// time is not counted against the minutes a test expects.
func ago(t *testing.T, d time.Duration) string {
	flowTools(t)
	return time.Now().UTC().Add(-d).Format(time.RFC3339)
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const plan = "## Estimate\n\n| | Estimate |\n|---|---|\n| Active time | 1–2 h |\n"

func TestCLIReadsTheNotesFile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "implementation-notes.md", notes(ago(t, 90*time.Minute), full))
	out, errOut, code := runBudget(t, dir, nil, "--validator", "1")
	if code != 0 || out != "Budget: 1.5 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2\n" {
		t.Errorf("got (%q, %q, %d)", out, errOut, code)
	}
}

func TestCLIEstimateFileIsTheFallback(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "implementation-notes.md", notes(ago(t, 10*time.Minute), ""))
	write(t, dir, "plan.md", plan)
	out, errOut, code := runBudget(t, dir, nil, "--estimate", "plan.md")
	if code != 0 || out != "Budget: 10 min of 1–2 h\n" {
		t.Errorf("got (%q, %q, %d)", out, errOut, code)
	}
}

// The notes hold "2–4 h" and " — ": a run whose shell has no UTF-8 locale
// still gets its line, from the notes or from an estimate file.
func TestCLIUnderACLocale(t *testing.T) {
	dir := t.TempDir()
	cLocale := []string{"LC_ALL=C", "LANG=C", "LC_CTYPE=C"}
	write(t, dir, "implementation-notes.md", notes(ago(t, 90*time.Minute), full)+"\n## Problems\n- wait: CI — waited\n")
	out, errOut, code := runBudget(t, dir, cLocale, "--validator", "1")
	if code != 0 || out != "Budget: 1.5 h of 2–4 h · validator 1 of 1–2 · review 0 of 1–2\n" {
		t.Errorf("notes: got (%q, %q, %d)", out, errOut, code)
	}
	write(t, dir, "implementation-notes.md", notes(ago(t, 90*time.Minute), ""))
	write(t, dir, "plan.md", plan)
	out, errOut, code = runBudget(t, dir, cLocale, "--estimate", "plan.md")
	if code != 0 || out != "Budget: 1.5 h of 1–2 h\n" {
		t.Errorf("estimate file: got (%q, %q, %d)", out, errOut, code)
	}
}

func TestCLIWithoutNotesPrintsNothingAndExitsZero(t *testing.T) {
	if out, errOut, code := runBudget(t, t.TempDir(), nil); out != "" || errOut != "" || code != 0 {
		t.Errorf("got (%q, %q, %d)", out, errOut, code)
	}
}

func TestCLIUsageError(t *testing.T) {
	if _, errOut, code := runBudget(t, t.TempDir(), nil, "--validator", "many"); code != 2 || errOut == "" {
		t.Errorf("exit = %d %q, want 2", code, errOut)
	}
}

// A notes file it may not read is warned about; the exit is still 0.
func TestCLIUnreadableNotesWarnAndExitZero(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a file mode that denies reading")
	}
	dir := t.TempDir()
	write(t, dir, "implementation-notes.md", notes(ago(t, time.Hour), full))
	if err := os.Chmod(filepath.Join(dir, "implementation-notes.md"), 0); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := runBudget(t, dir, nil)
	if out != "" || code != 0 || !strings.HasSuffix(errOut, " (no budget line)\n") {
		t.Errorf("got (%q, %q, %d)", out, errOut, code)
	}
}

// gh runs from PATH with the issue's arguments; a stub stands in for it.
func TestCLIAsksGhForTheIssue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stub is a shell script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"" + filepath.Join(dir, "gh.log") + "\"\n" +
		"printf '%s' '{\"body\":\"## Estimate\\n| Active time | 1–2 h |\\n\",\"comments\":[]}'\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "implementation-notes.md", notes(ago(t, 90*time.Minute)+" (#47)", ""))
	out, errOut, code := runBudget(t, dir, []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")},
		"--issue", "47", "--repo", "acme/w")
	if code != 0 || out != "Budget: 1.5 h of 1–2 h\n" {
		t.Errorf("got (%q, %q, %d)", out, errOut, code)
	}
	logged, _ := os.ReadFile(filepath.Join(dir, "gh.log"))
	if string(logged) != "issue\nview\n47\n--json\nbody,comments\n-R\nacme/w\n" {
		t.Errorf("gh got %q", logged)
	}
}
