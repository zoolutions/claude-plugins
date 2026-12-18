package machine

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
)

type cliResult struct {
	out, err string
	code     int
	sent     [][2]any
	calls    [][]string
}

type cliOpts struct {
	clean    bool
	platform string
	config   string
}

var cleanRe = regexp.MustCompile(`\A(101|102|105|200|203|204|300|400|402|403) `)

func cliCtx(t *testing.T, o cliOpts, out, errw *bytes.Buffer, signals Signals, r *recorder) *Context {
	text := fxPS
	if o.clean {
		var keep []string
		for _, l := range strings.SplitAfter(fxPS, "\n") {
			if !cleanRe.MatchString(l) {
				keep = append(keep, l)
			}
		}
		text = strings.Join(keep, "")
	}
	platform := o.platform
	if platform == "" {
		platform = "macos"
	}
	dir := t.TempDir()
	if o.config != "" {
		writeConfig(t, dir, o.config)
	}
	clock := 0.0
	return &Context{
		Table: fakeTable{rows: parsePS(text), cwds: fxCwds}, UID: fxUID, SelfPID: fxSelf, Platform: platform,
		Signals: signals, Runner: r.run, StateDir: dir, ConfigDir: dir, LogDir: dir, Now: fxNow, Out: out, Err: errw,
		Load: func() (float64, error) { return 28.4, nil }, Cores: 12, DirExists: notGone,
		Clock: func() float64 { return clock }, Sleep: func(s float64) { clock += s }, TmpRoots: fxTmpRoots,
	}
}

func cli(t *testing.T, o cliOpts, args ...string) cliResult {
	t.Helper()
	var out, errw bytes.Buffer
	signals := newFakeSignals()
	r := &recorder{}
	code := Main(args, cliCtx(t, o, &out, &errw, signals, r))
	return cliResult{out.String(), errw.String(), code, signals.sent, r.calls}
}

func Test_report_prints_one_line_per_finding(t *testing.T) {
	res := cli(t, cliOpts{}, "report")
	assertEqual(t, 0, res.code)
	lines := linesOf(res.out)
	assertEqual(t, 7, len(lines))
	if !regexp.MustCompile(`\Aorphan\s+101\s+5d\s+` + regexp.QuoteMeta(scratch) + `\s+ruby busy_loop\.rb$`).MatchString(strings.TrimSuffix(lines[0], "\n")) {
		t.Errorf("first line %q", lines[0])
	}
	assertEqual(t, "orphan              101   5d  "+scratch+"  ruby busy_loop.rb\n", lines[0])
}

func Test_report_json(t *testing.T) {
	res := cli(t, cliOpts{}, "report", "--json", "--older-than", "0")
	var data []map[string]any
	if err := json.Unmarshal([]byte(res.out), &data); err != nil {
		t.Fatal(err)
	}
	for _, f := range data {
		if f["pid"] == float64(102) {
			assertEqual(t, map[string]any{"class": "orphan", "auto": true, "age_seconds": float64(1800), "cwd": scratch},
				map[string]any{"class": f["class"], "auto": f["auto"], "age_seconds": f["age_seconds"], "cwd": f["cwd"]})
			return
		}
	}
	t.Error("102 missing")
}

func Test_report_json_is_ruby_pretty_generate(t *testing.T) {
	res := cli(t, cliOpts{}, "report", "--json")
	if !strings.HasPrefix(res.out, "[\n  {\n    \"class\": \"orphan\",\n    \"auto\": true,\n    \"pid\": 101,\n    \"ppid\": 1,\n    \"age_seconds\": 432000,\n    \"cwd\": \""+scratch+"\",\n    \"command\": \"ruby busy_loop.rb\"\n  },\n  {\n") {
		t.Errorf("out %q", res.out)
	}
	if !strings.Contains(res.out, "\"cwd\": null,") || !strings.HasSuffix(res.out, "  }\n]\n") {
		t.Errorf("out %q", res.out)
	}
	assertEqual(t, "[]\n", cli(t, cliOpts{clean: true}, "report", "--json").out)
}

func Test_report_on_a_clean_machine(t *testing.T) {
	assertEqual(t, "nothing to reap\n", cli(t, cliOpts{clean: true}, "report").out)
}

func Test_reap_auto_dry_run_names_the_auto_classes_only(t *testing.T) {
	res := cli(t, cliOpts{}, "reap", "--auto", "--dry-run")
	assertEqual(t, 0, res.code)
	assertEqual(t, 0, len(res.sent))
	var pids []string
	for _, l := range linesOf(res.out) {
		pids = append(pids, strings.Fields(l)[3])
	}
	assertEqual(t, []string{"101", "105", "200", "204"}, pids)
}

func Test_reap_kill_takes_class_names(t *testing.T) {
	assertEqual(t, [][2]any{{"TERM", -400}, {"TERM", -402}}, cli(t, cliOpts{}, "reap", "--kill", "idle-session", "headless-claude").sent)
	assertEqual(t, [][2]any{{"TERM", -400}, {"TERM", -402}}, cli(t, cliOpts{}, "reap", "--kill=idle-session,headless-claude").sent)
	assertEqual(t, [][2]any{{"TERM", -400}, {"TERM", -402}}, cli(t, cliOpts{}, "reap", "idle-session", "--kill", "headless-claude").sent)
}

func Test_reap_refuses_an_unknown_class_and_a_missing_mode(t *testing.T) {
	res := cli(t, cliOpts{}, "reap", "--kill", "everything")
	assertEqual(t, 2, res.code)
	assertEqual(t, 0, len(res.sent))
	assertEqual(t, 2, cli(t, cliOpts{}, "reap").code)
	res = cli(t, cliOpts{}, "reap", "--auto", "--kill", "orphan")
	assertEqual(t, 2, res.code)
	assertEqual(t, 0, len(res.sent))
	assertEqual(t, 2, cli(t, cliOpts{}, "reap", "--kill", ",").code)
	res = cli(t, cliOpts{}, "reap", "--kill", ",bogus")
	assertEqual(t, 2, res.code)
	if !strings.HasPrefix(res.err, "machine: unknown class: , bogus (classes: ") {
		t.Errorf("err %q", res.err)
	}
}

// An empty element of a --kill list is nil in Ruby's Array acceptor: it
// names no class and is not an unknown one.
func Test_an_empty_element_of_a_kill_list_is_skipped(t *testing.T) {
	for _, list := range []string{",idle-session", "idle-session,,headless-claude"} {
		res := cli(t, cliOpts{}, "reap", "--kill", list, "--dry-run")
		assertEqual(t, 0, res.code)
		assertEqual(t, "", res.err)
		if !strings.Contains(res.out, "would kill idle-session") {
			t.Errorf("%s: out %q", list, res.out)
		}
	}
}

// What is left after the four auto targets are killed: the fixture table is
// static, so the killed pids are left out by pid rather than gone from ps.
const left = "load 28/12 · 3 to review · /machine:reap"

func Test_reap_notify_sends_the_kill_count_and_what_is_left_once(t *testing.T) {
	res := cli(t, cliOpts{}, "reap", "--auto", "--notify")
	assertEqual(t, 0, res.code)
	assertEqual(t, 4, countPrefix(res.out, "killed "))
	assertEqual(t, [][]string{{"osascript", "-e", `display notification "killed 4 · ` + left + `" with title "machine:reap"`}}, res.calls)
}

func Test_reap_notify_on_linux_uses_notify_send(t *testing.T) {
	assertEqual(t, [][]string{{"notify-send", "machine:reap", "killed 4 · " + left}}, cli(t, cliOpts{platform: "linux"}, "reap", "--auto", "--notify").calls)
}

func Test_the_mac_notification_escapes_the_applescript_string(t *testing.T) {
	r := &recorder{}
	notify(&Context{Platform: "macos", Runner: r.run}, `a "quoted" \ path`)
	assertEqual(t, [][]string{{"osascript", "-e", `display notification "a \"quoted\" \\ path" with title "machine:reap"`}}, r.calls)
}

func Test_reap_notify_is_silent_when_clean_and_in_a_dry_run(t *testing.T) {
	assertEqual(t, 0, len(cli(t, cliOpts{clean: true}, "reap", "--auto", "--notify").calls))
	assertEqual(t, 0, len(cli(t, cliOpts{}, "reap", "--auto", "--notify", "--dry-run").calls))
}

func Test_the_notification_says_nothing_left_when_status_is_clean(t *testing.T) {
	assertEqual(t, "killed 2 · nothing left", notification(2, ""))
	assertEqual(t, "killed 0 · "+left, notification(0, left))
	assertEqual(t, "", notification(0, ""))
}

func Test_a_command_refuses_the_flags_it_does_not_take(t *testing.T) {
	for _, args := range [][]string{{"govern", "--json"}, {"report", "--dry-run"}, {"report", "--auto"}, {"govern", "--notify"},
		{"report", "--kill", "orphan"}, {"status-x"}, {"nope", "--json"}, {}, {"report", "stray"}, {"log", "--json"}} {
		res := cli(t, cliOpts{}, args...)
		if res.code != 2 || !strings.Contains(res.err, "usage: machine.rb") {
			t.Errorf("%v: %d %q", args, res.code, res.err)
		}
	}
	assertEqual(t, "machine: govern takes no --notify\n"+Usage+"\n", cli(t, cliOpts{}, "govern", "--notify", "--json").err)
	assertEqual(t, "machine: report takes no --kill\n"+Usage+"\n", cli(t, cliOpts{}, "report", "--kill", "orphan", "--json").err)
}

func Test_status_from_the_command_line(t *testing.T) {
	assertEqual(t, "load 28/12 · 4 auto-reapable, 3 to review · /machine:reap\n", cli(t, cliOpts{}, "status").out)
	res := cli(t, cliOpts{clean: true}, "status", "--bogus")
	assertEqual(t, "", res.out)
	assertEqual(t, 0, res.code)
}

func Test_status_is_silent_when_clean(t *testing.T) {
	assertEqual(t, "", statusLine(nil, 28.4, 12))
}

func Test_status_is_one_line_otherwise(t *testing.T) {
	found := fxFindings(nil, fxPS)
	assertEqual(t, "load 28/12 · 4 auto-reapable, 3 to review · /machine:reap", statusLine(found, 28.4, 12))
	var auto []Finding
	for _, f := range found {
		if f.Auto {
			auto = append(auto, f)
		}
	}
	assertEqual(t, "load 3/12 · 4 auto-reapable · /machine:reap", statusLine(auto, 2.6, 12))
}

type panicTable struct{}

func (panicTable) Rows() []Row               { panic("boom") }
func (panicTable) Cwds([]int) map[int]string { panic("boom") }

func Test_status_never_fails(t *testing.T) {
	var out, errw bytes.Buffer
	ctx := &Context{Table: panicTable{}, Out: &out, Err: &errw, Load: func() (float64, error) { return 0, errors.New("boom") }}
	assertEqual(t, 0, Main([]string{"status"}, ctx))
	assertEqual(t, "", out.String())
	if !strings.HasPrefix(errw.String(), "machine: status: ") {
		t.Errorf("err %q", errw.String())
	}
	errw.Reset()
	ctx = cliCtx(t, cliOpts{}, &out, &errw, newFakeSignals(), &recorder{})
	ctx.Load = func() (float64, error) { return 0, errors.New("no /proc/loadavg") }
	assertEqual(t, 0, Main([]string{"status"}, ctx))
	assertEqual(t, "", out.String())
	assertEqual(t, "machine: status: no /proc/loadavg\n", errw.String())
}

func Test_older_than_accepts_units(t *testing.T) {
	for text, want := range map[string]int64{"0": 0, "90": 90, "30m": 1800, "6h": 6 * 3600, "2d": 2 * 86400} {
		d, err := duration(text)
		if err != nil || d.Int64() != want {
			t.Errorf("duration(%q) = %v, %v", text, d, err)
		}
	}
	for _, bad := range []string{"soon", "", "1x", "-1", "1 h"} {
		if _, err := duration(bad); err == nil {
			t.Errorf("duration(%q) passes", bad)
		}
	}
	d, _ := duration("99999999999999999999999d")
	assertEqual(t, "8639999999999999999999913600", d.String())
}

func Test_govern_dry_run_from_the_command_line_reads_govern_exempt(t *testing.T) {
	res := cli(t, cliOpts{config: `{"govern_exempt": ["chrome-headless-shell"]}`}, "govern", "--dry-run")
	assertEqual(t, 0, res.code)
	assertEqual(t, 0, len(res.calls))
	assertEqual(t, 1, countPrefix(res.out, "exempt 500 "))
	assertEqual(t, 1, countPrefix(res.out, "would demote 300 "))
	assertEqual(t, 2, len(linesOf(res.out)))
}

// A failure outside the rescued set (a governed.json that cannot be
// written) is `machine: <error>` and exit 1, where Ruby prints a trace.
func Test_an_unexpected_error_exits_1(t *testing.T) {
	var out, errw bytes.Buffer
	ctx := cliCtx(t, cliOpts{}, &out, &errw, newFakeSignals(), &recorder{})
	ctx.StateDir = "/dev/null/machine"
	assertEqual(t, 1, Main([]string{"govern"}, ctx))
	if !strings.HasPrefix(errw.String(), "machine: ") || strings.Contains(errw.String(), "usage") {
		t.Errorf("err %q", errw.String())
	}
}

// OptionParser's ways, which the README and the scheduled jobs rely on.
func Test_the_command_line_reads_options_as_optionparser_does(t *testing.T) {
	ok := [][]string{
		{"report", "--older-than=0"}, {"report", "--old", "0"}, {"report", "--o", "0"}, {"report", "-o0"}, {"report", "-o", "0"},
		{"reap", "--auto", "--dry"}, {"reap", "--a", "--d-r"}, {"reap", "--auto", "--dry_run"}, {"report", "--JSON"},
		{"report", "-j"}, {"reap", "-ad"}, {"reap", "--auto", "--dry-run", "--"}, {"report", "--json", "--json"},
		{"govern", "--dry-run"}, {"reap", "--kill", "orphan,", "--dry-run"},
	}
	for _, args := range ok {
		if res := cli(t, cliOpts{}, args...); res.code != 0 {
			t.Errorf("%v: %d %q", args, res.code, res.err)
		}
	}
	two := [][]string{
		{"report", "--k", "x"}, {"log", "--s"}, {"report", "-k"}, {"report", "--no-json"}, {"report", "--json=x"},
		{"report", "--older-than"}, {"report", "--older-than", "--json"}, {"report", "--=x"}, {"report", "-x"},
		{"report", "-J"}, {"report", "-j=x"}, {"report", "-o=5"}, {"log", "-c5x"}, {"log", "--cpu", "0x10"},
		{"log", "--keep", "09"}, {"log", "--cpu="}, {"report", "--", "--json"}, {"report", "-*"}, {"report", "--*"},
		{"report", "--older-than", "5x"}, {"reap", "--auto", "--", "x"},
	}
	for _, args := range two {
		if res := cli(t, cliOpts{}, args...); res.code != 2 {
			t.Errorf("%v: %d %q", args, res.code, res.out)
		}
	}
}

func Test_the_option_values_follow_the_ruby_acceptors(t *testing.T) {
	for in, want := range map[string]float64{"1.": 1, ".5": 0.5, "1e3": 1000, "1_0": 10, "+.5": 0.5, "-0": 0} {
		v, ok := convert(acceptFloat, in)
		if !ok || v.float != want {
			t.Errorf("Float %q = %v %v", in, v.float, ok)
		}
	}
	for in, want := range map[string]int64{"010": 8, "0x10": 16, "0b11": 3, "1_0": 10, "-1": -1, "+3": 3, "0": 0} {
		v, ok := convert(acceptInteger, in)
		if !ok || v.int != want {
			t.Errorf("Integer %q = %v %v", in, v.int, ok)
		}
	}
	for _, in := range []string{"09", "0o7", "1.5", "", "x"} {
		if _, ok := convert(acceptInteger, in); ok {
			t.Errorf("Integer %q passes", in)
		}
	}
	v, _ := convert(acceptArray, "a,,b,")
	if len(v.list) != 3 || *v.list[0] != "a" || v.list[1] != nil || *v.list[2] != "b" {
		t.Errorf("Array %v", v.list)
	}
}

func Test_the_option_parser_builtins_print_and_exit(t *testing.T) {
	help := "Usage: machine [options]\n        --json\n        --auto\n        --kill CLASS\n        --dry-run\n        --older-than AGE\n" +
		"        --notify\n        --cpu PERCENT\n        --keep MB\n        --show\n        --since DUR\n"
	for _, args := range [][]string{{"report", "--help"}, {"govern", "-h"}, {"reap", "--h"}, {"nope", "--he"}, {"report", "-hx"}} {
		res := cli(t, cliOpts{}, args...)
		assertEqual(t, 0, res.code)
		assertEqual(t, help, res.out)
	}
	res := cli(t, cliOpts{}, "report", "--version")
	assertEqual(t, 1, res.code)
	assertEqual(t, "machine: version unknown\n", res.err)
	assertEqual(t, 1, cli(t, cliOpts{}, "report", "-vx").code)
	assertEqual(t, "--kill\n--keep\n", cli(t, cliOpts{}, "report", "--*-completion-bash=--k=x").out)
	assertEqual(t, "--show\n--since\n", cli(t, cliOpts{}, "report", "--*-c-b", "--s").out)
	for _, word := range []string{"--h", "x", "--zz", ""} {
		res := cli(t, cliOpts{}, "report", "--*-completion-bash="+word)
		assertEqual(t, []any{0, ""}, []any{res.code, res.out}) // nothing to complete prints nothing
	}
	res = cli(t, cliOpts{}, "log", "--*-completion-zsh=foo")
	if res.code != 0 || !strings.HasPrefix(res.out, "#compdef foo\n") || !strings.Contains(res.out, `  "--since[]" \`) {
		t.Errorf("zsh %d %q", res.code, res.out)
	}
	res = cli(t, cliOpts{}, "run", "--help")
	assertEqual(t, "Usage: machine [options]\n        --timeout DUR\n        --max-mem SIZE\n", res.out)
}
