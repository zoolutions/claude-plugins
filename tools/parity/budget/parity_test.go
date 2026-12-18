//go:build parity

// Package budget runs plugins/flow/skills/follow-through/budget.rb and
// `flow-tools budget` on the same inputs, each in a fresh directory with a
// stub gh on PATH, and compares stdout, the exit code and the arguments gh
// was given. stderr is not compared: its wording may differ (budget's
// package comment names the gaps).
//
//	cd tools && go test -tags parity ./parity/budget -run TestParity -v -count=1
//
// It needs ruby on PATH with the json gem 3.3 or later (the strictness the
// port reproduces; Ruby 3.4 ships 2.9.1: `gem install json -v 3.3.0`).
// Cases that read the clock use stamps relative to now, centred in their
// rounding bucket, and a mismatch is run once more in case a bucket flipped
// between the two runs.
package budget

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type parityCase struct {
	name   string
	files  map[string][]byte
	args   []string
	env    []string
	ghOut  []byte // what the stub gh prints; nil prints nothing
	ghExit int
	locked []string // files made unreadable
	noGh   bool     // PATH without gh
}

type outcome struct {
	stdout string
	stderr string
	code   int
	gh     string // gh's arguments, one per line, as it got them
}

func (o outcome) same(p outcome) bool {
	return o.stdout == p.stdout && o.code == p.code && o.gh == p.gh
}

const ghStub = `#!/bin/sh
printf '%s\n' "$@" >> "$GH_LOG"
[ -n "$GH_OUT_FILE" ] && cat "$GH_OUT_FILE"
exit "${GH_EXIT:-0}"
`

var (
	repoRoot, _ = filepath.Abs("../../..")
	script      = filepath.Join(repoRoot, "plugins/flow/skills/follow-through/budget.rb")
)

// run runs one side of a case. It returns an error rather than failing the
// test: it runs on a worker goroutine, where t.Fatal would leave the queue
// without a reader.
func run(argv []string, c parityCase, work string) (outcome, error) {
	dir, err := os.MkdirTemp(work, "case")
	if err != nil {
		return outcome{}, err
	}
	for name, content := range c.files {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
			return outcome{}, err
		}
	}
	for _, name := range c.locked {
		if err := os.Chmod(filepath.Join(dir, name), 0); err != nil {
			return outcome{}, err
		}
	}
	bin := filepath.Join(dir, "_bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		return outcome{}, err
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(ghStub), 0o755); err != nil {
		return outcome{}, err
	}
	ghLog := filepath.Join(dir, "gh.log")
	path := bin + string(os.PathListSeparator) + os.Getenv("PATH")
	if c.noGh {
		path = "/nonexistent"
	}
	env := append(os.Environ(), "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8", "PATH="+path, "GH_LOG="+ghLog,
		"GH_EXIT="+strconv.Itoa(c.ghExit), "GH_OUT_FILE=")
	if c.ghOut != nil {
		out := filepath.Join(dir, "gh.out")
		if err := os.WriteFile(out, c.ghOut, 0o644); err != nil {
			return outcome{}, err
		}
		env = append(env, "GH_OUT_FILE="+out)
	}
	env = append(env, c.env...)
	cmd := exec.Command(argv[0], append(argv[1:], c.args...)...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		return outcome{}, fmt.Errorf("%s: %w", c.name, err)
	}
	logged, _ := os.ReadFile(ghLog)
	return outcome{stdout.String(), stderr.String(), code, string(logged)}, nil
}

// both runs a case through Ruby and the port, once more on a mismatch in
// case a rounding bucket flipped between the runs.
func both(rubyArgv, goArgv []string, c parityCase, work string) (r, g outcome, err error) {
	for range 2 {
		if r, err = run(rubyArgv, c, work); err != nil {
			return
		}
		if g, err = run(goArgv, c, work); err != nil || r.same(g) {
			return
		}
	}
	return
}

func buildFlowTools(t *testing.T, dir string) string {
	bin := filepath.Join(dir, "flow-tools")
	cmd := exec.Command("go", "build", "-o", bin, "../../cmd/flow-tools")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// checkRuby is the ruby executable itself (not a version manager's shim,
// which a case's PATH without gh would break) and its versions; it fails
// unless that ruby loads a json gem as strict as the port.
func checkRuby(t *testing.T) (string, string) {
	out, err := exec.Command("ruby", "-rrbconfig", "-e", `require "json"; print RbConfig.ruby, "\n", RUBY_VERSION, " ", JSON::VERSION`).Output()
	if err != nil {
		t.Fatalf("parity needs ruby on PATH: %v", err)
	}
	ruby, versions, _ := strings.Cut(string(out), "\n")
	jsonVersion := strings.Fields(versions)[1]
	part := append(strings.Split(jsonVersion, "."), "0")
	major, _ := strconv.Atoi(part[0])
	minor, _ := strconv.Atoi(part[1])
	if major < 3 || major == 3 && minor < 3 {
		t.Fatalf("ruby loads json %s; the port matches json 3.3's strictness: gem install json -v 3.3.0", jsonVersion)
	}
	return ruby, "ruby " + strings.Replace(versions, " ", ", json ", 1)
}

func TestParity(t *testing.T) {
	ruby, versions := checkRuby(t)
	work := t.TempDir()
	goArgv := []string{buildFlowTools(t, work), "budget"}
	rubyArgv := []string{ruby, script}
	cases := allCases()

	type mismatch struct {
		c          parityCase
		ruby, port outcome
	}
	var (
		mu         sync.Mutex
		mismatches []mismatch
		failures   []error
		lines      int // cases where Ruby printed a budget line
		usage      int // and where it exited 2
		wg         sync.WaitGroup
		queue      = make(chan parityCase)
	)
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range queue {
				r, g, err := both(rubyArgv, goArgv, c, work)
				mu.Lock()
				switch {
				case err != nil:
					failures = append(failures, err)
				case !r.same(g):
					mismatches = append(mismatches, mismatch{c, r, g})
				}
				if strings.HasPrefix(r.stdout, "Budget: ") {
					lines++
				}
				if r.code == 2 {
					usage++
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
	fmt.Printf("%s\ncases: %d mismatches: %d (budget lines: %d, usage errors: %d)\n", versions, len(cases), len(mismatches), lines, usage)
	for _, m := range mismatches {
		t.Errorf("%s %q\n  ruby: %q %q %d gh=%q\n  go:   %q %q %d gh=%q", m.c.name, m.c.args,
			m.ruby.stdout, m.ruby.stderr, m.ruby.code, m.ruby.gh, m.port.stdout, m.port.stderr, m.port.code, m.port.gh)
	}
	if len(cases) < 3000 {
		t.Errorf("only %d cases", len(cases))
	}
	// A positive control: a harness that ran nothing, or a script that
	// printed nothing, would match everywhere.
	if lines < 2500 || usage < 400 {
		t.Errorf("only %d budget lines and %d usage errors from Ruby", lines, usage)
	}
}

// --- the cases ---------------------------------------------------------------

func iso(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05Z") }

// ago is a stamp secs seconds before now, whole seconds.
func ago(secs int) string {
	return iso(time.Now().Truncate(time.Second).Add(-time.Duration(secs) * time.Second))
}

func notesText(started *string, rows *string, extra string) string {
	var sb strings.Builder
	if started != nil {
		sb.WriteString("Started: " + *started + "\n\n")
	}
	sb.WriteString("# Implementation notes\n\n## Log\n- x\n")
	if rows != nil {
		sb.WriteString("\n## Estimate\n\n| | Estimate |\n|---|---|\n" + *rows + "\n")
	}
	return sb.String() + extra
}

func s(v string) *string { return &v }

func notesFile(text string) map[string][]byte {
	return map[string][]byte{"implementation-notes.md": []byte(text)}
}

func est(rows string) string { return "## Estimate\n\n| | Estimate |\n|---|---|\n" + rows + "\n" }

func ghJSON(body string, comments ...string) []byte {
	type comment struct {
		Body string `json:"body"`
	}
	cs := []comment{}
	for _, c := range comments {
		cs = append(cs, comment{c})
	}
	out, _ := json.Marshal(map[string]any{"body": body, "comments": cs})
	return out
}

var cells = []string{
	"2–4 h", "2-4 h", "2—4 h", "1 to 3 h", "1 TO 3 h", "~6 h", "~ 6 h", "45 min", "45 min–1.5 h", "30–90 min", "30–60 min",
	"1.5 h", "1.5–2.5 hrs", "2 hours", "2 hour", "3 minutes", "3 minute", "3 mins", "90 mins–2 hours", "a while", "", "-", "0",
	"0–0 h", "4–2 h", "2\u00a0h", "2 – 4 h", "2\u202fh", "2\u3000h", "2 hé", "2 h\u0301", "2 hello", "2hrs", "2h", "2H", "2 Hr",
	"2HRS", "about 2–4 h", "2–4 h (maybe)", "**2–4 h**", "`2–4 h`", "_2–4 h_", "2–4", "3", "3+ min", "**45** min", "45+ min",
	"1–2 min", "30 min – 1 h", "1 h – 90 min", "1 h–30 min", "0.5 h", ".5 h", "1e3 h", "1,5 h", "1 000 h", "２ h", "2 ｈ", "2 h–",
	"–2 h", "2–", "2 to", "to 2", "2 to 4", "10 to 20 min", "10 to 2 h", "2 h to 1 h", "7 min–1 h", "1 hr 30 min",
	"99999999999999999999999 h", strings.Repeat("9", 400) + " h", "1 h 𝒳", "1 h\v", "~~3 h", "3 h~", "2 - 4 h", "2 -4 h",
	"2- 4 h", "2--4 h", "2–4h", "2 —4 h", "XS", "M", "S–L", "2 h½", "2 h²", "2 hª", "2 h·", "2 hourſ", "45 minſ", "2 \u212Ah",
	"45 MIN", "45 Min–1.5 H", "1.05 h", "1.15 h", "90 minſ–2 h", "90 MINſ–2 h", "90 minß–2 h", "90 min\ufb06", "2 Hourſ to 3",
	"2 hrſ min", "45 min hrſ",
}

var labels = []string{
	"Active time", "active time", "ACTIVE TIME", "**Active time**", "`Active time`", "_Active_ time", "Active  time",
	"Active time ", "Validation passes", "Review rounds", "Size", "Files", "Actİve time", "\u212Aactive time",
}

var stamps = []string{
	"2020-01-01T00:00:00Z", "2020-01-01T00:00:00z", "2020-01-01t00:00:00Z", "2020-01-01T00:00:00", "2020-01-01T00:00:00+00:00",
	"2020-01-01T00:00:00+0000", "2020-01-01T00:00:00+00", "2020-01-01T00:00:00-05:00", "2020-01-01T00:00:00+05:30",
	"2020-01-01T00:00:00+0530", "2020-01-01T00:00:00-00:30", "2020-01-01T00:00:00+14:00", "2020-01-01T00:00:00+99:99",
	"2020-01-01T00:00:00+24:00", "2020-01-01T00:00:00-24:00", "2020-01-01T00:00:00+23:59", "2020-01-01T00:00:00.123Z",
	"2020-01-01T00:00:00.1234567890123Z", "2020-01-01T00:00:00.Z", "2020-01-01T00:00Z", "2020-01-01", "2020-01-01 00:00:00Z",
	"2020-1-1T00:00:00Z", "20200101T000000Z", "2020-01-01T24:00:00Z", "2020-01-01T24:00:01Z", "2020-01-01T24:01:00Z",
	"2020-01-01T23:59:60Z", "2020-01-01T23:59:61Z", "2020-01-01T25:00:00Z", "2020-01-01T25:00:00+02:00",
	"2020-01-01T24:30:00+01:00", "2020-01-01T00:60:00Z", "2020-00-01T00:00:00Z", "2020-13-01T00:00:00Z",
	"2020-13-01T00:30:00+01:00", "2020-14-01T00:30:00+01:00", "2020-01-00T00:00:00Z", "2020-01-32T00:00:00Z",
	"2020-01-32T00:30:00+01:00", "2020-02-30T00:00:00Z", "2019-02-29T00:00:00Z", "2020-02-31T00:00:00Z", "2020-04-31T00:00:00Z",
	"2020-06-31T12:00:00Z", "2020-12-31T23:59:59-23:59", "2020-03-01T00:30:00+01:00", "2020-03-01T00:30:00+05:45",
	"2020-03-31T22:00:00-03:00", "2020-01-31T23:00:00-02:00", "2020-02-29T23:00:00-02:00", "2019-12-31T23:00:00-02:00",
	"2020-01-01T00:00:59+00:00:01", "0099-01-01T00:00:00Z", "-0001-01-01T00:00:00Z", "99-01-01T00:00:00Z",
	"12020-01-01T00:00:00Z", "1970-01-01T00:00:00Z", "1969-12-31T23:59:59Z", "1900-01-01T00:00:00Z", "0001-01-01T00:00:00Z",
	"yesterday-ish", "now", "2020-01-01T00:00:00Zjunk", "2020-01-01T00:00:00 Z", "2020-01-01T00:00:00Z,",
	"2020-01-01T00:00:00ZZ", "２０２０-01-01T00:00:00Z", "2020‐01‐01T00:00:00Z", "+2020-01-01T00:00:00Z",
	"2020-01-01T00:00:00+1", "2020-01-01T00:00:00+123", "2020-01-01T00:00:00+1:00", "2020-01-01T00:00:00 +01:00",
	"2020-01-01T00:00:00GMT", "2020-01-01T00:00:00UTC", "9999-12-31T23:59:59Z", "2020-01-01T00:00:00.5+01:00",
	"2020-01-01T00:00:00,5Z", "2020-07-01T12:00:00", "2020-02-30T12:00:00",
}

var stampLines = []string{
	"Started: 2020-01-01T00:00:00Z (#12)", "Started:2020-01-01T00:00:00Z (#12)", "Started:\t2020-01-01T00:00:00Z\t(#12)",
	"Started: 2020-01-01T00:00:00Z  (#12)  ", "Started: 2020-01-01T00:00:00Z (#12) x", "Started: 2020-01-01T00:00:00Z (12)",
	"Started: 2020-01-01T00:00:00Z(#12)", "Started: 2020-01-01T00:00:00Z (#012)", "Started: 2020-01-01T00:00:00Z (#)",
	"Started: 2020-01-01T00:00:00Z (#99999999999999999999)", "started: 2020-01-01T00:00:00Z", "  Started: 2020-01-01T00:00:00Z",
	"Started: 2020-01-01T00:00:00Z\r", "Started:", "Started: ", "Started: x y", "Started:  2020-01-01T00:00:00Z",
	"Started: 2020-01-01T00:00:00Z \v", "Started: 2020-01-01T00:00:00Z\v(#12)", "Started: (#12)",
	"Started: 2020-01-01T00:00:00Z (#12)\r", "Started: 2020-01-01T00:00:00Z\u00a0(#12)", "Started: 2020-01-01T00:00:00Z (#１２)",
}

var tokens = []string{
	"--validator", "--review", "--notes", "--estimate", "--issue", "--repo", "--help", "-h", "--version", "--", "-", "-n", "-v",
	"-r", "-e", "-i", "-x", "-abc", "n.md", "e.md", "empty.md", "3", "0", "-1", "+4", "0x1f", "010", "08", "1_0", "1__0", "0b11",
	"0B11", "0o7", "99999999999999999999", "many", "", " 3", "3 ", "3.0", "1e3", "٣", "２", "--notes=n.md", "--notes=",
	"--estimate=e.md", "--validator=5", "--validator=", "--review=x", "--issue=7", "--issue=08", "--repo=a/b", "--VALIDATOR",
	"--Notes", "--val", "--va", "--v", "--ver", "--vers", "--rev", "--re", "--r", "--no", "--n", "--e", "--es", "--is", "--i",
	"--he", "--h", "--help=1", "--version=2", "--bogus", "--bogus=1", "--=", "--=5", "---", "--no-notes", "-n=n.md", "-nn.md",
	"-n=", "-vx", "-v3", "-v=3", "-h3", "-V", "-H", "-5", "-é", "--é", "-notes", "-validator", "a/b", "extra", "--notes=n.md=x",
	"--validator=0x10", "--validator=-2", "-2", "-h=", "-h=x", "-hx", "-h-", "-*", "--*", "--*-c", "--*-zsh",
	"--*-completion-bash=--v", "--*-completion-bash=--", "--*-completion-bash=-", "--*-completion-bash",
	"--*-completion-bash=--r", "--*-completion-bash=--V", "--*-completion-zsh", "--*-completion-zsh=x",
	"--*_completion_bash=--v", "--*-c-b=--no", "--version=ruby", "--n-x", "--val_", "--va-l", "--ISS", "--i\u017f",
	"--i\u00df", "--e\ufb06", "--\u017f", "--\xff", "\xff", "--notes=\xff",
}

// localeTokens run under each locale: Ruby's ARGV is UTF-8 or US-ASCII by
// it, which decides case folding and whether bytes that are not UTF-8 raise.
var localeTokens = [][]string{
	{"\xff"}, {"--\xff"}, {"--notes=\xff"}, {"-n\xff"}, {"--notes", "\xff"}, {"--validator", "\xff"}, {"--repo", "a\xff"},
	{"--", "\xff"}, {"--bogus", "\xff"}, {"--help", "\xff"}, {"--i\u017f", "1"}, {"--i\u00df", "1"}, {"--e\ufb06", "e.md"},
	{"--*-completion-bash=--i\u017f"}, {"--*-completion-bash=--\xff"}, {"--v\u00e9", "1"}, {"-\u00e9"}, {"\u00e9"},
}

var locales = [][]string{
	{"LC_ALL=en_US.UTF-8"}, {"LC_ALL=C.UTF-8"}, {"LC_ALL=C"}, {"LC_ALL=POSIX"}, {"LC_ALL=en_US.utf8"}, {"LC_ALL=UTF-8"},
	{"LC_ALL=", "LC_CTYPE=", "LANG=C.UTF-8"}, {"LC_ALL=", "LC_CTYPE=en_US.UTF-8", "LANG=C"}, {"LC_ALL=xx_YY.UTF-8"}, {"LC_ALL=sr_RS.UTF-8@latin"},
}

// zones and zoneless stamps: a clock that runs twice or skips, local mean
// time, POSIX TZ strings, a TZ the C library cannot read. Not a POSIX
// string without rules (EST5EDT where tzdata-legacy is not installed): the
// C library borrows posixrules' rules for it, each its own way (budget's
// package comment).
var zones = []string{
	"America/New_York", "Australia/Sydney", "Australia/Lord_Howe", "Europe/Moscow", "America/St_Johns", "Asia/Tokyo",
	"Europe/Stockholm", "NZ-CHAT", "JST-9", "UTC-3", "<+03>-3", "<-0330>3:30", "EST5EDT,M3.2.0,M11.1.0",
	"CET-1CEST,M3.5.0,M10.5.0/3", ":JST-9", ":America/New_York", "garbage", "",
	// Rules whose January is summer, a negative DST, a signed rule time
	// (no zone on macOS), a week-long one, and names under three letters.
	"AEST-10AEDT,M10.1.0,M4.1.0/3", "IST-1GMT0,M10.5.0,M3.5.0/1", "<-03>3<-02>,M3.5.0/-2,M10.5.0/-1",
	"XYZ-3XYZ,M3.5.0/168,M10.5.0", "A1", "<A>1",
}

var zonelessStamps = []string{
	"2025-11-02T01:30:00", "2025-11-02T00:59:59", "2025-11-02T02:00:00", "2025-03-09T02:30:00", "2025-03-09T01:59:59",
	"2025-04-06T02:30:00", "2025-10-05T02:30:00", "2025-04-06T01:45:00", "2025-10-05T02:15:00", "2014-10-26T01:30:00",
	"2011-03-27T02:30:00", "2025-03-30T02:30:00", "2025-10-26T02:30:00", "1883-01-01T00:00:00", "1800-01-01T00:00:00",
	"1901-12-13T00:00:00", "1901-12-14T12:00:00", "1916-05-14T23:30:00", "1960-07-01T12:00:00", "1969-12-31T23:59:59",
	"1970-01-01T00:00:00", "1970-03-24T23:05:14", "2000-04-02T02:30:00", "2000-03-20T12:00:00", "0001-01-01T00:00:00", " 2020-01-01T00:00:00Z\t",
}

func allCases() []parityCase {
	var cases []parityCase
	add := func(c parityCase) { cases = append(cases, c) }
	rng := rand.New(rand.NewPCG(67, 7))

	// 1. Estimate cells, labels, table shapes and headings.
	for _, cell := range cells {
		row := "| Active time | " + cell + " |"
		for _, vr := range [][2]string{{"0", "0"}, {"2", "1"}} {
			add(parityCase{name: "cell " + cell, files: notesFile(notesText(s(ago(5040)), s(row), "")),
				args: []string{"--validator", vr[0], "--review", vr[1]}})
		}
		add(parityCase{name: "count cell " + cell,
			files: notesFile(notesText(s(ago(5040)), s("| Validation passes | "+cell+" |\n| Review rounds | "+cell+" |"), "")),
			args:  []string{"--validator", "3", "--review", "2"}})
		add(parityCase{name: "size cell " + cell, files: notesFile(notesText(s(ago(5040)), nil, "")),
			args: []string{"--issue", "47"}, ghOut: ghJSON(est("| Active time | 1–2 h |"), est("| Size | "+cell+" |"))})
	}
	for _, label := range labels {
		add(parityCase{name: "label " + label,
			files: notesFile(notesText(s(ago(5040)), s("| "+label+" | 2–4 h |\n| Validation passes | 1–2 |"), ""))})
	}
	shapes := map[string]string{
		"no outer pipes": "Active time | 2–4 h", "double trailing": "| Active time | 2–4 h ||",
		"extra columns": "| Active time | 2–4 h | note | more |", "label only": "| Active time |", "label only 2": "| Active time ||",
		"tabs": "|\tActive time\t|\t2–4 h\t|", "crlf": "| Active time | 2–4 h |\r\n| Review rounds | 1–2 |\r",
		"last row wins": "| Active time | 2–4 h |\n| Active time | 5–6 h |", "last row unparsable": "| Active time | 2–4 h |\n| Active time | a while |",
		"bullets": "- Active time | 2–4 h", "leading spaces": "   | Active time | 2–4 h |   ", "nul": "| Active time | 2–4 h |\x00",
		"empty cell": "| Active time |  | 2–4 h |", "no spaces": "|Active time|2–4 h|", "emoji": "| Active time | 2–4 h 🎉 |",
		"size only": "| Size | M |", "files only": "| Files | 3–5 |", "vertical tabs": "|\vActive time\v|\v2–4 h\v|",
		"nbsp around": "|\u00a0Active time\u00a0|\u00a02–4 h\u00a0|",
	}
	for name, rows := range shapes {
		add(parityCase{name: "shape " + name, files: notesFile(notesText(s(ago(5040)), s(rows), "")), args: []string{"--validator", "1"}})
	}
	headings := map[string]string{
		"two tables, the last wins": notesText(s(ago(5040)), s("| Active time | 1–2 h |"), "\n## Estimate\n\n| Active time | 8–9 h |\n"),
		"a later section":           notesText(s(ago(5040)), s("| Active time | 1–2 h |"), "\n## Later\n\n| Review rounds | 9 |\n"),
		"lowercase":                 notesText(s(ago(5040)), nil, "\n## estimate\n| Active time | 1–2 h |\n"),
		"h3":                        notesText(s(ago(5040)), nil, "\n### Estimate\n| Active time | 1–2 h |\n"),
		"trailing spaces":           notesText(s(ago(5040)), nil, "\n## Estimate   \n| Active time | 1–2 h |\n"),
		"Estimates":                 notesText(s(ago(5040)), nil, "\n## Estimates\n| Active time | 1–2 h |\n"),
		"at the end":                notesText(s(ago(5040)), nil, "\n## Estimate\n"),
		"at the end, no newline":    notesText(s(ago(5040)), nil, "\n## Estimate"),
		"a second empty one":        notesText(s(ago(5040)), s("| Active time | 1–2 h |"), "\n## Estimate\n"),
		"crlf":                      notesText(s(ago(5040)), nil, "\n## Estimate\r\n| Active time | 1–2 h |\r\n"),
		"##Not":                     notesText(s(ago(5040)), nil, "\n## Estimate\n| Active time | 1–2 h |\n##Not\n| Review rounds | 9 |\n"),
		"nbsp after the hashes":     notesText(s(ago(5040)), nil, "\n##\u00a0Estimate\n| Active time | 1–2 h |\n"),
		"vertical tab":              notesText(s(ago(5040)), nil, "\n##\vEstimate\n| Active time | 1–2 h |\n"),
		"indented":                  notesText(s(ago(5040)), nil, "\n  ## Estimate\n| Active time | 1–2 h |\n"),
		"split by a newline":        notesText(s(ago(5040)), nil, "\n##\nEstimate\n| Active time | 1–2 h |\n"),
		"ESTIMATE":                  notesText(s(ago(5040)), nil, "\n## ESTIMATE\n| Active time | 1–2 h |\n"),
		"tab":                       notesText(s(ago(5040)), nil, "\n##\tEstimate\t\n| Active time | 1–2 h |\n"),
		"a long s":                  notesText(s(ago(5040)), nil, "\n## Eſtimate\n| Active time | 1–2 h |\n"),
		"the st ligature":           notesText(s(ago(5040)), nil, "\n## E\ufb06imate\n| Active time | 1–2 h |\n"),
		"the long-s-t ligature":     notesText(s(ago(5040)), nil, "\n## E\ufb05IMATE\n| Active time | 1–2 h |\n"),
		"a dotless i":               notesText(s(ago(5040)), nil, "\n## Est\u0131mate\n| Active time | 1–2 h |\n"),
		"a Kelvin sign":             notesText(s(ago(5040)), nil, "\n## Estimat\u212a\n| Active time | 1–2 h |\n"),
	}
	for name, text := range headings {
		add(parityCase{name: "heading " + name, files: notesFile(text), args: []string{"--review", "1"}})
	}

	// 2. Start stamps, under three zones.
	for _, stamp := range stamps {
		for _, tz := range []string{"", "America/New_York", "Asia/Kolkata"} {
			c := parityCase{name: "stamp " + stamp + " " + tz, files: notesFile(notesText(s(stamp), s("| Active time | 2–4 h |"), ""))}
			if tz != "" {
				c.env = []string{"TZ=" + tz}
			}
			add(c)
		}
	}
	for _, line := range stampLines {
		for _, issue := range []string{"", "12", "13", "012", "0x0c", "99999999999999999999"} {
			c := parityCase{name: "stamp line " + line + " " + issue,
				files: notesFile(line + "\n\n## Estimate\n| Active time | 2–4 h |\n"), ghExit: 1}
			if issue != "" {
				c.args = []string{"--issue", issue}
			}
			add(c)
		}
	}
	add(parityCase{name: "two stamps", files: notesFile("intro\nStarted: " + ago(5040) + "\nStarted: 2020-01-01T00:00:00Z\n")})
	add(parityCase{name: "a later stamp", files: notesFile("# t\n\nStarted: " + ago(5040) + "\n")})
	add(parityCase{name: "an indented stamp", files: notesFile("  Started: " + ago(5040) + "\n")})
	for _, secs := range []int{0, 60, 1440, 3000, 3540, 3600, 3660, 3780, 5040, 36000, 360000, 3600*24*3 + 1080} {
		add(parityCase{name: "elapsed " + strconv.Itoa(secs),
			files: notesFile(notesText(s(ago(secs)), s("| Active time | 2–4 h |\n| Validation passes | 1–2 |"), ""))})
	}
	add(parityCase{name: "a future stamp", files: notesFile(notesText(s(ago(-3600)), s("| Active time | 2–4 h |"), ""))})
	for _, high := range []string{"1.4 h", "1.3 h", "1.5 h", "84 min", "83 min", "85 min"} {
		add(parityCase{name: "over " + high, files: notesFile(notesText(s(ago(5040)), s("| Active time | 1–"+high+" |"), ""))})
	}
	for _, zone := range zones {
		for _, stamp := range zonelessStamps {
			add(parityCase{name: "zoneless " + stamp + " TZ=" + zone, env: []string{"TZ=" + zone},
				files: notesFile(notesText(s(stamp), s("| Active time | 2–4 h |"), ""))})
		}
	}
	for _, locale := range []string{"C", "POSIX"} {
		add(parityCase{name: "locale " + locale, env: []string{"LC_ALL=" + locale, "LANG=" + locale},
			files: notesFile(notesText(s(ago(5040)), s("| Active time | 2–4 h |"), "\n## Problems\n- wait: CI — waited\n"))})
	}

	// 3. The command line: one, two and three words.
	n := notesText(s(ago(5040)), s("| Active time | 2–4 h |\n| Validation passes | 1–2 |\n| Review rounds | 1–2 |"), "")
	base := map[string][]byte{"implementation-notes.md": []byte(n), "n.md": []byte(n), "=n.md": []byte(n), "n=n.md": []byte(n),
		"e.md": []byte("## Estimate\n| Active time | 8–9 h |\n"), "empty.md": nil}
	for _, tok := range tokens {
		add(parityCase{name: "argv1", files: base, args: []string{tok}, ghExit: 1})
	}
	for _, args := range localeTokens {
		for _, env := range locales {
			add(parityCase{name: "locale " + strings.Join(env, " "), files: base, args: args, env: env, ghExit: 1})
		}
	}
	var pairs [][]string
	for _, a := range tokens {
		for _, b := range tokens {
			pairs = append(pairs, []string{a, b})
		}
	}
	rng.Shuffle(len(pairs), func(i, j int) { pairs[i], pairs[j] = pairs[j], pairs[i] })
	for _, p := range pairs[:900] {
		add(parityCase{name: "argv2", files: base, args: p, ghExit: 1})
	}
	pool := append(append([]string{}, tokens[:30]...), "--notes=n.md", "--validator=5", "n.md", "--issue=7")
	for range 500 {
		add(parityCase{name: "argv3", files: base, ghExit: 1,
			args: []string{pool[rng.IntN(len(pool))], pool[rng.IntN(len(pool))], pool[rng.IntN(len(pool))]}})
	}
	for _, args := range [][]string{
		{"--notes", "n.md", "--validator", "2", "--review", "3"}, {"-n", "n.md", "-v", "2", "-r"}, {"--notes", "missing.md"},
		{"--notes", "."}, {"--notes", ""}, {"--estimate", "missing.md"}, {"--estimate", "empty.md", "--notes", "n.md"},
		{"--notes", "_bin"},
	} {
		add(parityCase{name: "flow", files: base, args: args, ghExit: 1})
	}
	add(parityCase{name: "an estimate that is a directory", files: notesFile(notesText(s(ago(5040)), nil, "")),
		args: []string{"--estimate", "_bin", "--issue", "4"}, ghExit: 1})
	add(parityCase{name: "empty notes", files: notesFile("")})
	add(parityCase{name: "notes unreadable", files: map[string][]byte{"implementation-notes.md": []byte(n), "locked.md": []byte(n)},
		args: []string{"--notes", "locked.md"}, locked: []string{"locked.md"}})
	add(parityCase{name: "an estimate unreadable", files: map[string][]byte{"implementation-notes.md": []byte(notesText(s(ago(5040)), nil, "")),
		"locked.md": []byte(n)}, args: []string{"--estimate", "locked.md"}, locked: []string{"locked.md"}})

	// 4. Bytes that are not UTF-8.
	for _, seq := range []string{"\xff", "\xff\xfe", "\xe3\x81", "\xe3", "\xf0\x9f", "\xf0\x9f\x98", "\xc0\x80", "\xc1\xbf",
		"\xe0\x80\x80", "\xe0\xa0", "\xed\xa0\x80", "\xed\xa0", "\xf4\x90\x80\x80", "\xf4\x8f", "\xf5\x80", "\x80", "\xbf\xbf",
		"\xe3\x81\xe3\x81", "\xf0\x80\x80", "\xf0\x90", "\xf8\x88\x80\x80\x80", "\xc2", "\xdf", "\xe1\x80", "\xe1\xc0", "\xef\xbf",
		"\xf1\x80\x80", "\xf3\xbf\xbf"} {
		add(parityCase{name: "scrub", files: notesFile(notesText(s(ago(5040)), nil, "\n## Estimate\n| Active time | 2 h"+seq+" |\n"))})
		add(parityCase{name: "scrub label", files: notesFile(notesText(s(ago(5040)), nil, "\n## Estimate\n| Active"+seq+" time | 2 h |\n"))})
	}
	add(parityCase{name: "a BOM first", files: notesFile("\uFEFF" + notesText(s(ago(5040)), s("| Active time | 2–4 h |"), ""))})
	add(parityCase{name: "NUL in a cell", files: notesFile(notesText(s(ago(5040)), s("| Active time | 2\x00–4 h |"), ""))})

	// 5. What gh prints.
	ntp := notesFile(notesText(s(ago(5040)+" (#47)"), nil, ""))
	body := est("| Active time | 1–2 h |")
	gh := map[string]string{
		"body only": string(ghJSON(body)), "a comment wins": string(ghJSON(body, est("| Active time | 3–5 h |"))),
		"the latest parsing comment": string(ghJSON("b", est("| Active time | 3–5 h |"), est("| Active time | 6–7 h |"), "no table")),
		"a size-only comment parses": string(ghJSON(body, est("| Size | M |"))),
		"a bad size comment":         string(ghJSON(body, est("| Size | Huge |"))),
		"a files comment":            string(ghJSON(body, est("| Files | 3–5 |"))),
		"no body":                    `{"comments": []}`, "null body": `{"body": null, "comments": null}`, "number body": `{"body": 5, "comments": []}`,
		"comments {}": `{"body": "x", "comments": {}}`, "comments {a: 1}": `{"body": "x", "comments": {"a": 1}}`,
		"comments a string": `{"body": "## Estimate\n| Active time | 1–2 h |\n", "comments": "x"}`,
		"comments 5":        `{"body": "x", "comments": 5}`, "comments true": `{"body": "x", "comments": true}`,
		"comment null": `{"body": "x", "comments": [null]}`, "comment 3": `{"body": "x", "comments": [3]}`,
		"comment 3.5": `{"body": "x", "comments": [3.5]}`, "comment string": `{"body": "x", "comments": ["a body"]}`,
		"comment array": `{"body": "x", "comments": [[1]]}`, "comment body null": `{"body": "b", "comments": [{"body": null}]}`,
		"comment true": `{"body": "x", "comments": [true]}`, "comment body 5": `{"body": "b", "comments": [{"body": 5}]}`,
		"comment {}": `{"body": "b", "comments": [{}]}`, "null": "null", "[1]": "[1]", "[]": "[]", `"abc"`: `"abc"`,
		`"a body"`: `"a body"`, "5": "5", "5.5": "5.5", "true": "true", "empty": "", "garbage": "not json", "whitespace": "  \n",
		"truncated": `{"body": "x"`, "duplicate keys": `{"body": "a", "body": "## Estimate\n| Active time | 1–2 h |\n", "comments": []}`,
		"trailing comma": `{"body": "x",}`, "a comment": `{"body": "x" /* c */}`, "NaN": `{"body": NaN}`,
		"a BOM": "\uFEFF" + string(ghJSON(body)), "CRLF": strings.ReplaceAll(string(ghJSON(body)), ",", ",\r\n"),
		"trailing text":    string(ghJSON("x")) + " extra",
		"escapes":          `{"body": "## Estimate\n\n| Active time | 1\u20132 h \ud83c\udf89 |\n", "comments": []}`,
		"a lone surrogate": `{"body": "## Estimate\n| Active time | 1 h \ud800 |\n", "comments": []}`,
		"deep":             strings.Repeat("[", 150) + strings.Repeat("]", 150),
		"deep comments":    `{"body": "x", "comments": ` + strings.Repeat("[", 101) + strings.Repeat("]", 101) + "}",
		"deep valued":      `{"body": "x", "comments": ` + strings.Repeat("[", 100) + "1" + strings.Repeat("]", 100) + "}",
		"invalid UTF-8":    strings.Replace(string(ghJSON(body)), "Active", "Ac\xfftive", 1),
		"a huge number":    `{"body": "x", "comments": [1e999]}`,
		"unicode body":     string(ghJSON(est("| Active time | 1–2 h ✓ |"))),
		"escaped key dup":  `{"body": "a", "\u0062ody": "b"}`,
	}
	for name, out := range gh {
		add(parityCase{name: "gh " + name, files: ntp, args: []string{"--issue", "47"}, ghOut: []byte(out)})
	}
	add(parityCase{name: "gh fails", files: ntp, args: []string{"--issue", "47"}, ghOut: ghJSON(body), ghExit: 1})
	add(parityCase{name: "gh repo", files: ntp, args: []string{"--issue", "47", "--repo", "acme/w"}, ghOut: ghJSON(body)})
	add(parityCase{name: "gh repo first", files: ntp, args: []string{"--repo", "acme/w", "--issue=0x2F"}, ghOut: ghJSON(body)})
	add(parityCase{name: "gh repo empty", files: ntp, args: []string{"--issue", "47", "--repo", ""}, ghOut: ghJSON(body)})
	add(parityCase{name: "gh issue 0", files: ntp, args: []string{"--issue", "0"}, ghOut: ghJSON(body)})
	add(parityCase{name: "gh issue -0", files: ntp, args: []string{"--issue", "-0"}, ghOut: ghJSON(body)})
	add(parityCase{name: "gh issue 010", files: notesFile(notesText(s(ago(5040)+" (#8)"), nil, "")), args: []string{"--issue", "010"}, ghOut: ghJSON(body)})
	add(parityCase{name: "gh and an estimate file", files: map[string][]byte{"implementation-notes.md": ntp["implementation-notes.md"],
		"p.md": []byte(est("| Active time | 9–9 h |"))}, args: []string{"--issue", "47", "--estimate", "p.md"}, ghOut: ghJSON(body)})
	add(parityCase{name: "gh skipped for the notes' table", args: []string{"--issue", "47"}, ghOut: []byte("x"),
		files: notesFile(notesText(s(ago(5040)+" (#47)"), s("| Active time | 2–4 h |"), ""))})
	add(parityCase{name: "gh asked for an unparsable notes table", args: []string{"--issue", "47"}, ghOut: ghJSON(body),
		files: notesFile(notesText(s(ago(5040)+" (#47)"), s("| Active time | a while |"), ""))})
	add(parityCase{name: "gh missing", files: ntp, args: []string{"--issue", "47"}, noGh: true})
	add(parityCase{name: "gh bignum issue", files: notesFile(notesText(s(ago(5040)+" (#99999999999999999999)"), nil, "")),
		args: []string{"--issue", "99999999999999999999"}, ghOut: ghJSON(body)})
	add(parityCase{name: "gh foreign stamp", files: notesFile(notesText(s(ago(5040)+" (#12)"), nil, "")),
		args: []string{"--issue", "47"}, ghOut: ghJSON(body)})

	// 6. Random cells, seeded.
	atoms := []string{"0", "1", "2", "45", "90", "1.5", ".5", "2.", " ", "\u00a0", "\u2009", "\u3000", "\t", "–", "—", "-", "‐", "−",
		"~", "to", "To", "h", "H", "hr", "hrs", "hour", "hours", "min", "mins", "minute", "minutes", "m", "é", "É", "_", "x", "+",
		"*", "`", "|", "（", "２", "٣", "𝒳", "ſ", "\u212A", "h\u0301", "\v", "e3", "..", ","}
	keys := []string{"Active time", "Active time", "Validation passes", "Review rounds"}
	for range 1500 {
		var cell strings.Builder
		for range 1 + rng.IntN(9) {
			cell.WriteString(atoms[rng.IntN(len(atoms))])
		}
		text := cell.String()
		if strings.Contains(text, "|") && rng.Float64() < 0.7 {
			text = strings.ReplaceAll(text, "|", "")
		}
		key := keys[rng.IntN(len(keys))]
		add(parityCase{name: "random " + key + " " + text,
			files: notesFile(notesText(s(ago(5040)), s("| "+key+" | "+text+" |\n| Active time | 1–2 h |"), "")),
			args:  []string{"--validator", strconv.Itoa(rng.IntN(5)), "--review", strconv.Itoa(rng.IntN(5))}})
	}
	return cases
}
