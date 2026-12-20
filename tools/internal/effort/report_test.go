package effort

import (
	"errors"

	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

func report(t *testing.T, e *env, in reportInput) *rubyish.Hash {
	t.Helper()
	data, err := e.report(in)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func render(t *testing.T, data *rubyish.Hash) string {
	t.Helper()
	section, err := Render(data)
	if err != nil {
		t.Fatal(err)
	}
	return section
}

func rubyJSON(v any) (string, error) { return rubyish.GenerateJSON(v) }

func hashOf(t *testing.T, text string) *rubyish.Hash {
	t.Helper()
	v, err := rubyish.ParseJSONHash([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return asHash(v)
}

func rowAt(second int64, assistant, waits bool) *Row {
	return &Row{Time: time.Unix(second, 0), Assistant: assistant, Waits: waits}
}

func rowsAt(seconds ...int64) []*Row {
	var rows []*Row
	for _, s := range seconds {
		rows = append(rows, rowAt(s, false, false))
	}
	return rows
}

func TestActiveTimeLeavesOutALongGap(t *testing.T) {
	if got := ActiveSeconds([][]*Row{rowsAt(0, 60, 120, 1320, 1380)}, nil); got != 180*time.Second {
		t.Errorf("active %v", got)
	}
}

// ScheduleWakeup, then its result, the wake-up prompt five minutes later and
// the next action: waiting until that action, however short.
func TestActiveTimeLeavesOutAWaitOnCI(t *testing.T) {
	rows := []*Row{rowAt(0, true, false), rowAt(30, false, false), rowAt(40, true, true), rowAt(41, false, false),
		rowAt(340, false, false), rowAt(350, true, false), rowAt(410, false, false)}
	if got := ActiveSeconds([][]*Row{rows}, nil); got != (30+10+60)*time.Second {
		t.Errorf("active %v", got)
	}
}

// One message, two parallel calls in two lines, only the first waits: the
// message waits. Same-millisecond lines keep their file order.
func TestAWaitHoldsForEveryLineOfItsMessage(t *testing.T) {
	waits := &Row{Time: time.Unix(40, 0), Assistant: true, Waits: true, UsageID: "m1"}
	sibling := &Row{Time: time.Unix(40, 0), Assistant: true, UsageID: "m1"}
	rows := []*Row{rowAt(0, true, false), waits, sibling, rowAt(41, false, false), rowAt(340, false, false),
		rowAt(350, true, false), rowAt(410, false, false)}
	if got := ActiveSeconds([][]*Row{rows}, nil); got != (40+60)*time.Second {
		t.Errorf("active %v", got)
	}
}

// The waiting call can stream in on a later line of its message than the
// first: the gap between the message's own lines waits too.
func TestAWaitOnALaterLineMakesTheWholeMessageWait(t *testing.T) {
	first := &Row{Time: time.Unix(40, 0), Assistant: true, UsageID: "m1"}
	later := &Row{Time: time.Unix(45, 0), Assistant: true, Waits: true, UsageID: "m1"}
	rows := []*Row{rowAt(0, true, false), first, later, rowAt(46, false, false), rowAt(345, false, false),
		rowAt(350, true, false), rowAt(410, false, false)}
	if got := ActiveSeconds([][]*Row{rows}, nil); got != (40+60)*time.Second {
		t.Errorf("active %v", got)
	}
}

// The main session waits on CI while a validator works: that time is work.
func TestActiveTimeCountsAnAgentWorkingThroughAWait(t *testing.T) {
	main := []*Row{rowAt(0, true, true), rowAt(1, false, false), rowAt(300, false, false), rowAt(310, true, false), rowAt(320, false, false)}
	agent := rowsAt(10, 70, 130, 190, 250)
	if got := ActiveSeconds([][]*Row{main, agent}, nil); got != (240+10)*time.Second {
		t.Errorf("active %v", got)
	}
	cut := time.Unix(130, 0)
	if got := ActiveSeconds([][]*Row{main, agent}, &cut); got != 120*time.Second {
		t.Errorf("before %v", got)
	}
}

func estimateOf(t *testing.T, markdown string) map[string]any {
	t.Helper()
	est, ok := ParseEstimate(markdown)
	if !ok {
		return nil
	}
	out := map[string]any{}
	h := estimateHash(est)
	for _, k := range h.Keys() {
		out[k] = h.Value(k)
	}
	return out
}

func rangeText(t *testing.T, r Range, unit string) string {
	t.Helper()
	text, err := RangeText([]any{r.Low, r.High}, unit)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestARangeInMinutesPrintsInRoundedHours(t *testing.T) {
	r1, _ := RangeOf("20–40 min", true)
	r2, _ := RangeOf("45 min–1.5 h", true)
	for got, want := range map[string]string{rangeText(t, r1, " h"): "0.33–0.67 h", rangeText(t, r2, " h"): "0.75–1.5 h",
		rangeText(t, Range{2, 4}, " h"): "2–4 h"} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestDeviation(t *testing.T) {
	for _, c := range []struct {
		rng, actual any
		want        string
	}{
		{[]any{2.0, 4.0}, 3.1, "within"}, {[]any{2.0, 4.0}, 4.6, "+15 %"}, {[]any{1.0, 2.0}, int64(11), "×5.5"},
		{[]any{2.0, 4.0}, 1.0, "−50 %"}, {nil, int64(3), "—"},
	} {
		if got, err := Deviation(c.rng, c.actual); err != nil || got != c.want {
			t.Errorf("deviation(%v, %v) = %q %v", c.rng, c.actual, got, err)
		}
	}
	if got, _ := SizeDeviation("S", "L"); got != "+2 sizes" {
		t.Errorf("S→L %q", got)
	}
	if got, _ := SizeDeviation("M", "M"); got != "within" {
		t.Errorf("M→M %q", got)
	}
	if SizeFor(4.6) != "L" || SizeFor(0.2) != "XS" {
		t.Error("size_for")
	}
}

func TestVerdict(t *testing.T) {
	for text, want := range map[string]string{"**PASS WITH NOTES**\n\nRisks": "PASS WITH NOTES", "PASS — checked the specs": "PASS"} {
		if got := verdict(&text); got != want {
			t.Errorf("verdict(%q) = %q", text, got)
		}
	}
	if verdict(nil) != "no verdict" {
		t.Error("nil")
	}
}

// /flow:lfg copies its problem log under the deviations as "Harness problems".
func TestCountsHarnessProblemsInTheBody(t *testing.T) {
	count := func(body any) any {
		if n := problemCount(body); n != nil {
			return *n
		}
		return nil
	}
	body := "## Deviations & judgment calls\n- a choice\n\n### Harness problems\n" +
		"- rate-limit: the validator hit its limit — waited for the reset\n" +
		"- hook-denied: a push gate failed outside the repository — retried later\n\n<!-- bot -->\n"
	stray := "### Harness problems\n- wait: CI queue — waited\n- Validator pass 1: fixed both blockers\n\n---\n- wait: a bot's bullet\n"
	for _, c := range []struct {
		body any
		want any
	}{
		{body, 2}, {stray, 1}, {"### Harness problems\n\nNone.\n", 0},
		{"## Deviations & judgment calls\n- a choice\n\n### Harness problems\n", 0},
		{"## Deviations & judgment calls\n- a choice\n", nil}, {nil, nil},
	} {
		if got := count(c.body); got != c.want {
			t.Errorf("problem_count(%q) = %v, want %v", c.body, got, c.want)
		}
	}
}

func TestTheFooterNamesTheProblemCount(t *testing.T) {
	pr := hashOf(t, `{"number":1,"createdAt":"`+ts(3)+`","body":"### Harness problems\n- wait: CI queue — waited\n"}`)
	data := report(t, newEnv(sysfake.New()), reportInput{branch: testBranch, pr: pr})
	act := asHash(data.Value("actual"))
	if act.Value("problems") != int64(1) {
		t.Errorf("problems %v", act.Value("problems"))
	}
	if !strings.Contains(footer(data), "1 harness problem") {
		t.Errorf("footer %q", footer(data))
	}
	act.Set("problems", int64(*problemCount("### Harness problems\nNone.\n")))
	if !strings.Contains(footer(data), "0 harness problems") {
		t.Errorf("footer %q", footer(data))
	}
	act.Set("problems", nil) // Ruby deletes the key: a missing key reads nil
	if strings.Contains(footer(data), "harness problem") {
		t.Errorf("footer %q", footer(data))
	}
}

// Replaces test_reads_utf8_whatever_the_default_encoding (Go has no default
// encoding): a transcript and an estimate file with an invalid UTF-8 byte,
// "–" and "—" still read.
func TestReadsUTF8WithInvalidBytes(t *testing.T) {
	tr := newTree(t)
	row := user(1, "fix the thing — now")
	row["cwd"] = "/work/acme–2"
	path := tr.write(worktreeDir, "u1.jsonl", []obj{row}, nil)
	raw, _ := os.ReadFile(path)
	os.WriteFile(path, append([]byte("\xff\xfe not json\n"), raw...), 0o644)
	plan := filepath.Join(t.TempDir(), "plan.md")
	os.WriteFile(plan, []byte("## Estimate\n\n| | Estimate |\n|---|---|\n| Active time | 2–4 h\xff |\n"), 0o644)
	est, _, err := tr.env.estimateFor(&plan, nil, nil, nil)
	if err != nil || !reflect.DeepEqual(est.Value("active_hours"), []any{2.0, 4.0}) {
		t.Errorf("estimate %v %v", est, err)
	}
	tx, err := tr.env.transcript(path, testBranch)
	if err != nil || len(tx.Rows) != 1 {
		t.Errorf("rows %v %v", tx, err)
	}
	if cwd, ok := tr.env.recordedCwd(path); !ok || cwd != "/work/acme–2" {
		t.Errorf("cwd %q %v", cwd, ok)
	}
}

func TestMode(t *testing.T) {
	for text, want := range map[string]string{
		"**BLOCK**\nMode: full\n\nBlockers": "full", "**PASS**\n\n**Mode:** delta since abc1234\n": "delta",
		"**PASS**\n**Mode**: delta since abc1234\n": "delta", "PASS — an answer from before modes": "full",
	} {
		if got := mode(&text); got != want {
			t.Errorf("mode(%q) = %q", text, got)
		}
	}
	if mode(nil) != "full" {
		t.Error("nil")
	}
}

// A data comment written before modes existed still renders.
func TestRendersADataCommentWithoutModes(t *testing.T) {
	data := report(t, newEnv(sysfake.New()), reportInput{branch: testBranch})
	act := asHash(data.Value("actual"))
	act.Set("validation_passes", int64(2))
	verdicts := rubyish.NewHash()
	verdicts.Set("PASS", int64(2))
	act.Set("verdicts", verdicts)
	act.Set("validation_modes", nil)
	if section := render(t, data); !strings.Contains(section, "| Validation passes | — | 2 (2 PASS) |") {
		t.Errorf("section:\n%s", section)
	}
}

func section(text string) string { return StartMark + "\n" + text + "\n" + EndMark }

func TestInsertsTheSectionBeforeTheDeviations(t *testing.T) {
	body := "## Summary\n\nx\n\n## Deviations & judgment calls\n\nNone.\n\nhttps://claude.ai/code/session_1\n"
	want := "## Summary\n\nx\n\n## Effort & cost\n\n" + section("new") + "\n\n## Deviations"
	if out := Splice(body, section("new")); !strings.Contains(out, want) {
		t.Errorf("out %q", out)
	}
}

func TestReplacesOnlyBetweenTheMarkers(t *testing.T) {
	body := "## Effort & cost\n\n" + section("old") + "\n\n**Where it went:** prose.\n\n" +
		"<!-- This is an auto-generated description by cubic. -->\nbot\n"
	out := Splice(body, section("new"))
	if !strings.Contains(out, section("new")+"\n\n**Where it went:** prose.") || strings.Contains(out, "old") ||
		!strings.Contains(out, "auto-generated description by cubic. -->\nbot") {
		t.Errorf("out %q", out)
	}
	if again := Splice(out, section("new")); again != out {
		t.Errorf("not idempotent: %q", again)
	}
}

// A hand-edit that lost the end marker: the section is replaced up to the
// next one, not written twice.
func TestReplacesASectionWhoseEndMarkerWasLost(t *testing.T) {
	body := "## Effort & cost\n\n" + StartMark + "\nold numbers\n\n## Deviations & judgment calls\n\nNone.\n"
	out := Splice(body, section("new"))
	if strings.Count(out, StartMark) != 1 || !strings.Contains(out, section("new")+"\n\n## Deviations & judgment calls\n\nNone.") ||
		strings.Contains(out, "old numbers") {
		t.Errorf("out %q", out)
	}
}

func TestInsertsBeforeTheSessionLinkOrABotBlockOtherwise(t *testing.T) {
	s := section("new")
	if out := Splice("x\n\nhttps://claude.ai/code/session_1\n", s); out != "x\n\n## Effort & cost\n\n"+s+"\n\nhttps://claude.ai/code/session_1\n" {
		t.Errorf("session link: %q", out)
	}
	bot := "<!-- This is an auto-generated description by cubic. -->\n"
	if out := Splice("x\n\n"+bot, s); out != "x\n\n## Effort & cost\n\n"+s+"\n\n"+bot {
		t.Errorf("bot: %q", out)
	}
	if out := Splice("x\n", s); out != "x\n\n## Effort & cost\n\n"+s+"\n" {
		t.Errorf("end: %q", out)
	}
}

// /flow:effort passes its arguments as typed: "570 --write", "#570", "PR570".
func TestABarePRNumberIsThePR(t *testing.T) {
	e := newEnv(sysfake.New())
	for _, args := range [][]string{{"570", "--write"}, {"#570"}, {"--pr", "#570"}, {"PR570"}} {
		opts, err := e.options(args)
		if err != nil || opts.PR == nil || opts.PR.Cmp(big.NewInt(570)) != 0 {
			t.Errorf("%q: %v %v", args, opts.PR, err)
		}
	}
	var parseErr *rubyish.Error
	if _, err := e.options([]string{"570", "571"}); !errors.As(err, &parseErr) || parseErr.Msg != "invalid argument: 570 571" {
		t.Errorf("two PRs: %v", err)
	}
}

// A time the port refuses is an invalid argument, as the issue decided.
func TestARefusedTimeIsAnInvalidArgument(t *testing.T) {
	e := newEnv(sysfake.New())
	for args, want := range map[string][]string{
		"invalid argument: --since 10:00": {"--since", "10:00"}, "invalid argument: --until=Oct 18": {"--until=Oct 18"},
	} {
		var parseErr *rubyish.Error
		if _, err := e.options(want); !errors.As(err, &parseErr) || parseErr.Msg != args {
			t.Errorf("%q: %v, want %q", want, err, args)
		}
	}
}

func TestTheDataCommentCannotCloseEarly(t *testing.T) {
	data := rubyish.NewHash()
	data.Set("branch", "a-->b")
	comment, err := dataComment(data)
	if err != nil || strings.Count(comment, "-->") != 1 {
		t.Fatalf("comment %q %v", comment, err)
	}
	back, err := readData(comment)
	if err != nil || back.Len() != 1 || back.Value("branch") != "a-->b" {
		t.Errorf("read back %v %v", back, err)
	}
}

// A transcript line over 1 MB (a long tool result) is one row, read whole.
func TestReadsATranscriptLineOverAMegabyte(t *testing.T) {
	tr := newTree(t)
	long := strings.Repeat("x", 1_200_000)
	path := tr.write(worktreeDir, "big.jsonl", []obj{
		assistant(1, "msg_big", tok{input: 1, output: 1}, ro{content: textBlock(long + " " + testBranch)}),
		assistant(2, "msg_after", tok{input: 1, output: 1}, ro{}),
	}, nil)
	tx, err := tr.env.transcript(path, testBranch)
	if err != nil || len(tx.Rows) != 2 || !tx.Rows[0].Mentions {
		t.Fatalf("rows %v %v", tx, err)
	}
	if text := tx.Rows[0].Text; text == nil || len([]rune(*text)) != 400 {
		t.Errorf("text is the first 400 characters: %v", text)
	}
}
