//go:build parity

// Package effort runs plugins/flow/skills/effort/effort.rb and
// `flow-tools effort` on every case of internal/effort/corpus, each in a
// fresh root with a stub git and gh on PATH, and compares stdout, the exit
// code and what git and gh were given (argv and stdin). stderr is not
// compared: its wording may differ (effort's package comment names the
// gaps). The temporary root and the run's clock are masked.
//
//	cd tools && go test -tags parity ./parity/effort -run TestParity -v -count=1
//
// -update writes Ruby's outcomes to internal/effort/testdata/golden, the
// oracle the plain `go test` replays once the Ruby script is gone; it also
// regenerates helpers.jsonl through effort_driver.rb. It needs ruby 3.4
// with the json gem 3.3 (gem install json -v 3.3.0), as budget's parity.
package effort

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/effort/corpus"
)

var update = flag.Bool("update", false, "write Ruby's outcomes as the goldens")

var (
	repoRoot, _ = filepath.Abs("../../..")
	script      = filepath.Join(repoRoot, "plugins/flow/skills/effort/effort.rb")
	goldenDir   = filepath.Join(repoRoot, "tools/internal/effort/testdata/golden")
)

// Outcome is one run, masked: what the goldens hold.
type Outcome struct {
	Name   string `json:"name"`
	Stdout string `json:"stdout"`
	Code   int    `json:"code"`
	Log    string `json:"log"`
}

func run(argv []string, c corpus.Case, work string) (Outcome, string, error) {
	root, err := os.MkdirTemp(work, "case")
	if err != nil {
		return Outcome{}, "", err
	}
	env, dir, err := corpus.Materialize(root, c)
	if err != nil {
		return Outcome{}, "", err
	}
	cmd := exec.Command(argv[0], append(argv[1:], corpus.Args(root, c)...)...)
	cmd.Dir = dir
	path := filepath.Join(root, "_bin") + string(os.PathListSeparator) + os.Getenv("PATH")
	cmd.Env = corpus.Environ(os.Environ(), append(env, "PATH="+path), corpus.Unset(c)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		return Outcome{}, "", fmt.Errorf("%s: %w", c.Name, err)
	}
	logged, _ := os.ReadFile(filepath.Join(root, "stub.log"))
	return Outcome{c.Name, corpus.Mask(root, stdout.String()), code, corpus.Mask(root, string(logged))},
		corpus.Mask(root, stderr.String()), nil
}

func buildFlowTools(t *testing.T, dir string) string {
	bin := filepath.Join(dir, "flow-tools")
	cmd := exec.Command("go", "build", "-o", bin, "../../cmd/flow-tools")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// checkRuby is the ruby executable itself and its versions; it fails
// unless that ruby is 3.4 and loads the json gem 3.3 or later.
func checkRuby(t *testing.T) (string, string) {
	out, err := exec.Command("ruby", "-rrbconfig", "-e", `require "json"; print RbConfig.ruby, "\n", RUBY_VERSION, " ", JSON::VERSION`).Output()
	if err != nil {
		t.Fatalf("parity needs ruby on PATH: %v", err)
	}
	ruby, versions, _ := strings.Cut(string(out), "\n")
	fields := strings.Fields(versions)
	part := append(strings.Split(fields[1], "."), "0")
	major, _ := strconv.Atoi(part[0])
	minor, _ := strconv.Atoi(part[1])
	if major < 3 || major == 3 && minor < 3 {
		t.Fatalf("ruby loads json %s; the port matches json 3.3: gem install json -v 3.3.0", fields[1])
	}
	if !strings.HasPrefix(fields[0], "3.4.") {
		t.Fatalf("ruby %s: the goldens are Ruby 3.4's", fields[0])
	}
	return ruby, "ruby " + strings.Replace(versions, " ", ", json ", 1)
}

func TestParity(t *testing.T) {
	ruby, versions := checkRuby(t)
	work := t.TempDir()
	goArgv := []string{buildFlowTools(t, work), "effort"}
	rubyArgv := []string{ruby, script}
	cases := corpus.All()

	type result struct {
		ruby, port       Outcome
		rubyErr, portErr string
	}
	results := make([]result, len(cases))
	var (
		mu       sync.Mutex
		failures []error
		wg       sync.WaitGroup
		queue    = make(chan int)
	)
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range queue {
				r, rErr, err1 := run(rubyArgv, cases[i], work)
				g, gErr, err2 := run(goArgv, cases[i], work)
				mu.Lock()
				for _, err := range []error{err1, err2} {
					if err != nil {
						failures = append(failures, err)
					}
				}
				results[i] = result{r, g, rErr, gErr}
				mu.Unlock()
			}
		}()
	}
	for i := range cases {
		queue <- i
	}
	close(queue)
	wg.Wait()
	for _, err := range failures {
		t.Error(err)
	}

	mismatches, measured, failed := 0, 0, 0
	var goldens []Outcome
	for i, r := range results {
		goldens = append(goldens, r.ruby)
		if r.ruby.Code == 0 && (strings.Contains(r.ruby.Stdout, "flow:effort:start") || strings.Contains(r.ruby.Stdout, `"v": 1`) ||
			strings.HasPrefix(r.ruby.Stdout, "updated the")) {
			measured++
		}
		if r.ruby.Code != 0 {
			failed++
		}
		if r.ruby != r.port {
			mismatches++
			t.Errorf("%s %q\n  ruby: code %d stdout %q\n        log %q\n        stderr %q\n  go:   code %d stdout %q\n        log %q\n        stderr %q",
				cases[i].Name, cases[i].Args, r.ruby.Code, r.ruby.Stdout, r.ruby.Log, r.rubyErr, r.port.Code, r.port.Stdout, r.port.Log, r.portErr)
		}
	}
	fmt.Printf("%s\ncases: %d mismatches: %d (measured: %d, failed: %d)\n", versions, len(cases), mismatches, measured, failed)
	// A positive control: a harness that ran nothing, or a script that
	// printed nothing, would match everywhere.
	if len(cases) < 250 || measured < 150 || failed < 40 {
		t.Errorf("only %d cases, %d measured and %d failed by Ruby", len(cases), measured, failed)
	}
	if *update {
		writeGoldens(t, goldens)
	}
}

func writeGoldens(t *testing.T, goldens []Outcome) {
	if err := os.MkdirAll(goldenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, g := range goldens {
		b, err := json.Marshal(g)
		if err != nil {
			t.Fatal(err)
		}
		sb.Write(b)
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(goldenDir, "cli.jsonl"), []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
