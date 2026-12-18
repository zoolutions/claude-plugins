package machine

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func fxGovernor(platform, statePath string, r *recorder, now time.Time) *Governor {
	later := fxRows(fxPS)
	for i := range later {
		later[i].Age += int64(now.Sub(fxNow).Seconds())
	}
	return NewGovernor(later, fxUID, fxSelf, GovernPatterns, nil, platform, r.run, statePath, now, &bytes.Buffer{})
}

func stateKeys(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func Test_govern_demotes_each_test_process_once_on_macos(t *testing.T) {
	state := filepath.Join(t.TempDir(), "machine", "governed.json")
	r := &recorder{}
	if err := fxGovernor("macos", state, r, fxNow).Govern(false); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, [][]string{{"taskpolicy", "-b", "-p", "300"}, {"taskpolicy", "-b", "-p", "500"}}, r.calls)
	r.calls = nil
	fxGovernor("macos", state, r, fxNow.Add(60*time.Second)).Govern(false)
	assertEqual(t, 0, len(r.calls))
}

func Test_govern_uses_renice_and_ionice_on_linux(t *testing.T) {
	r := &recorder{}
	fxGovernor("linux", filepath.Join(t.TempDir(), "g.json"), r, fxNow).Govern(false)
	assertEqual(t, [][]string{{"renice", "-n", "10", "-p", "300"}, {"ionice", "-c3", "-p", "300"}}, r.calls[:2])
	assertEqual(t, 4, len(r.calls))
}

// Without ionice (a container) renice still counts: it never runs twice.
func Test_govern_on_linux_records_a_pid_when_only_ionice_fails(t *testing.T) {
	state := filepath.Join(t.TempDir(), "g.json")
	var calls [][]string
	runner := func(argv ...string) (string, bool) {
		calls = append(calls, argv)
		return "", argv[0] != "ionice"
	}
	for i := 0; i < 2; i++ {
		NewGovernor(fxRows(fxPS), fxUID, fxSelf, GovernPatterns, nil, "linux", runner, state, fxNow, &bytes.Buffer{}).Govern(false)
	}
	n := 0
	for _, c := range calls {
		if c[0] == "renice" {
			n++
		}
	}
	assertEqual(t, 2, n)
}

// A command that runs but fails (taskpolicy exits 1) records nothing: Ruby's
// Machine.run gives nil for it.
func Test_govern_records_nothing_when_the_first_command_exits_non_zero(t *testing.T) {
	state := filepath.Join(t.TempDir(), "g.json")
	var out bytes.Buffer
	runner := func(argv ...string) (string, bool) { return "some output", false }
	NewGovernor(fxRows(fxPS), fxUID, fxSelf, GovernPatterns, nil, "macos", runner, state, fxNow, &out).Govern(false)
	assertEqual(t, "", out.String())
	assertEqual(t, []string{}, stateKeys(t, state))
}

func Test_govern_forgets_dead_pids_and_redemotes_a_reused_one(t *testing.T) {
	state := filepath.Join(t.TempDir(), "g.json")
	started := fxNow.Add(-86400 * time.Second).Unix()
	data, _ := json.Marshal(map[string]int64{"999": 1, "202": started, "300": started, "500": 1})
	os.WriteFile(state, data, 0o644)
	r := &recorder{}
	fxGovernor("macos", state, r, fxNow).Govern(false)
	assertEqual(t, [][]string{{"taskpolicy", "-b", "-p", "500"}}, r.calls)
	assertEqual(t, []string{"202", "300", "500"}, stateKeys(t, state))
}

// governed.json is read leniently: a float or a numeric string counts like
// to_i, a file that is not an object is no state; its key order is kept.
func Test_govern_reads_the_state_file_as_ruby_does(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "g.json")
	started := fxNow.Add(-86400 * time.Second).Unix()
	os.WriteFile(state, []byte(`{"500": "`+itoa(fxNow.Add(-600*time.Second).Unix())+`x", "300": `+itoa(started)+`.7, "202": `+itoa(started)+`}`), 0o644)
	r := &recorder{}
	if err := fxGovernor("macos", state, r, fxNow).Govern(false); err == nil {
		t.Error("a string start time for a governed pid passes; Ruby's String#- raises")
	}
	os.WriteFile(state, []byte(`{"202": `+itoa(started)+`, "300": `+itoa(started)+`.7, "999": true}`), 0o644)
	r = &recorder{}
	if err := fxGovernor("macos", state, r, fxNow).Govern(false); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, [][]string{{"taskpolicy", "-b", "-p", "500"}}, r.calls)
	data, _ := os.ReadFile(state)
	assertEqual(t, `{"202":`+itoa(started)+`,"300":`+itoa(started)+`.7,"500":`+itoa(fxNow.Add(-600*time.Second).Unix())+`}`, string(data))
	for _, text := range []string{"[1]", "nope", ""} {
		os.WriteFile(state, []byte(text), 0o644)
		r = &recorder{}
		fxGovernor("macos", state, r, fxNow).Govern(false)
		assertEqual(t, 2, len(r.calls))
	}
	os.WriteFile(state, []byte(`{"300": [1]}`), 0o644)
	if err := fxGovernor("macos", state, &recorder{}, fxNow).Govern(false); err == nil {
		t.Error("an array start time for a live pid passes; Ruby's to_i raises")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func Test_govern_dry_run_runs_and_writes_nothing(t *testing.T) {
	state := filepath.Join(t.TempDir(), "g.json")
	r := &recorder{}
	var out bytes.Buffer
	NewGovernor(fxRows(fxPS), fxUID, fxSelf, GovernPatterns, nil, "macos", r.run, state, fxNow, &out).Govern(true)
	assertEqual(t, 0, len(r.calls))
	if _, err := os.Stat(state); err == nil {
		t.Error("state written")
	}
	assertEqual(t, 2, countPrefix(out.String(), "would demote "))
}

func Test_govern_skips_other_users_and_its_own_ancestors(t *testing.T) {
	// 899 is this process's parent; as a plain rspec run it is governable
	// but for the ancestor guard (Ruby's test rewrote only the eval'd text,
	// which the snapshot wrapper hides from the patterns).
	text := strings.Replace(fxPS, snap("until false; do sleep 15; done"), "bundle exec rspec spec/x", 1)
	demoted := func(self int) []string {
		r := &recorder{}
		NewGovernor(fxRows(text), fxUID, self, GovernPatterns, nil, "macos", r.run, filepath.Join(t.TempDir(), "g.json"), fxNow, &bytes.Buffer{}).Govern(false)
		var pids []string
		for _, c := range r.calls {
			pids = append(pids, c[len(c)-1])
		}
		return pids
	}
	for _, p := range demoted(fxSelf) {
		if p == "899" || p == "501" {
			t.Errorf("demoted %s", p)
		}
	}
	if !strings.Contains(strings.Join(demoted(999_999), " "), "899") {
		t.Error("899 is not governable without the guard: the test proves nothing")
	}
}

func exemptGovernor(text string, exempt []string, state string, out *bytes.Buffer, r *recorder) *Governor {
	return NewGovernor(fxRows(text), fxUID, fxSelf, GovernPatterns, exempt, "macos", r.run, state, fxNow, out)
}

func Test_govern_leaves_a_process_matching_govern_exempt_alone(t *testing.T) {
	state := filepath.Join(t.TempDir(), "g.json")
	r := &recorder{}
	var out bytes.Buffer
	exemptGovernor(fxPS, []string{"chrome-headless-shell"}, state, &out, r).Govern(false)
	assertEqual(t, [][]string{{"taskpolicy", "-b", "-p", "300"}}, r.calls)
	assertEqual(t, []string{"300"}, stateKeys(t, state))
	if strings.Contains(out.String(), "exempt") {
		t.Errorf("out %q", out.String())
	}
}

func Test_govern_dry_run_names_each_exempt_process(t *testing.T) {
	var out bytes.Buffer
	exemptGovernor(fxPS, []string{"rspec spec/models"}, filepath.Join(t.TempDir(), "g.json"), &out, &recorder{}).Govern(true)
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	assertEqual(t, "exempt 300 ruby bin/rspec spec/models", lines[0])
	assertEqual(t, 1, countPrefix(out.String(), "would demote 500 "))
	assertEqual(t, 2, len(lines))
}

func Test_an_exempt_pattern_matches_where_the_command_runs_it_not_an_argument(t *testing.T) {
	r := &recorder{}
	exemptGovernor(fxPS, []string{"models"}, filepath.Join(t.TempDir(), "g.json"), &bytes.Buffer{}, r).Govern(false)
	assertEqual(t, [][]string{{"taskpolicy", "-b", "-p", "300"}, {"taskpolicy", "-b", "-p", "500"}}, r.calls)
}

func Test_the_normal_qos_word_on_a_command_line_exempts_it_wherever_it_stands(t *testing.T) {
	late := "ruby bin/rspec spec/a spec/b spec/c spec/d spec/e spec/f spec/g --machine-normal-qos"
	text := strings.Replace(fxPS, "ruby bin/rspec spec/models", late, 1)
	text = strings.Replace(text, "chrome-headless-shell --headless", "chrome-headless-shell --headless --machine-normal-qos-x", 1)
	state := filepath.Join(t.TempDir(), "g.json")
	var out bytes.Buffer
	r := &recorder{}
	exemptGovernor(text, nil, state, &out, r).Govern(true)
	assertEqual(t, 1, countPrefix(out.String(), "exempt 300 "))
	assertEqual(t, 1, countPrefix(out.String(), "would demote 500 "))
	exemptGovernor(text, nil, state, &bytes.Buffer{}, r).Govern(false)
	assertEqual(t, [][]string{{"taskpolicy", "-b", "-p", "500"}}, r.calls)
}

func Test_an_exempt_process_already_recorded_is_not_demoted_again_or_kept(t *testing.T) {
	state := filepath.Join(t.TempDir(), "g.json")
	os.WriteFile(state, []byte(`{"300":`+itoa(fxNow.Add(-86400*time.Second).Unix())+`}`), 0o644)
	text := strings.Replace(fxPS, "ruby bin/rspec spec/models", "ruby bin/rspec spec/models --machine-normal-qos", 1)
	r := &recorder{}
	exemptGovernor(text, nil, state, &bytes.Buffer{}, r).Govern(false)
	assertEqual(t, [][]string{{"taskpolicy", "-b", "-p", "500"}}, r.calls)
	assertEqual(t, []string{"500"}, stateKeys(t, state))
}

func writeConfig(t *testing.T, dir, text string) {
	t.Helper()
	os.MkdirAll(filepath.Join(dir, "machine"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, "machine", "config.json"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func Test_govern_patterns_come_from_the_config_file_when_it_sets_them(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `{"govern_patterns": ["vite"]}`)
	assertEqual(t, []string{"vite"}, configList(dir, "govern_patterns", GovernPatterns))
	assertEqual(t, GovernPatterns, configList(filepath.Join(dir, "none"), "govern_patterns", GovernPatterns))
}

func Test_govern_exempt_comes_from_the_config_file_and_falls_back_on_its_own(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `{"govern_exempt": ["rspec --tag bench"]}`)
	assertEqual(t, []string{"rspec --tag bench"}, configList(dir, "govern_exempt", []string{}))
	assertEqual(t, GovernPatterns, configList(dir, "govern_patterns", GovernPatterns))
	writeConfig(t, dir, `{"govern_patterns": ["vite"], "govern_exempt": "rspec"}`)
	assertEqual(t, []string{}, configList(dir, "govern_exempt", []string{}))
	assertEqual(t, []string{"vite"}, configList(dir, "govern_patterns", GovernPatterns))
	writeConfig(t, dir, "{")
	assertEqual(t, []string{}, configList(dir, "govern_exempt", []string{}))
	assertEqual(t, []string{}, configList(filepath.Join(dir, "none"), "govern_exempt", []string{}))
	writeConfig(t, dir, `{"govern_patterns": []}`)
	assertEqual(t, []string{}, configList(dir, "govern_patterns", GovernPatterns))
	writeConfig(t, dir, `{"govern_patterns": ["a", 1]}`)
	assertEqual(t, GovernPatterns, configList(dir, "govern_patterns", GovernPatterns))
	writeConfig(t, dir, `["vite"]`)
	assertEqual(t, GovernPatterns, configList(dir, "govern_patterns", GovernPatterns))
	writeConfig(t, dir, "{\"govern_patterns\": /* fast */ [\"vite\"] // only\n}")
	assertEqual(t, []string{"vite"}, configList(dir, "govern_patterns", GovernPatterns))
	writeConfig(t, dir, `{"govern_patterns": ["vite"], "x": `+strings.Repeat("[", 100)+strings.Repeat("]", 100)+`}`)
	assertEqual(t, GovernPatterns, configList(dir, "govern_patterns", GovernPatterns))
	writeConfig(t, dir, `{"govern_patterns": ["vite"], "x": `+strings.Repeat("[", 99)+strings.Repeat("]", 99)+`}`)
	assertEqual(t, []string{"vite"}, configList(dir, "govern_patterns", GovernPatterns))
	writeConfig(t, dir, `{"govern_patterns": ["a"], "govern_patterns": ["b"]}`)
	assertEqual(t, []string{"b"}, configList(dir, "govern_patterns", GovernPatterns))
}

// An unterminated string that ends in a backslash is invalid JSON, not a crash.
func Test_a_config_file_cut_off_in_a_string_falls_back(t *testing.T) {
	dir := t.TempDir()
	for _, text := range []string{`{"govern_patterns": ["a\`, `"\`, `{"x": "\\`} {
		writeConfig(t, dir, text)
		assertEqual(t, GovernPatterns, configList(dir, "govern_patterns", GovernPatterns))
	}
}
