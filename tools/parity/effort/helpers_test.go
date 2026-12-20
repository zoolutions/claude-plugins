//go:build parity

package effort

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// helperCase is one call of a pure helper, as effort_driver.rb reads it.
type helperCase struct {
	Fn   string `json:"fn"`
	Args []any  `json:"args"`
}

func hc(fn string, args ...any) helperCase { return helperCase{fn, args} }

// F is a Float argument: written as Ruby's Float#to_s, so JSON.parse reads
// a Float (2.0, not the Integer 2).
type F float64

func (f F) MarshalJSON() ([]byte, error) { return []byte(rubyish.FloatToS(float64(f))), nil }

// helperCases are the generated inputs: a fixed seed, so -update rewrites
// the same file.
func helperCases() []helperCase {
	r := rand.New(rand.NewPCG(72, 2026))
	pick := func(list []string) string { return list[r.IntN(len(list))] }
	var cases []helperCase

	// range_of over a grid of numbers, units, dashes and spaces.
	numbers := []string{"0", "1", "2", "4", "6", "10", "45", "90", "1.5", "0.5", "2.75", "30", "~2", "**3**", "`5`", "1e3", ".5", "99999999999999999999"}
	units := []string{"", " h", "h", " hrs", " hours", " hour", " min", "min", " mins", " minutes", "\u00a0h", "\u202fmin", " MIN",
		" Hr", " minute", "+ min", " (min)", " minimum", " hé", " h²", " hourſ", " minſ"}
	dashes := []string{"–", "—", "-", " to ", " – ", "–~", " TO ", "--", " -"}
	for range 400 {
		text := pick(numbers) + pick(units)
		if r.IntN(3) > 0 {
			text += pick(dashes) + pick(numbers) + pick(units)
		}
		if r.IntN(6) == 0 {
			text += pick([]string{" (1 h if slow)", " handlers", " (min 2)", " about", "~"})
		}
		cases = append(cases, hc("range_of", text, r.IntN(2) == 0))
	}

	// deviation, range_text, hours_text, tokens_text, size_deviation.
	floats := []float64{0, 0.004, 0.005, 0.015, 0.125, 0.285, 0.3333333333333333, 0.5, 0.6666666666666666, 0.75, 1, 1.005,
		1.255, 1.5, 2, 2.675, 3.1, 4, 4.6, 6, 10, 11, 100, 1e15, 1e16, 1e20, 0.00001, 0.0001, -2.675}
	rnd := func() float64 {
		if r.IntN(3) == 0 {
			return floats[r.IntN(len(floats))]
		}
		return math.Round(r.Float64()*r.Float64()*2000) / float64([]int{1, 10, 100, 1000, 60, 3}[r.IntN(6)])
	}
	for range 300 {
		low, high := rnd(), rnd()
		if low > high {
			low, high = high, low
		}
		var actual any = F(rnd())
		if v := rnd(); r.IntN(3) == 0 && math.Abs(v) < 1e15 {
			actual = int64(v) // in range: Go's conversion past int64 differs by GOARCH
		}
		cases = append(cases, hc("deviation", []any{F(low), F(high)}, actual),
			hc("range_text", []any{F(low), F(high)}, pick([]string{"", " h"})),
			hc("hours_text", F(math.Abs(rnd()))), hc("round2", F(rnd())), hc("float_to_s", F(rnd())), hc("json_float", F(rnd())))
	}
	for _, f := range floats {
		cases = append(cases, hc("round2", F(f)), hc("float_to_s", F(f)), hc("json_float", F(f)))
		if f >= 0 {
			cases = append(cases, hc("hours_text", F(f)))
		}
	}
	for range 200 {
		x := math.Float64frombits(r.Uint64())
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			cases = append(cases, hc("json_float", F(x)), hc("float_to_s", F(x)), hc("round2", F(x)))
		}
	}
	cases = append(cases, hc("deviation", []any{2, 4}, 5), hc("deviation", []any{F(0), F(0)}, 1), hc("deviation", []any{F(1), F(1)}, 0),
		hc("deviation", []any{F(2), F(4)}, F(4)), hc("range_text", []any{6, 10}, ""), hc("range_text", []any{F(1e20), F(1e20)}, " h"),
		hc("range_text", []any{F(0.004), F(0.006)}, ""), hc("range_text", []any{F(2), F(2)}, " h"),
		hc("deviation", []any{F(0.5), F(30)}, int64(math.MaxInt64)), hc("deviation", []any{F(0.5), F(30)}, int64(1e15)),
		// Ruby compares an Integer with a Float, or two Integers, exactly: past 2**53 float64 cannot.
		hc("deviation", []any{F(1 << 53), F(1 << 53)}, int64(1<<53+1)), hc("deviation", []any{int64(1 << 53), int64(1 << 53)}, int64(1<<53+1)),
		hc("deviation", []any{int64(1<<53 + 1), int64(1<<53 + 1)}, F(1<<53)), hc("deviation", []any{int64(1<<53 + 1), int64(1<<53 + 3)}, int64(1<<53)))
	for _, n := range []int64{0, 1, 999, 1000, 1499, 1500, 2500, 999_499, 999_500, 999_999, 1_000_000, 1_049_999, 1_050_000, 12_345_678, 9_999_999_999} {
		cases = append(cases, hc("tokens_text", n))
	}
	sizes := []string{"XS", "S", "M", "L", "XL"}
	for _, a := range sizes {
		for _, b := range sizes {
			cases = append(cases, hc("size_deviation", a, b))
		}
	}

	// mentions? around every kind of neighbour.
	branches := []string{"fix", "feat/x", "issue-42-fix", "a.b", "x_y", "über", "fix-é", "v1"}
	neighbours := []string{"", " ", "é", "_", ".", "-", "/", "a", "Z", "0", "\\n", "\\t", "\\r", "\\\\n", "\"", "\n", ":", "\u2028", "ß"}
	for range 400 {
		b := pick(branches)
		text := pick(neighbours) + b + pick(neighbours)
		if r.IntN(3) == 0 {
			text = pick(neighbours) + b + "-2 " + text
		}
		if r.IntN(4) == 0 {
			text = "prefix" + b + pick(neighbours) + " " + text
		}
		cases = append(cases, hc("mentions", text, b))
	}

	// WAIT_COMMAND and COMMIT_COMMAND.
	loops := []string{"for i in 1 2 3", "until gh pr view 7", "while true", "for f in a b", "bash -c 'for x in y", "until ruby load.rb"}
	seps := []string{"; ", "\n", ";\n", " ;"}
	sleeps := []string{"sleep 60", "sleep 5", "sleep 10", "sleep 9", "sleep 60s", "sleep 5m", "sleep 1h", "sleep 99s", "sleep 10x",
		"sleep  30", "sleep\t30", "sleep 3d", "sleep é60", "sleepy 60", "xsleep 60", "sleep ٦٠"}
	bodies := []string{"gh pr view 7 && break", "ruby $f.rb", "echo 'done'", "echo done", "echo undone", "x=done1", "doneé", "édone",
		"echo \"a done b\"", ""}
	ends := []string{"; done", "\ndone", "; done\nsleep 30", "", "; donee", "; done_"}
	for range 400 {
		cmd := pick(loops) + pick(seps) + pick([]string{"do", "do ", "doé", "do_", "\tdo"}) + " " + pick(bodies) + pick(seps) + pick(sleeps) + pick(ends)
		if r.IntN(4) == 0 {
			cmd = pick(bodies) + pick(seps) + cmd
		}
		cases = append(cases, hc("waits", cmd))
	}
	// Several loops, separators and sleeps in one command (the port matches
	// the loop half of WAIT_COMMAND by hand).
	for _, cmd := range []string{
		"for a in 1; do echo; done; for b in 2; do sleep 60; done", "for a in 1; do echo; done; until y; do sleep 60; done",
		"until x; do :; done\nwhile y; do sleep 10; done", "for i in 1; do x; do sleep 60; done", "for i; do :; done; do sleep 60",
		"sleep 60; for i in 1; do echo; done", "for i in 1; do sleep 5; sleep 60; done", "for i in 1; do for j in 2; do sleep 60; done; done",
		"for i in 1\n; do sleep 60; done", "for i in 1\ndo sleep 60; done", "for i in 1\n\ndo sleep 60; done", "while true\necho; do sleep 60; done",
		"for i in 1; echo\ndo sleep 60", "for; do sleep 60", "until;do sleep 99", "for i in 1;do done; sleep 60", "for x;do donex sleep 60",
		"for x;do _done sleep 60", "for x;do done_ sleep 60", "for x;do sleep 60done", "for x; do sleep 600 & wait; done",
		"while :; do while :; do sleep 1; done; sleep 30; done", "for x; do sleepy 60; sleep 60; done", "for x; do # done\nsleep 60; done",
		`for x; do echo "done"; sleep 60; done`, "for x; do echo 'not done yet'; sleep 60; done",
	} {
		cases = append(cases, hc("waits", cmd))
	}
	for _, cmd := range []string{"gh pr checks 12 --watch", "gh pr checks --watch", "ghé pr checks 1 --watch", "gh  run  watch 9",
		"gh run watcher", "gh run watch_", "xgh run watch", "gh pr checks12 --watch", "gh pr checks 1 --watch-é", "gh\vrun watch",
		"gh\u00a0run watch", "éfor i in 1; do sleep 60; done", "for i in 1; do sleep 60; doneé", "forx i; do sleep 60; done",
		"git commit -m x", "git -C /a b commit", "git -C /a commit", "git  commit", "gitcommit", "git commits", "git commité",
		"égit commit", "git -C é/x commit", "git -C\t/x\tcommit --amend", "git push", "git\u00a0commit", "git -c x commit"} {
		cases = append(cases, hc("waits", cmd), hc("commits", cmd))
	}
	for range 150 {
		cmd := pick([]string{"git", "git ", "égit", "xgit", "git\v"}) + pick([]string{" ", "  ", "\t", "\n"}) +
			pick([]string{"", "-C /tmp/w ", "-C é ", "-C  ", "-C\t/x\t", "-c a "}) + pick([]string{"commit", "commit -m x", "commité", "commit_", "push"})
		cases = append(cases, hc("commits", cmd))
	}

	// verdict, mode, problem_count, splice, origin_key, slug, estimates.
	for _, text := range []string{"**PASS WITH NOTES**\n\nRisks", "PASS — checked", "PASSED", "éPASS", "PASSé", "BLOCK", "block", "_BLOCK_",
		"x PASS WITH  NOTES", "PASS WITH NOTES", strings.Repeat("x", 398) + "PASS", strings.Repeat("é", 396) + " PASS", "no verdict here"} {
		cases = append(cases, hc("verdict", text))
	}
	for _, text := range []string{"**BLOCK**\nMode: full", "**PASS**\n\n**Mode:** delta since abc", "**Mode**: DELTA", "- Mode: delta",
		"  Mode : full", "Mode: deltaé", "Mode: delta_x", "x Mode: delta", "Mode:\tfull", "Moode: delta", "MODE: Delta",
		strings.Repeat("y", 395) + "\nMode: delta", "**PASS**\n`Mode`: `delta`"} {
		cases = append(cases, hc("mode", text))
	}
	for _, body := range []string{"### Harness problems\n- wait: x\n- rate-limit: y\n", "## Harness problems\n* `credential`: z\n",
		"### HARNESS PROBLEMS\n- tool-failed: a\n# next\n- wait: b\n", "### Harneß problems\n- wait: x\n", "### Harness problems \n\nNone.\n",
		"###Harness problems\n- wait: x\n", "#### Harness problems\n- wait: x\n", "### Harness problems\n  - hook-denied: x\n<!-- c -->\n- wait: y\n",
		"### Harness problems\n- waits: x\n- wait : x\n-wait: x\n- `wait: x\n", "text\n### Harness problems\n---\n- wait: x\n", "no section"} {
		cases = append(cases, hc("problem_count", body))
	}
	section := "<!-- flow:effort:start -->\nnew\n<!-- flow:effort:end -->"
	for _, body := range []string{"", "x", "x\n\n\n", "## Summary\n\n## Deviations & judgment calls\n\nNone.\n",
		"x\nhttps://claude.ai/code/session_1\n## Deviations & judgment calls\n", "a\n<!-- This is an auto-generated x -->\n",
		"## Effort & cost\n\n<!-- flow:effort:start -->\nold\n<!-- flow:effort:end -->\n\ntail\n",
		"<!-- flow:effort:start -->\nold\n## Next\n", "<!-- flow:effort:start -->\nold\nhttps://claude.ai/code/session_2\n## Next\n",
		"<!-- flow:effort:start -->\nold", "pre <!-- flow:effort:start -->a<!-- flow:effort:end --> mid <!-- flow:effort:start -->b<!-- flow:effort:end -->",
		"x  \t\n", "## Deviations & judgment calls later\n## Deviations & judgment calls\n"} {
		cases = append(cases, hc("splice", body, section))
	}
	for _, url := range []string{"git@github.com:acme/app.git", "https://github.com/acme/app", "ssh://git@github.com/acme/app.git",
		"https://github.com/acme/app.git/", "ssh://git@host:2222/a/b.git", "HTTPS://GitHub.com/A/B", "git+ssh://u@h/a/b", "  x:y  ",
		"file:///srv/repo.git", "/srv/repo", "host:1/a", "", "a@b@c:d", "https://u:p@h/a//"} {
		cases = append(cases, hc("origin_key", url))
	}
	for _, p := range []string{"/work/acme", "/Users/é/x y", "C:\\x", "/a.b_c-d", ""} {
		cases = append(cases, hc("slug", p))
	}
	for _, md := range []string{"## Estimate\n| Size | XL |\n| Size | S |\n| Files | 4–2 |\n| Files | 1–2 |\n",
		"## Estimate\n| Files | 8–5 |\n| Size | M |\n| Files | 3 |\n", "## estimate \n| active TIME | 2 h |\n", "## Estimates\n| Size | M |\n",
		"## Estimate\n| Size | XXL |\n", "## Estimate\n|Size|M|\n|Review rounds||\n| Validation passes | 2 |", "nothing"} {
		cases = append(cases, hc("parse_estimate", md))
	}
	for _, text := range []string{`<!-- flow:effort {"a":1,"b":[2.0,3],"c":{"z":1,"a":2}} -->`, `<!-- flow:effort {"a":1} --> <!-- flow:effort {"b":2} -->`,
		`<!-- flow:effort {bad} -->`, `<!-- flow:effort {"a":"\u003e"} -->`, `<!-- flow:effort {"a":{"b":1}} -->`, "none"} {
		cases = append(cases, hc("read_data", text))
	}

	// active_seconds over random rows, waits and messages.
	for range 150 {
		var lists []any
		for range 1 + r.IntN(3) {
			rows := []any{}
			ms := int64(1_792_310_400_000) + r.Int64N(100_000)
			for range r.IntN(12) {
				ms += r.Int64N(700_000) - 5_000
				var id any
				if r.IntN(2) == 0 {
					id = fmt.Sprintf("m%d", r.IntN(4))
				}
				rows = append(rows, []any{ms, r.IntN(2) == 0, r.IntN(5) == 0, id})
			}
			lists = append(lists, rows)
		}
		var before any
		if r.IntN(2) == 0 {
			before = int64(1_792_310_400_000) + r.Int64N(3_000_000)
		}
		cases = append(cases, hc("active_seconds", lists, before))
	}

	// Time.parse on the --since forms the port reads (and some it refuses).
	for _, s := range []string{"2026-10-18", "2026-10-18T10:00:00Z", "2026-10-18T10:00Z", "2026-10-18T10:00", "2026-10-18 10:00",
		"2026-10-18 10:00:05", "2026-10-18T10:00:00.123456789Z", "2026-10-18T10:00:00+02:00", "2026-10-18T10:00:00+0200",
		"2026-10-18T10:00:00+02", "2026-10-18T10:00:00-05", "2026-02-30T10:00:00Z", "2026-02-31", "2026-02-32", "2026-13-01",
		"2026-10-18T24:00:00Z", "2026-10-18T23:59:60Z", "2026-10-18t10:00:00z", " 2026-10-18T10:00:00Z ", "2026-10-18T10:00:00+14:00",
		"2026-10-18T10:00:00.5+01:30", "2026-10-18 10:00:05Z", "2026-03-29T02:30:00", "0000-01-01T00:00:00Z", "2026-10-18T25:00:00Z",
		"2026-10-18T10:60:00Z", "2026-00-10", "2026-10-00"} {
		cases = append(cases, hc("time_parse", s))
	}
	return cases
}

// TestHelperGoldens runs the generated cases through effort_driver.rb and,
// with -update, writes them with Ruby's answers as helpers.jsonl.
func TestHelperGoldens(t *testing.T) {
	ruby, _ := checkRuby(t)
	var in bytes.Buffer
	cases := helperCases()
	for _, c := range cases {
		b, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		in.Write(b)
		in.WriteByte('\n')
	}
	cmd := exec.Command(ruby, filepath.Join(repoRoot, "tools/parity/effort_driver.rb"))
	cmd.Stdin = &in
	cmd.Env = append(os.Environ(), "TZ=UTC", "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("driver: %v\n%s", err, errOut.String())
	}
	if n := strings.Count(out.String(), "\n"); n != len(cases) {
		t.Fatalf("driver answered %d of %d cases", n, len(cases))
	}
	fmt.Printf("helper cases: %d\n", len(cases))
	if len(cases) < 1000 {
		t.Errorf("only %d helper cases", len(cases))
	}
	if *update {
		if err := os.WriteFile(filepath.Join(goldenDir, "helpers.jsonl"), out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	old, err := os.ReadFile(filepath.Join(goldenDir, "helpers.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	want, got := strings.Split(string(old), "\n"), strings.Split(out.String(), "\n")
	shown := 0
	for i := 0; i < len(want) || i < len(got); i++ {
		var w, g string
		if i < len(want) {
			w = want[i]
		}
		if i < len(got) {
			g = got[i]
		}
		if w != g && shown < 20 {
			shown++
			t.Errorf("helpers.jsonl line %d:\n golden %s\n   ruby %s", i+1, w, g)
		}
	}
	if shown > 0 {
		t.Errorf("helpers.jsonl is not this Ruby's answer to today's cases: rerun with -update")
	}
}
