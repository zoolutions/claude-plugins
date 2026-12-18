package machine

// MachineLogTest: `log` against fixture output of ps, sysctl,
// memory_pressure and /proc.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var logNow = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

// pid pcpu rss etime command
const psBusy = "10  250.0 3800000 06:00:00 grep -rn PATTERN -- bin config .claude\n" +
	"11   90.5  500000 01:00:00 /Applications/Google Chrome.app/Contents/MacOS/Google Chrome Helper (Renderer) --type=renderer\n" +
	"12   10.0   40000    05:00 ruby /app/bin/rails server -p 3000\n" +
	"13    0.5    1000    00:30 ruby machine.rb log\n" +
	"14    0.0    1000    00:30 zsh\n"

const psIdle = "10 1.0 1000 01:00 ruby a.rb\n11 2.0 1000 01:00 ruby b.rb\n"

const memoryOK = "The system has 17179869184 (1048576 pages with a page size of 16384).\nSystem-wide memory free percentage: 62%\n"

var memoryLow = strings.Replace(memoryOK, "62%", "7%", 1)

type macos struct{ ps, memory, pressure string }

func macosRunner(m macos) Runner {
	if m.ps == "" {
		m.ps = psBusy
	}
	if m.memory == "" {
		m.memory = memoryOK
	}
	if m.pressure == "" {
		m.pressure = "1"
	}
	return func(argv ...string) (string, bool) {
		switch argv[0] {
		case "ps":
			return m.ps, true
		case "memory_pressure":
			return m.memory, true
		case "sysctl":
			for _, a := range argv {
				if a == "vm.loadavg" {
					return "{ 5.50 4.00 3.25 }\n", true
				}
			}
			return m.pressure + "\n", true
		}
		return "", true
	}
}

type logOpts struct {
	platform string
	runner   Runner
	files    map[string]string
	self     int
	cwds     map[int]string
}

func logContext(dir string, o logOpts) *Context {
	if o.platform == "" {
		o.platform = "macos"
	}
	if o.runner == nil {
		o.runner = macosRunner(macos{})
	}
	if o.self == 0 {
		o.self = 13
	}
	if o.cwds == nil {
		o.cwds = map[int]string{10: "/work/app"}
	}
	files := o.files
	return &Context{
		Table: fakeTable{cwds: o.cwds}, UID: 501, SelfPID: o.self, Platform: o.platform, Runner: o.runner, Now: logNow,
		Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, Cores: 4, LogDir: dir, Sleep: func(float64) {},
		ReadFile: func(path string) (string, error) {
			if text, ok := files[path]; ok {
				return text, nil
			}
			return "", os.ErrNotExist
		},
	}
}

type logResult struct {
	lines []map[string]any
	code  int
	err   string
	dir   string
}

func runLog(t *testing.T, o logOpts, args ...string) logResult {
	t.Helper()
	dir := t.TempDir()
	ctx := logContext(dir, o)
	code := Main(append([]string{"log"}, args...), ctx)
	return logResult{readLines(t, filepath.Join(dir, "load.jsonl")), code, ctx.Err.(*bytes.Buffer).String(), dir}
}

func readLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func Test_a_quiet_machine_writes_nothing(t *testing.T) {
	res := runLog(t, logOpts{runner: macosRunner(macos{ps: psIdle})})
	assertEqual(t, 0, res.code)
	assertEqual(t, 0, len(res.lines))
	if _, err := os.Stat(filepath.Join(res.dir, "load.jsonl")); err == nil {
		t.Error("load.jsonl written")
	}
}

func Test_cpu_over_the_limit_writes_one_line_with_the_top_ten_by_cpu(t *testing.T) {
	res := runLog(t, logOpts{})
	assertEqual(t, 0, res.code)
	assertEqual(t, 1, len(res.lines))
	entry := res.lines[0]
	assertEqual(t, "2026-12-17T12:00:00Z", entry["time"])
	assertEqual(t, 87.8, entry["cpu"]) // (250 + 90.5 + 10 + 0.5) / 4 cores
	assertEqual(t, 62.0, entry["mem_available_pct"])
	assertEqual(t, 10158.0, entry["mem_available_mb"])
	assertEqual(t, "normal", entry["memory_pressure"])
	assertEqual(t, []any{5.5, 4.0, 3.25}, entry["load"])
	top := entry["top"].([]any)
	var pids []any
	for _, p := range top[:3] {
		pids = append(pids, p.(map[string]any)["pid"])
	}
	assertEqual(t, []any{10.0, 11.0, 12.0}, pids)
	first := top[0].(map[string]any)
	assertEqual(t, 250.0, first["cpu"])
	assertEqual(t, 3710.0, first["rss_mb"])
	assertEqual(t, float64(6*3600), first["elapsed_seconds"])
	assertEqual(t, "grep -rn PATTERN -- bin config .claude", first["command"])
	assertEqual(t, "/work/app", first["cwd"])
	assertEqual(t, nil, top[1].(map[string]any)["cwd"])
}

// The line is written as Ruby's JSON.generate writes it: its key order, a
// float with ".0", a whole number without.
func Test_a_log_line_is_ruby_json_generate(t *testing.T) {
	res := runLog(t, logOpts{runner: macosRunner(macos{ps: "10 120.0 2048 01:00 ruby \"a\"\u00e9.rb\n"})}, "--cpu", "20")
	data, _ := os.ReadFile(filepath.Join(res.dir, "load.jsonl"))
	assertEqual(t, `{"time":"2026-12-17T12:00:00Z","cpu":30.0,"mem_available_pct":62.0,"mem_available_mb":10158,`+
		`"memory_pressure":"normal","load":[5.5,4.0,3.25],"top":[{"pid":10,"cpu":120.0,"rss_mb":2,"elapsed_seconds":60,`+
		`"command":"ruby \"a\"é.rb","cwd":"/work/app"}]}`+"\n", string(data))
}

func Test_the_log_never_lists_itself_and_keeps_ten_processes(t *testing.T) {
	var ps strings.Builder
	for i := 1; i <= 14; i++ {
		fmt.Fprintf(&ps, "%d %d.0 1000 01:00 ruby p%d.rb\n", 100+i, 10+i, i)
	}
	ps.WriteString("13 99.0 1000 00:01 ruby machine.rb log\n")
	res := runLog(t, logOpts{runner: macosRunner(macos{ps: ps.String()}), self: 13})
	var pids []float64
	for _, p := range res.lines[0]["top"].([]any) {
		pids = append(pids, p.(map[string]any)["pid"].(float64))
	}
	assertEqual(t, 10, len(pids))
	for _, p := range pids {
		if p == 13 {
			t.Error("lists itself")
		}
	}
	assertEqual(t, 114.0, pids[0])
}

func Test_the_cpu_threshold_is_an_option(t *testing.T) {
	quiet := macosRunner(macos{ps: "10 120.0 1000 01:00 ruby a.rb\n"}) // 30% of four cores
	assertEqual(t, 0, len(runLog(t, logOpts{runner: quiet}).lines))
	assertEqual(t, 1, len(runLog(t, logOpts{runner: quiet}, "--cpu", "20").lines))
}

func Test_memory_pressure_or_low_memory_writes_a_line_whatever_the_cpu(t *testing.T) {
	assertEqual(t, "warn", runLog(t, logOpts{runner: macosRunner(macos{ps: psIdle, pressure: "2"})}).lines[0]["memory_pressure"])
	assertEqual(t, "critical", runLog(t, logOpts{runner: macosRunner(macos{ps: psIdle, pressure: "4"})}).lines[0]["memory_pressure"])
	low := runLog(t, logOpts{runner: macosRunner(macos{ps: psIdle, memory: memoryLow})})
	assertEqual(t, 7.0, low.lines[0]["mem_available_pct"])
	assertEqual(t, 0, len(runLog(t, logOpts{runner: macosRunner(macos{ps: psIdle, memory: memoryOK})}).lines))
}

const (
	linuxPS = "10 5.0 2048 01:00:00 grep -r x /\n"
	stat1   = "cpu  100 0 100 800 0 0 0 0 0 0\n"
	stat2   = "cpu  190 0 190 820 0 0 0 0 0 0\n" // +180 busy, +20 idle: 90%
)

func Test_on_linux_cpu_is_the_change_in_proc_stat_and_memory_comes_from_meminfo(t *testing.T) {
	reads := []string{stat1, stat2}
	var slept []float64
	files := map[string]string{"/proc/loadavg": "1.00 2.00 3.00 1/100 5\n",
		"/proc/meminfo": "MemTotal: 16000000 kB\nMemFree: 100 kB\nMemAvailable: 1280000 kB\n"}
	dir := t.TempDir()
	ctx := logContext(dir, logOpts{platform: "linux", runner: func(...string) (string, bool) { return linuxPS, true }})
	ctx.ReadFile = func(path string) (string, error) {
		if path == "/proc/stat" {
			r := reads[0]
			reads = reads[1:]
			return r, nil
		}
		if text, ok := files[path]; ok {
			return text, nil
		}
		return "", os.ErrNotExist
	}
	ctx.Sleep = func(s float64) { slept = append(slept, s) }
	assertEqual(t, 0, Main([]string{"log"}, ctx))
	entry := readLines(t, filepath.Join(dir, "load.jsonl"))[0]
	assertEqual(t, 90.0, entry["cpu"])
	assertEqual(t, 8.0, entry["mem_available_pct"])
	assertEqual(t, 1250.0, entry["mem_available_mb"])
	assertEqual(t, nil, entry["memory_pressure"])
	assertEqual(t, []any{1.0, 2.0, 3.0}, entry["load"])
	assertEqual(t, []float64{0.5}, slept)
}

func Test_a_log_past_keep_mb_moves_to_dot_one_and_a_new_one_starts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "load.jsonl")
	os.WriteFile(path, bytes.Repeat([]byte("x"), 1_100_000), 0o644)
	os.WriteFile(path+".1", []byte("older"), 0o644)
	ctx := logContext(dir, logOpts{})
	Main([]string{"log", "--keep", "1"}, ctx)
	info, _ := os.Stat(path + ".1")
	assertEqual(t, int64(1_100_000), info.Size())
	assertEqual(t, 1, len(readLines(t, path)))
	Main([]string{"log", "--keep", "1"}, ctx)
	assertEqual(t, 2, len(readLines(t, path))) // under the limit: appended
}

func Test_the_log_directory_is_created_and_a_failed_sample_is_not_a_crash(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "a", "b")
	Main([]string{"log"}, logContext(nested, logOpts{}))
	if _, err := os.Stat(filepath.Join(nested, "load.jsonl")); err != nil {
		t.Error(err)
	}
	silent := logContext(filepath.Join(dir, "c"), logOpts{runner: func(...string) (string, bool) { return "", false }})
	assertEqual(t, 0, Main([]string{"log"}, silent))
}

func Test_log_refuses_options_it_does_not_take(t *testing.T) {
	for _, args := range [][]string{{"--since", "1h"}, {"--show", "--cpu", "50"}, {"--show", "--keep", "3"}, {"--cpu", "120"}, {"--keep", "0"}, {"--cpu", "lots"}} {
		ctx := logContext(t.TempDir(), logOpts{})
		code := Main(append([]string{"log"}, args...), ctx)
		if code != 2 || !strings.Contains(ctx.Err.(*bytes.Buffer).String(), "usage: machine.rb") {
			t.Errorf("%v: %d", args, code)
		}
	}
}

// --- --show -----------------------------------------------------------------

func entry(at time.Time, commands ...string) map[string]any {
	top := []map[string]any{}
	for _, c := range commands {
		top = append(top, map[string]any{"pid": 1, "cpu": 50.0, "command": c})
	}
	return map[string]any{"time": at.UTC().Format("2006-01-02T15:04:05Z"), "cpu": 90.0, "top": top}
}

func jsonLines(entries []map[string]any) []string {
	var out []string
	for _, e := range entries {
		data, _ := json.Marshal(e)
		out = append(out, string(data))
	}
	return out
}

func show(t *testing.T, entries, older []map[string]any, args ...string) string {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "load.jsonl"), []byte(strings.Join(append(jsonLines(entries), "not json", "{}"), "\n")), 0o644)
	os.WriteFile(filepath.Join(dir, "load.jsonl.1"), []byte(strings.Join(jsonLines(older), "\n")), 0o644)
	ctx := logContext(dir, logOpts{})
	assertEqual(t, 0, Main(append([]string{"log", "--show"}, args...), ctx))
	return ctx.Out.(*bytes.Buffer).String()
}

func matches(t *testing.T, pattern, text string, want bool) {
	t.Helper()
	if regexp.MustCompile(pattern).MatchString(text) != want {
		t.Errorf("%s on %q: want %v", pattern, text, want)
	}
}

func Test_show_counts_busy_samples_per_hour_and_the_commands_on_top(t *testing.T) {
	rails := "ruby /app/bin/rails server -p 3000"
	ago := func(s int) time.Time { return logNow.Add(-time.Duration(s) * time.Second) }
	entries := []map[string]any{
		entry(ago(60), rails), entry(ago(120), rails, "grep x"), entry(ago(3700), "grep -rn y ."),
		entry(ago(7300), "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome Helper --type=gpu"),
		entry(ago(3*86_400), "old"),
	}
	out := show(t, entries, []map[string]any{entry(ago(7400), rails)})
	matches(t, `5 busy samples in the last 1d`, out, true)
	matches(t, `(?m)2026-12-17 11:00  2$`, out, true)
	matches(t, `(?m)2026-12-17 10:00  1$`, out, true)
	matches(t, `(?m)2026-12-17 09:00  2$`, out, true)
	matches(t, ` 60%  ruby rails \(3 of 5\)`, out, true)
	matches(t, ` 20%  grep y \(1 of 5\)`, out, true)
	matches(t, `20%  Google Chrome Helper \(1 of 5\)`, out, true)
	matches(t, `old`, out, false)
}

func Test_show_since_narrows_the_window_and_an_empty_log_says_so(t *testing.T) {
	entries := []map[string]any{entry(logNow.Add(-60*time.Second), "ruby a.rb"), entry(logNow.Add(-7200*time.Second), "ruby b.rb")}
	matches(t, `1 busy samples in the last 1h`, show(t, entries, nil, "--since", "1h"), true)
	matches(t, `no busy samples in the last 1d`, show(t, nil, nil), true)
	ctx := logContext(filepath.Join(t.TempDir(), "missing"), logOpts{})
	Main([]string{"log", "--show"}, ctx)
	matches(t, `no busy samples`, ctx.Out.(*bytes.Buffer).String(), true)
}

func Test_normalise_keeps_the_executable_and_the_first_meaningful_argument(t *testing.T) {
	assertEqual(t, "ruby rails", normalise("/opt/homebrew/bin/ruby /app/bin/rails server -p 3000"))
	assertEqual(t, "bundle rspec", normalise("bundle exec rspec spec/x_spec.rb"))
	assertEqual(t, "grep PATTERN", normalise("grep -rn PATTERN -- bin"))
	assertEqual(t, "ruby foo.rb", normalise("ruby -w RAILS_ENV=test foo.rb"))
	assertEqual(t, "zsh", normalise("zsh"))
	assertEqual(t, "Google Chrome Helper (Renderer)",
		normalise("/A/Google Chrome.app/Contents/MacOS/Google Chrome Helper (Renderer) --type=renderer"))
}

// Time.iso8601 refuses a bare date: such a line is skipped like any other
// unreadable one.
func Test_show_skips_a_line_whose_time_is_a_bare_date(t *testing.T) {
	entries := []map[string]any{entry(logNow.Add(-60*time.Second), "ruby a.rb"), {"time": "2026-12-17", "cpu": 90.0, "top": []any{}}}
	matches(t, `1 busy samples in the last 1d`, show(t, entries, nil), true)
	if _, err := xmlschema("2026-12-17"); err == nil {
		t.Error("a bare date reads as a time")
	}
	if _, err := xmlschema("2026-12-17T01:02:03"); err != nil {
		t.Error(err)
	}
}
