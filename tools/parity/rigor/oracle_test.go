//go:build parity

package rigor

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// oracle is a running oracle.rb: Ruby answering one request at a time.
type oracle struct {
	t       *testing.T
	cmd     *exec.Cmd
	in      *json.Encoder
	out     *bufio.Scanner
	crashes []string // requests Ruby died on (an Onigmo abort): restarted, not compared
}

type answer struct {
	R json.RawMessage
	E string
	C string
	S bool
}

// rubyEnv runs Ruby with its default gems only, as CI's Ruby 3.4 has them:
// a user's newer psych or optparse would answer differently.
func rubyEnv(t *testing.T) []string {
	out, err := exec.Command("ruby", "-e", `print Gem.default_dir`).Output()
	if err != nil {
		t.Fatalf("parity needs ruby on PATH: %v", err)
	}
	env := []string{"GEM_HOME=" + t.TempDir(), "GEM_PATH=" + string(out), "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GEM_") && !strings.HasPrefix(kv, "LANG=") && !strings.HasPrefix(kv, "LC_ALL=") &&
			!strings.HasPrefix(kv, "RUBYOPT=") && !strings.HasPrefix(kv, "RUBYLIB=") && !strings.HasPrefix(kv, "BUNDLE") {
			env = append(env, kv)
		}
	}
	return env
}

func startOracle(t *testing.T) *oracle {
	o := &oracle{t: t}
	o.start()
	return o
}

func (o *oracle) start() {
	t := o.t
	cmd := exec.Command("ruby", "-W0", filepath.Join(".", "oracle.rb"))
	cmd.Env = rubyEnv(t)
	cmd.Stderr = &tail{}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close(); cmd.Wait() })
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	o.cmd, o.in, o.out = cmd, json.NewEncoder(stdin), sc
}

// ask returns Ruby's answer; ok is false when Ruby died on the request.
func (o *oracle) ask(t *testing.T, req any) (a answer, ok bool) {
	t.Helper()
	raw, _ := json.Marshal(req)
	if err := o.in.Encode(req); err != nil {
		t.Fatal(err)
	}
	if !o.out.Scan() {
		o.cmd.Wait()
		if len(o.crashes) > scale(200) {
			t.Fatalf("oracle.rb keeps dying; last on %s: %s", raw, o.cmd.Stderr.(*tail).b)
		}
		o.crashes = append(o.crashes, string(raw))
		o.start()
		return answer{}, false
	}
	if err := json.Unmarshal(o.out.Bytes(), &a); err != nil {
		t.Fatalf("oracle.rb answered %q: %v", o.out.Text(), err)
	}
	return a, true
}

// tail keeps the end of what Ruby printed to stderr, for a crash report.
type tail struct{ b []byte }

func (w *tail) Write(p []byte) (int, error) {
	w.b = append(w.b, p...)
	if len(w.b) > 4000 {
		w.b = w.b[len(w.b)-4000:]
	}
	return len(p), nil
}
