package effort

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/effort/corpus"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// stubbed is the machine a corpus case runs on in process: the real files
// under its root, its environment alone, its working directory, and git
// and gh answering as corpus.StubScript does, logged the same way.
type stubbed struct {
	sys.Real
	root, dir string
	env       map[string]string
	log       bytes.Buffer
}

func (s *stubbed) abs(path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(s.dir, path)
}

func (s *stubbed) ReadFile(path string) ([]byte, error)       { return s.Real.ReadFile(s.abs(path)) }
func (s *stubbed) ReadDir(path string) ([]fs.DirEntry, error) { return s.Real.ReadDir(s.abs(path)) }
func (s *stubbed) Stat(path string) (fs.FileInfo, error)      { return s.Real.Stat(s.abs(path)) }
func (s *stubbed) Lstat(path string) (fs.FileInfo, error)     { return s.Real.Lstat(s.abs(path)) }
func (s *stubbed) Getwd() (string, error)                     { return s.dir, nil }

func (s *stubbed) Getenv(key string) (string, bool) {
	v, ok := s.env[key]
	return v, ok
}

func (s *stubbed) Run(opts sys.RunOpts) sys.RunResult {
	name := filepath.Base(opts.Argv[0])
	s.log.WriteString("$ " + name)
	for _, a := range opts.Argv[1:] {
		s.log.WriteString(" [" + a + "]")
	}
	s.log.WriteString("\n<<<" + string(opts.Stdin) + ">>>\n")
	base := filepath.Join(s.root, "_stubs", corpus.Key(append([]string{name}, opts.Argv[1:]...)))
	code, err := os.ReadFile(base + ".code")
	if err == nil {
		out, _ := os.ReadFile(base + ".out")
		n, _ := strconv.Atoi(strings.TrimSpace(string(code)))
		return sys.RunResult{Stdout: out, ExitCode: n}
	}
	return sys.RunResult{ExitCode: 1}
}

type golden struct {
	Name   string `json:"name"`
	Stdout string `json:"stdout"`
	Code   int    `json:"code"`
	Log    string `json:"log"`
}

func readGoldens(t *testing.T, name string) []golden {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "golden", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []golden
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var g golden
		if err := json.Unmarshal(sc.Bytes(), &g); err != nil {
			t.Fatal(err)
		}
		out = append(out, g)
	}
	return out
}

// TestGoldenCLI replays Ruby's outcomes on the command-line corpus
// (testdata/golden/cli.jsonl, written by the parity job's -update) through
// Run in process: stdout, exit code, and git's and gh's argv and stdin.
func TestGoldenCLI(t *testing.T) {
	goldens := map[string]golden{}
	for _, g := range readGoldens(t, "cli.jsonl") {
		goldens[g.Name] = g
	}
	cases := corpus.All()
	if len(goldens) != len(cases) {
		t.Errorf("%d goldens for %d cases: run the parity job with -update", len(goldens), len(cases))
	}
	for _, c := range cases {
		want, ok := goldens[c.Name]
		if !ok {
			t.Errorf("%s: no golden", c.Name)
			continue
		}
		root := t.TempDir()
		env, dir, err := corpus.Materialize(root, c)
		if err != nil {
			t.Fatal(err)
		}
		s := &stubbed{root: root, dir: dir, env: map[string]string{}}
		for _, kv := range env {
			k, v, _ := strings.Cut(kv, "=")
			s.env[k] = v
		}
		var stdout, stderr bytes.Buffer
		code := Run(s, corpus.Args(root, c), strings.NewReader(""), &stdout, &stderr)
		got := golden{c.Name, corpus.Mask(root, stdout.String()), code, corpus.Mask(root, s.log.String())}
		if got != want {
			t.Errorf("%s %q\n want code %d stdout %q\n      log %q\n  got code %d stdout %q\n      log %q\n      stderr %q",
				c.Name, c.Args, want.Code, want.Stdout, want.Log, got.Code, got.Stdout, got.Log, stderr.String())
		}
	}
}
