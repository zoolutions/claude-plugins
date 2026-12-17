package machine

import (
	"testing"
)

func Test_every_row_gets_its_class(t *testing.T) {
	assertEqual(t, []pidClass{
		{101, "orphan"}, {105, "orphan"}, {200, "stale-wait"}, {204, "stale-wait"}, {300, "gone-worktree"},
		{400, "headless-claude"}, {402, "idle-session"},
	}, classesOf(fxFindings(nil, fxPS)))
}

func Test_findings_keep_the_table_order(t *testing.T) {
	assertEqual(t, []int{101, 105, 200, 204, 300, 400, 402}, pidsOf(fxFindings(nil, fxPS)))
}

func Test_the_ancestor_chain_other_users_and_system_daemons_are_never_selected(t *testing.T) {
	found := pidsOf(fxFindings(zero(), fxPS))
	// 899 is a seven-hour wait loop and 800 a three-day session: both are this process's ancestors.
	for _, pid := range []int{1, 100, 104, 501, 600, 700, 800, 899, fxSelf} {
		if hasPid(found, pid) {
			t.Errorf("%d selected", pid)
		}
	}
}

// The process the Go binary runs as is named `machine <command>`: as a
// self row it is guarded like the Ruby one.
func Test_a_self_row_named_machine_report_is_guarded_too(t *testing.T) {
	text := fxPS + "901 899   899   501       00:01   ?? machine report --json\n"
	c := NewClassifier(fxRows(text), fxUID, 901, zero(), notGone, fxTmpRoots)
	found := pidsOf(c.Findings(pick(fxCwds, c.CwdPids())))
	for _, pid := range []int{800, 899, 901} {
		if hasPid(found, pid) {
			t.Errorf("%d selected", pid)
		}
	}
}

func Test_only_candidates_that_need_a_working_directory_are_looked_up(t *testing.T) {
	pids := fxClassifier(nil, fxPS).CwdPids()
	// Orphan candidates (ppid 1, not a system daemon, old enough) and runners.
	for _, p := range []int{101, 300, 500} {
		if !hasPid(pids, p) {
			t.Errorf("%d not looked up", p)
		}
	}
	for _, p := range []int{100, 102, 104, 410, 600, 800, 899} {
		if hasPid(pids, p) {
			t.Errorf("%d looked up", p)
		}
	}
}

func Test_older_than_replaces_every_age_threshold(t *testing.T) {
	found := classesOf(fxFindings(zero(), fxPS))
	for _, want := range []pidClass{{102, "orphan"}, {203, "stale-wait"}, {403, "idle-session"}} {
		if !hasPair(found, want.pid, want.class) {
			t.Errorf("missing %v", want)
		}
	}
}

func Test_a_wait_loop_is_judged_by_what_it_evals_not_by_its_preamble(t *testing.T) {
	if hasPair(classesOf(fxFindings(zero(), fxPS)), 202, "stale-wait") {
		t.Error("202 is a stale-wait")
	}
}

func Test_a_headless_claude_under_a_live_app_is_left_alone(t *testing.T) {
	if hasPid(pidsOf(fxFindings(nil, fxPS)), 401) {
		t.Error("401 selected")
	}
}

func Test_on_linux_an_orphan_reparented_to_the_session_subreaper_counts(t *testing.T) {
	text := "1     0     1     0 12-00:00:00 ?     /sbin/init\n" +
		"700   1   700   501 12-00:00:00 ?     /usr/lib/systemd/systemd --user\n" +
		"710 700   710   501 05-00:00:00 ?     ruby busy_loop.rb\n" +
		"720 700   720   501 05-00:00:00 ?     /usr/lib/systemd/systemd-tmpfiles --user\n"
	c := fxClassifier(nil, text)
	assertEqual(t, []int{710}, c.CwdPids())
	assertEqual(t, []pidClass{{710, "orphan"}}, classesOf(c.Findings(map[int]string{710: "/tmp/claude-501/x", 720: "/tmp/claude-501/x"})))
}

// Bundles and ~/Library are system or app locations only for the executable
// itself, and never for a runner or a claude CLI.
func Test_a_runner_or_claude_under_library_or_in_a_bundle_is_not_a_system_daemon(t *testing.T) {
	text := "1     0     1     0 12-00:00:00   ?? /sbin/launchd\n" +
		"710   1   710   501 05-00:00:00   ?? /Users/me/Library/Caches/ms-playwright/chromium_headless_shell-1/chrome-mac/headless_shell --headless\n" +
		"711   1   711   501 05-00:00:00   ?? /Users/me/Library/Caches/ms-playwright/chromium-1/Chromium.app/Contents/MacOS/Chromium --headless\n" +
		"712   1   712   501 05-00:00:00   ?? /Users/me/Library/Application Support/Claude/claude-code/2.1.0/claude -p x\n" +
		"713   1   713   501 05-00:00:00   ?? ruby x.rb --browser /Applications/X.app/Contents/MacOS/X\n" +
		"714   1   714   501 05-00:00:00   ?? /Users/me/Library/Helpers/sync-agent\n"
	c := fxClassifier(nil, text)
	assertEqual(t, []int{710, 711, 712, 713}, c.CwdPids())
	found := classesOf(c.Findings(map[int]string{710: goneDir, 711: scratch, 712: "/Users/me", 713: scratch, 714: scratch}))
	assertEqual(t, []pidClass{{710, "orphan"}, {711, "orphan"}, {712, "headless-claude"}, {713, "orphan"}}, found)
}

// macOS's own python3 runs from inside Xcode's bundles: an interpreter is
// judged by its script's working directory, not by where it is installed.
func Test_an_interpreter_inside_a_bundle_is_not_a_system_daemon(t *testing.T) {
	py := "/Applications/Xcode.app/Contents/Developer/Library/Frameworks/Python3.framework/Versions/3.9/Resources/" +
		"Python.app/Contents/MacOS/Python script.py"
	text := "1 0 1 0 12-00:00:00 ?? /sbin/launchd\n730 1 730 501 05-00:00:00 ?? " + py + "\n" +
		"731 1 731 501 05-00:00:00 ?? /usr/libexec/ruby-helper\n"
	c := fxClassifier(nil, text)
	assertEqual(t, []int{730}, c.CwdPids())
	assertEqual(t, []pidClass{{730, "orphan"}}, classesOf(c.Findings(map[int]string{730: scratch})))
}

// A launchd job may run without TMPDIR: the system's per-user temp dir stands in.
func Test_tmp_roots_without_tmpdir_use_the_system_temp_dir(t *testing.T) {
	assertEqual(t, []string{"/tmp", "/private/tmp", "/var/folders/x/T", "/private/var/folders/x/T"}, tmpRoots("", "/var/folders/x/T/"))
	assertEqual(t, []string{"/tmp", "/private/tmp"}, tmpRoots("", "/tmp"))
	assertEqual(t, []string{"/tmp", "/private/tmp", "/private/var/t", "/var/t"}, tmpRoots("/private/var/t/", "/"))
}

func Test_the_system_temp_dir_is_getconf_on_macos_and_tmp_otherwise(t *testing.T) {
	r := func(argv ...string) (string, bool) { return "/var/folders/ab/cd/T/\n", true }
	assertEqual(t, "/var/folders/ab/cd/T/", systmpdir("macos", r))
	assertEqual(t, "/tmp", systmpdir("macos", func(...string) (string, bool) { return "", false }))
	assertEqual(t, "/tmp", systmpdir("linux", r))
}

func Test_a_checkout_named_like_a_scratchpad_is_not_one(t *testing.T) {
	text := "1 0 1 0 12-00:00:00 ?? /sbin/launchd\n720 1 720 501 05-00:00:00 ?? ruby x.rb\n"
	c := fxClassifier(nil, text)
	if len(c.Findings(map[int]string{720: "/Users/me/Code/claude-501/app"})) != 0 {
		t.Error("a checkout")
	}
	if len(c.Findings(map[int]string{720: "/private/tmp/claude-502/x"})) != 0 {
		t.Error("another uid")
	}
	if len(c.Findings(map[int]string{720: "/tmp/claude-501/x"})) == 0 {
		t.Error("the scratchpad")
	}
	if len(c.Findings(map[int]string{720: "/tmp/claude-5010"})) != 0 {
		t.Error("a longer uid")
	}
}

func Test_a_session_manager_started_from_a_worktree_is_not_an_orphan(t *testing.T) {
	if hasPid(pidsOf(fxFindings(zero(), fxPS)), 106) {
		t.Error("106 selected")
	}
}

// Runner patterns match the command being run, not words in its arguments.
func Test_a_runner_word_in_an_argument_is_not_a_runner(t *testing.T) {
	pids := pidsOf(fxFindings(zero(), fxPS))
	if hasPid(pids, 405) || hasPid(pids, 406) {
		t.Error("405 or 406 selected")
	}
	runner := NewPatterns(RunnerPatterns)
	for _, cmd := range []string{
		"bundle exec rspec spec/models", "ruby /Users/me/.gem/bin/rspec", "env RAILS_ENV=test bin/rails test",
		"python3 -m pytest -q", "node --max-old-space-size=4096 node_modules/.bin/jest", "npx playwright test",
		"go test ./...", "/x/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing --headless",
		"puma 6.4 (tcp://0.0.0.0:3000)", "sh -c 'bundle exec rspec'",
		"node /r/node_modules/playwright/lib/common/process.js", "node /r/node_modules/@playwright/test/cli.js test",
		"node /r/node_modules/jest/bin/jest.js", "node /r/node_modules/vite/bin/vite.js",
	} {
		if !runner.Match(cmd) {
			t.Errorf("not a runner: %q", cmd)
		}
	}
	for _, cmd := range []string{"tail -f log/rspec.log", "/Users/me/rspec/tool --x", "node /r/node_modules/@playwright/mcp/cli.js",
		"ruby /Users/me/Code/jest/script.rb", "claude -p fix the rspec failures", "vim spec/rspec_helper.rb", "grep -r jest .",
		snap("bundle exec rspec")} {
		if runner.Match(cmd) {
			t.Errorf("a runner: %q", cmd)
		}
	}
}

func Test_a_headless_claude_under_a_shell_in_a_code_directory_is_still_reported(t *testing.T) {
	text := "1     0     1     0 12-00:00:00   ?? /sbin/launchd\n" +
		"740   1   740   501 05-00:00:00   ?? /bin/zsh /Users/me/Code\n" +
		"741 740   741   501 05-00:00:00   ?? /Users/me/.local/bin/claude -p x\n" +
		"750   1   750   501 05-00:00:00   ?? /usr/share/code/code --type=renderer\n" +
		"751 750   751   501 05-00:00:00   ?? /Users/me/.local/bin/claude -p y\n"
	assertEqual(t, []pidClass{{741, "headless-claude"}}, classesOf(fxClassifier(nil, text).Findings(map[int]string{})))
}

// --- runaway ----------------------------------------------------------------

// An agent session (10) whose Bash tool call (11) started read-only tools.
var runawayPS = "10     1    10   501 06-00:00:00 16/1 /Users/me/.local/bin/claude --dangerously-skip-permissions\n" +
	"11    10    11   501    06:00:00   ?? " + snap("grep -rn PATTERN -- bin config .claude") + "\n" +
	"12    11    11   501    06:00:00   ?? grep -rn PATTERN -- bin config .claude\n" +
	"13    11    11   501       29:59   ?? grep -rn PATTERN -- bin\n" +
	"14    11    11   501       40:00   ?? find . -name '*.log' -delete\n" +
	"15    11    11   501       40:00   ?? find / -name '*.log'\n" +
	"16    11    11   501       40:00   ?? ruby script.rb grep\n" +
	"17     1    17   501    02:00:00   ?? grep -rn PATTERN /\n" +
	"18    11    11   501       40:00   ?? /usr/bin/ls -laR /\n" +
	"19    11    11   501       40:00   ?? ls -la /\n" +
	"20    11    11   501       40:00   ?? sort -o out.txt in.txt\n" +
	"21    11    11   501       40:00   ?? sort -u in.txt\n" +
	"22    11    11   501       40:00   ?? find . -type f -exec rm {} ;\n" +
	"23    11    11   501       40:00   ?? /opt/homebrew/bin/rg -n PATTERN\n" +
	"24    11    11   501       40:00   ?? tail -f log/test.log\n" +
	"25    11    11   501    02:00:00   ?? wc -l big.txt\n" +
	"26    25    11   501    02:00:00   ?? ruby machine.rb report\n" +
	"27    11    27   502    02:00:00   ?? grep -rn PATTERN /\n" +
	"28     1    28   501    02:00:00   ?? grep --help-me-not\n"

func runaways(self int, older *int64) []int {
	c := NewClassifier(parsePS(runawayPS), fxUID, self, older, func(string) bool { return true }, fxTmpRoots)
	var out []int
	for _, f := range c.Findings(map[int]string{}) {
		if f.Class == "runaway" {
			out = append(out, f.Row.PID)
		}
	}
	return out
}

func Test_a_runaway_is_a_read_only_tool_under_claude_older_than_half_an_hour(t *testing.T) {
	// 12 grep; 15 find without a writing flag; 18 ls -R; 20/21: sort -o writes, sort -u reads; 23 rg; 25 wc
	assertEqual(t, []int{12, 15, 18, 21, 23, 25}, runaways(900, nil))
}

func Test_a_runaway_is_auto(t *testing.T) {
	k, _ := classNamed("runaway")
	assertEqual(t, int64(1800), k.MinAge)
	assertEqual(t, true, k.Auto)
	c := NewClassifier(parsePS(runawayPS), fxUID, 900, nil, func(string) bool { return true }, fxTmpRoots)
	for _, f := range c.Findings(map[int]string{}) {
		if f.Class == "runaway" && !f.Auto {
			t.Errorf("%d not auto", f.Row.PID)
		}
	}
}

func Test_a_runaway_is_never_a_writer_a_younger_process_another_users_or_one_without_a_claude_parent(t *testing.T) {
	found := runaways(900, nil)
	for _, pid := range []int{13, 14, 16, 17, 19, 20, 22, 24, 27, 28} {
		if hasPid(found, pid) {
			t.Errorf("%d is a runaway", pid)
		}
	}
}

func Test_a_runaway_never_matches_the_callers_ancestors(t *testing.T) {
	// 26 is this process: its parent wc (25) is a read-only tool under claude, but an ancestor.
	if hasPid(runaways(26, nil), 25) {
		t.Error("an ancestor")
	}
	if !hasPid(runaways(900, nil), 25) {
		t.Error("25 missing")
	}
}

func Test_older_than_moves_the_runaway_threshold(t *testing.T) {
	if !hasPid(runaways(900, zero()), 13) {
		t.Error("13 missing")
	}
}

func Test_read_only_tool_judges_find_ls_and_sort_by_their_arguments(t *testing.T) {
	for cmd, want := range map[string]bool{
		"/usr/bin/grep -r x .": true, "find . -name x": true, "find . -name x -execdir rm {} +": false,
		"find . -fprint out.txt": false, "ls --recursive": true, "ls -l": false, "sort --output=x y": false, "": false,
	} {
		if got := readOnlyTool(cmd); got != want {
			t.Errorf("readOnlyTool(%q) = %v", cmd, got)
		}
	}
}

func Test_status_counts_a_runaway_as_auto_reapable(t *testing.T) {
	c := NewClassifier(parsePS(runawayPS), fxUID, 900, nil, func(string) bool { return true }, fxTmpRoots)
	assertEqual(t, "load 3/12 · 6 auto-reapable, 1 to review · /machine:reap", statusLine(c.Findings(map[int]string{}), 2.6, 12))
}

// The README's examples.
func Test_an_exempt_pattern_needs_its_words_where_the_command_runs_them(t *testing.T) {
	assertEqual(t, true, NewPatterns([]string{"rspec --tag bench"}).Match("bundle exec rspec --tag bench"))
	assertEqual(t, false, NewPatterns([]string{"rspec --tag bench"}).Match("bundle exec rspec spec/x --tag bench"))
	assertEqual(t, false, NewPatterns([]string{"bench"}).Match("rspec spec/bench"))
}

func Test_a_blank_pattern_matches_nothing(t *testing.T) {
	assertEqual(t, false, NewPatterns([]string{"", "  "}).Match("ruby bin/rspec spec/models"))
	assertEqual(t, true, NewPatterns([]string{"", "rspec"}).Match("ruby bin/rspec spec/models"))
}
