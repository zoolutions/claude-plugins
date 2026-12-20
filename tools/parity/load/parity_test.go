//go:build parity

// Package load compares plugins/flow/skills/follow-through/load.rb with the
// Go port at two levels.
//
//   - TestFunctions, on any OS: load_driver.rb and port_test.go run the same
//     corpus of calls (parse, parse_iostat, proc_stat_cpu, quota_cores,
//     quota_cpu, usage_usec, cgroup_dirs, percent, meminfo_free,
//     cgroup_free, psi, parse_df, number, check, options, disk_path, cores,
//     and the readers over in-memory files and scripted runners) and print
//     one line per call: the value, nil or the class Ruby raised, the
//     warnings written and the commands run. The lines must be equal.
//
//   - TestCLI, on macOS: `ruby load.rb` and `flow-tools load` on the same
//     argv, with stub sysctl, iostat and df alone on PATH, each printing,
//     failing or missing per case. stdout, the exit code, stderr (but for
//     the backtrace of a raise, see the load package comment) and the
//     stubs' argv and LC_ALL must be equal. On Linux the CPU sample reads
//     the live /proc/stat, which no two runs share, so the CLI level runs
//     on macOS only.
//
//   - TestCLIEncodings, on any OS: arguments past ASCII under a UTF-8 and
//     the C locale on the real machine; whether the run raised (exit 1,
//     nothing on stdout) and stderr must be equal.
//
//     cd tools && go test -tags parity ./parity/load -v -count=1
package load

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
)

var (
	repoRoot, _ = filepath.Abs("../../..")
	script      = filepath.Join(repoRoot, "plugins/flow/skills/follow-through/load.rb")
)

// rubyPath is the ruby executable itself, not a version manager's shim,
// which a PATH of stubs alone would break.
func rubyPath(t *testing.T) string {
	out, err := exec.Command("ruby", "-rrbconfig", "-e", `print RbConfig.ruby, " ", RUBY_VERSION`).Output()
	if err != nil {
		t.Fatalf("parity needs ruby on PATH: %v", err)
	}
	ruby, version, _ := strings.Cut(string(out), " ")
	t.Logf("ruby %s", version)
	return ruby
}

// utf8Locale is a UTF-8 locale every machine has: glibc always has
// C.UTF-8, macOS has no C.UTF-8 but always en_US.UTF-8.
func utf8Locale() string {
	if runtime.GOOS == "linux" {
		return "C.UTF-8"
	}
	return "en_US.UTF-8"
}

func TestFunctions(t *testing.T) {
	ruby := rubyPath(t)
	cases := functionCases()
	file := filepath.Join(t.TempDir(), "cases.txt")
	if err := os.WriteFile(file, []byte(strings.Join(cases, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(ruby, "load_driver.rb", file)
	cmd.Env = append(os.Environ(), "LANG="+utf8Locale(), "LC_ALL="+utf8Locale())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("load_driver.rb: %v\n%s", err, stderr.String())
	}
	rubyLines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(rubyLines) != len(cases) {
		t.Fatalf("%d cases, %d answers from Ruby", len(cases), len(rubyLines))
	}
	mismatches, raises, nils := 0, 0, 0
	for i, line := range cases {
		name, rest, _ := strings.Cut(line, "\t")
		var args []value
		if rest != "" || strings.Contains(line, "\t") {
			for _, a := range strings.Split(rest, "\t") {
				args = append(args, decode(a))
			}
		}
		got := goCall(name, args)
		want := rubyLines[i]
		if strings.HasPrefix(want, "raise") {
			raises++
		}
		if strings.HasPrefix(want, "nil") {
			nils++
		}
		if got != want {
			mismatches++
			if mismatches <= 60 {
				t.Errorf("%s(%s)\n  ruby: %s\n  go:   %s", name, rest, want, got)
			}
		}
	}
	fmt.Printf("functions: %d cases, %d mismatches (Ruby: %d nil, %d raised)\n", len(cases), mismatches, nils, raises)
	// A positive control: a driver that answered nil everywhere would match
	// a port that did the same.
	if len(cases) < 15000 || raises < 50 || nils > len(cases)/2 {
		t.Errorf("a thin corpus: %d cases, %d nil, %d raised", len(cases), nils, raises)
	}
}

// --- the command line, on macOS ---------------------------------------------

// stub is one command's behaviour in a case: its output, its exit code, or
// missing from PATH.
type stub struct {
	out     string
	code    int
	missing bool
}

type cliCase struct {
	name  string
	args  []string
	env   []string // LANG and LC_ALL, en_US.UTF-8 when empty
	stubs map[string]stub
}

const sysctlStub = `#!/bin/sh
printf 'sysctl %s LC_ALL=%s\n' "$*" "$LC_ALL" >> "$STUB_DIR/log"
case "$2" in
  vm.loadavg) f=loadavg ;;
  kern.memorystatus_vm_pressure_level) f=pressure ;;
  kern.memorystatus_level) f=level ;;
  *) exit 1 ;;
esac
[ -f "$STUB_DIR/$f.out" ] && /bin/cat "$STUB_DIR/$f.out"
exit "$(/bin/cat "$STUB_DIR/$f.code")"
`

const plainStub = `#!/bin/sh
printf '%s %s LC_ALL=%s\n' "${0##*/}" "$*" "$LC_ALL" >> "$STUB_DIR/log"
[ -f "$STUB_DIR/${0##*/}.out" ] && /bin/cat "$STUB_DIR/${0##*/}.out"
exit "$(/bin/cat "$STUB_DIR/${0##*/}.code")"
`

type outcome struct {
	stdout, stderr, log string
	code                int
}

// bins holds one directory of stubs per set of missing commands: macOS
// scans an executable the first time it runs, so a stub written per case
// would cost most of a second each.
var (
	binsMu sync.Mutex
	bins   = map[string]string{}
)

func binDir(work string, missing []string) (string, error) {
	key := strings.Join(missing, ",")
	binsMu.Lock()
	defer binsMu.Unlock()
	if dir, ok := bins[key]; ok {
		return dir, nil
	}
	dir, err := os.MkdirTemp(work, "bin")
	if err != nil {
		return "", err
	}
	for name, script := range map[string]string{"sysctl": sysctlStub, "iostat": plainStub, "df": plainStub} {
		if !strings.Contains(","+key+",", ","+name+",") {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
				return "", err
			}
		}
	}
	bins[key] = dir
	return dir, nil
}

// prepare makes a case's directory, each command's output and exit code
// in its _stub, and finds its stubs' directory.
func prepare(c cliCase, work string) (dir, bin string, err error) {
	var missing []string
	for _, name := range []string{"df", "iostat", "sysctl"} {
		for key, s := range c.stubs {
			if s.missing && (key == name || strings.HasPrefix(key, name+" ")) {
				missing = append(missing, name)
				break
			}
		}
	}
	if bin, err = binDir(work, missing); err != nil {
		return "", "", err
	}
	if dir, err = os.MkdirTemp(work, "case"); err != nil {
		return "", "", err
	}
	data := filepath.Join(dir, "_stub")
	if err := os.Mkdir(data, 0o755); err != nil {
		return "", "", err
	}
	for key, s := range c.stubs {
		file := map[string]string{"sysctl vm.loadavg": "loadavg", "sysctl pressure": "pressure", "sysctl level": "level",
			"iostat": "iostat", "df": "df"}[key]
		if err := os.WriteFile(filepath.Join(data, file+".out"), []byte(s.out), 0o644); err != nil {
			return "", "", err
		}
		if err := os.WriteFile(filepath.Join(data, file+".code"), []byte(fmt.Sprint(s.code)), 0o644); err != nil {
			return "", "", err
		}
	}
	return dir, bin, nil
}

// runCLI runs one side of a case in its directory, the stubs alone on PATH.
func runCLI(argv []string, c cliCase, dir, bin string) (outcome, error) {
	data := filepath.Join(dir, "_stub")
	logFile := filepath.Join(data, "log")
	os.Remove(logFile)
	env := []string{"PATH=" + bin, "STUB_DIR=" + data, "HOME=" + dir, "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8"}
	cmd := exec.Command(argv[0], append(argv[1:], c.args...)...)
	cmd.Dir = dir
	cmd.Env = append(env, c.env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		return outcome{}, fmt.Errorf("%s: %w", c.name, err)
	}
	log, _ := os.ReadFile(logFile)
	return outcome{stdout.String(), stderr.String(), string(log), code}, nil
}

// rubyRaise is the first line of Ruby's report of a raise that reached main:
// where, then the message and class the port prints after "load.rb: ".
var rubyRaise = regexp.MustCompile(`\A.*load\.rb:\d+:in '[^']*': (.*)`)

// same compares two runs; a raise's stderr is Ruby's backtrace against the
// port's one line, so there the warnings before it, the message and the
// class must agree.
func same(r, g outcome) bool {
	if r.stdout != g.stdout || r.code != g.code || r.log != g.log {
		return false
	}
	if r.code == 1 && r.stdout == "" {
		cut := strings.Index(r.stderr, script)
		if cut < 0 {
			cut = strings.Index(r.stderr, "load.rb:")
		}
		if cut < 0 {
			return false
		}
		first, _, _ := strings.Cut(r.stderr[cut:], "\n")
		m := rubyRaise.FindStringSubmatch(first)
		return m != nil && g.stderr == r.stderr[:cut]+"load.rb: "+m[1]+"\n"
	}
	return r.stderr == g.stderr
}

func TestCLI(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the CLI level stubs sysctl and iostat; on Linux the CPU sample reads the live /proc/stat")
	}
	ruby := rubyPath(t)
	work := t.TempDir()
	flowTools := filepath.Join(work, "flow-tools")
	if out, err := exec.Command("go", "build", "-o", flowTools, "../../cmd/flow-tools").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	cases := cliCases()
	type mismatch struct {
		c    cliCase
		r, g outcome
	}
	var (
		mu         sync.Mutex
		mismatches []mismatch
		failures   []error
		busy, oks  int
		wg         sync.WaitGroup
		queue      = make(chan cliCase)
	)
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range queue {
				var r, g outcome
				dir, bin, err1 := prepare(c, work)
				var err2 error
				if err1 == nil {
					r, err1 = runCLI([]string{ruby, script}, c, dir, bin)
					g, err2 = runCLI([]string{flowTools, "load"}, c, dir, bin)
				}
				mu.Lock()
				switch {
				case err1 != nil || err2 != nil:
					failures = append(failures, fmt.Errorf("%v %v", err1, err2))
				case !same(r, g):
					mismatches = append(mismatches, mismatch{c, r, g})
				}
				if r.code == 3 {
					busy++
				} else if strings.HasSuffix(r.stdout, "— ok\n") {
					oks++
				}
				mu.Unlock()
			}
		}()
	}
	for _, c := range cases {
		queue <- c
	}
	close(queue)
	wg.Wait()
	for _, err := range failures {
		t.Error(err)
	}
	fmt.Printf("cli: %d cases, %d mismatches (Ruby: %d busy, %d ok)\n", len(cases), len(mismatches), busy, oks)
	for i, m := range mismatches {
		if i == 40 {
			break
		}
		t.Errorf("%s %q\n  ruby: %q %q %d %q\n  go:   %q %q %d %q", m.c.name, m.c.args, m.r.stdout, m.r.stderr, m.r.code, m.r.log,
			m.g.stdout, m.g.stderr, m.g.code, m.g.log)
	}
	if len(cases) < 400 || busy < 50 || oks < 50 {
		t.Errorf("a thin corpus: %d cases, %d busy, %d ok", len(cases), busy, oks)
	}
}

// cliCases is the flag corpus crossed with the stub scenarios the issue
// names: normal, sysctl failing or missing, iostat with one row, garbage,
// df failing, missing or wrapped, and the C locale.
func cliCases() []cliCase {
	const iostatHead = "        cpu    load average\n   us sy id   1m   5m   15m\n"
	normal := map[string]stub{
		"sysctl vm.loadavg": {out: "{ 2.44 9.86 15.56 }\n"},
		"sysctl pressure":   {out: "1\n"},
		"sysctl level":      {out: "45\n"},
		"iostat":            {out: iostatHead + "   21 14 66  44.18 39.95 38.76\n   40 50 11  44.18 39.95 38.76\n"},
		"df":                {out: "Filesystem   1024-blocks      Used Available Capacity  Mounted on\n/dev/disk3s5   971350180 520000000 400000000    57%    /System/Volumes/Data\n"},
	}
	with := func(changes map[string]stub) map[string]stub {
		m := map[string]stub{}
		for k, v := range normal {
			m[k] = v
		}
		for k, v := range changes {
			m[k] = v
		}
		return m
	}
	scenarios := map[string]map[string]stub{
		"normal":              normal,
		"sysctl exits 1":      with(map[string]stub{"sysctl vm.loadavg": {code: 1}, "sysctl pressure": {code: 1}, "sysctl level": {code: 1}}),
		"sysctl missing":      with(map[string]stub{"sysctl vm.loadavg": {missing: true}}),
		"pressure fails":      with(map[string]stub{"sysctl pressure": {out: "4\n", code: 1}}),
		"critical":            with(map[string]stub{"sysctl pressure": {out: "4\n"}}),
		"level garbage":       with(map[string]stub{"sysctl level": {out: "unknown oid\n"}, "sysctl pressure": {out: "2\n"}}),
		"iostat one row":      with(map[string]stub{"iostat": {out: iostatHead + "   21 14 66  1 1 1\n"}}),
		"iostat missing":      with(map[string]stub{"iostat": {missing: true}}),
		"iostat busy":         with(map[string]stub{"iostat": {out: iostatHead + "   1 1 1 1 1 1\n   90 8 2 1 1 1\n"}}),
		"garbage":             with(map[string]stub{"sysctl vm.loadavg": {out: "\xff\xfe"}, "iostat": {out: "x\n"}, "df": {out: "no such file\n"}, "sysctl level": {out: "140"}}),
		"df fails":            with(map[string]stub{"df": {code: 1}}),
		"df missing":          with(map[string]stub{"df": {missing: true}}),
		"df wrapped low":      with(map[string]stub{"df": {out: "Filesystem 1024-blocks Used Available Capacity Mounted on\n//user@host/share\n   100000000 95000000 5000000 95% /Volumes/My Share\n"}}),
		"everything missing":  {"sysctl vm.loadavg": {missing: true}, "iostat": {missing: true}, "df": {missing: true}},
		"load comma, mem low": with(map[string]stub{"sysctl vm.loadavg": {out: "{ 12,75 1,00 1,00 }\n"}, "sysctl level": {out: "12\n"}}),
	}
	flags := [][]string{nil, {"--max-cpu", "90"}, {"--max-cpu=90"}, {"--max-cpu", "90", "--max-cpu=91"}, {"--max-cpu=9_0"}, {"--max-cpu", "0x5A"},
		{"--max-cpu", ".5"}, {"--max-cpu", "5."}, {"--max-cpu", " 90 "}, {"--max-cpu", "1e400"}, {"--max-cpu", "inf"}, {"--max-cpu", "NaN"},
		{"--max-cpu", "0"}, {"--max-cpu", "-1"}, {"--max-cpu", "100"}, {"--max-cpu", "100.5"}, {"--min-mem", "100"}, {"--min-mem", "0"},
		{"--min-mem", "50"}, {"--max-cpu"}, {"--max-cpu", "--min-mem", "5"}, {"--max", "2"}, {"--max=2"}, {"--max-cpu=9\n0"},
		{"--max-cpu", "\xff"}, {"--min-mem=5", "\xff"}, {"--frobnicate", "7"}, {"--min-disk", "50"}, {"--min-disk-gb", "500"},
		{"--min-disk", "100"}, {"--min-disk-gb", "many"}, {"--disk-path", "/"}, {"--disk-path=/tmp"}, {"--disk-path"},
		{"--disk-path", "-x"}, {"--disk-path", "--min-disk", "5"}, {"--max-cpu", "0", "--max", "2"}, {"--max-cpu", "\x1b#{x}\u0085é"}}
	var cases []cliCase
	for name, stubs := range scenarios {
		for _, args := range flags {
			cases = append(cases, cliCase{name: name, args: args, stubs: stubs})
		}
	}
	for _, args := range [][]string{{"--max-cpu", "é"}, {"--max-cpu=é"}, {"--min-mem", "\x01\xff"}, nil} {
		cases = append(cases, cliCase{name: "C locale", args: args, env: []string{"LANG=C", "LC_ALL=C"}, stubs: normal})
	}
	return cases
}

// TestCLIEncodings runs both on the real machine with arguments past ASCII
// under a UTF-8 and the C locale: which runs raise (exit 1, empty stdout)
// and their warnings must agree, whatever the live figures print.
func TestCLIEncodings(t *testing.T) {
	ruby := rubyPath(t)
	work := t.TempDir()
	flowTools := filepath.Join(work, "flow-tools")
	if out, err := exec.Command("go", "build", "-o", flowTools, "../../cmd/flow-tools").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	raised := 0
	for _, locale := range []string{utf8Locale(), "C"} {
		for _, args := range [][]string{{"--max-cpu", "\xff"}, {"--max-cpu=\xc3\xa9"}, {"--min-mem", "\x01é"}, {"\xff"},
			{"--max-cpu", "1", "--min-mem", "1", "--min-disk", "1", "--min-disk-gb", "1", "\xff"}, {"--disk-path", "\x1b\xff-"}} {
			var outcomes [2]outcome
			for i, argv := range [][]string{{ruby, script}, {flowTools, "load"}} {
				cmd := exec.Command(argv[0], append(argv[1:], args...)...)
				cmd.Dir = work
				cmd.Env = append(os.Environ(), "LANG="+locale, "LC_ALL="+locale)
				var stdout, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				code := 0
				if exit, ok := err.(*exec.ExitError); ok {
					code = exit.ExitCode()
				} else if err != nil {
					t.Fatal(err)
				}
				outcomes[i] = outcome{stdout: stdout.String(), stderr: stderr.String(), code: code}
			}
			r, g := outcomes[0], outcomes[1]
			rRaised, gRaised := r.code == 1 && r.stdout == "", g.code == 1 && g.stdout == ""
			if rRaised {
				raised++
			}
			if rRaised != gRaised || !rRaised && (r.stderr != g.stderr || g.stdout == "") || rRaised && !same(r, g) {
				t.Errorf("%s %q\n  ruby: %q %q %d\n  go:   %q %q %d", locale, args, r.stdout, r.stderr, r.code, g.stdout, g.stderr, g.code)
			}
		}
	}
	if raised < 3 {
		t.Errorf("only %d runs raised: the UTF-8 locale is not in effect", raised)
	}
}

func TestSameComparesTheRaise(t *testing.T) {
	ruby := outcome{stderr: "load.rb: ignoring --max-cpu nil\n" + script + ":250:in 'Dir.pwd': No such file or directory - getcwd (Errno::ENOENT)\n\tfrom " + script + ":323:in 'X'\n", code: 1}
	for g, want := range map[string]bool{
		"load.rb: ignoring --max-cpu nil\nload.rb: No such file or directory - getcwd (Errno::ENOENT)\n": true,
		"load.rb: ignoring --max-cpu nil\nload.rb: Permission denied - getcwd (Errno::EACCES)\n":         false,
		"load.rb: ignoring --max-cpu nil\nload.rb: No such file or directory - getcwd (ArgumentError)\n": false,
		"load.rb: No such file or directory - getcwd (Errno::ENOENT)\n":                                  false,
	} {
		if got := same(ruby, outcome{stderr: g, code: 1}); got != want {
			t.Errorf("same(%q) = %v", g, got)
		}
	}
}
