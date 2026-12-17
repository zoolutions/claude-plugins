package machine

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func Test_etime_reads_every_ps_shape(t *testing.T) {
	for text, want := range map[string]int64{"00:05": 5, "30:00": 1800, "03:00:00": 3 * 3600, "02-01:01:01": 2*86400 + 3661, "08:09": 8*60 + 9, "05:": 5} {
		if got := parseEtime(text); got != want {
			t.Errorf("parseEtime(%q) = %d, want %d", text, got, want)
		}
	}
}

func Test_a_row_keeps_a_command_with_spaces_and_knows_whether_it_has_a_terminal(t *testing.T) {
	rows := index(fxRows(fxPS))
	row := rows[401]
	assertEqual(t, 410, row.PPID)
	assertEqual(t, int64(2*86400), row.Age)
	if !regexp.MustCompile(`Application Support.*stream-json\z`).MatchString(row.Command) {
		t.Errorf("command %q", row.Command)
	}
	if row.HasTTY() || !rows[402].HasTTY() {
		t.Error("tty")
	}
}

// Ruby's \s and split(" ") are ASCII: a no-break space inside a command is
// part of a word, and \v separates.
func Test_a_row_splits_on_ascii_whitespace_only(t *testing.T) {
	rows := fxRows("7 1 7 501 01:00 ?? ruby caf\u00e9\u00a0bar.rb  --x\n8\v1 8 501 01:00 ?? sh\n9 1 9\n")
	if len(rows) != 2 {
		t.Fatalf("rows %#v", rows)
	}
	assertEqual(t, "ruby caf\u00e9\u00a0bar.rb  --x", rows[0].Command)
	assertEqual(t, 1, rows[1].PPID)
	assertEqual(t, []string{"ruby", "caf\u00e9\u00a0bar.rb"}, fields("ruby caf\u00e9\u00a0bar.rb"))
}

func Test_the_table_reads_ps_and_lsof_on_macos(t *testing.T) {
	var calls [][]string
	runner := func(argv ...string) (string, bool) {
		calls = append(calls, argv)
		if argv[0] == "ps" {
			return fxPS, true
		}
		return "p101\nfcwd\nn" + scratch + "\np105\nfcwd\nn" + worktree3 + "\n", false
	}
	table := ProcessTable{Platform: "macos", Runner: runner}
	assertEqual(t, len(strings.Split(strings.TrimSpace(fxPS), "\n")), len(table.Rows()))
	assertEqual(t, map[int]string{101: scratch, 105: worktree3}, table.Cwds([]int{101, 105}))
	assertEqual(t, []string{"ps", "-axww", "-o", "pid=,ppid=,pgid=,uid=,etime=,tdev=,command="}, calls[0])
	assertEqual(t, []string{"lsof", "-a", "-n", "-P", "-w", "-b", "-O", "-d", "cwd", "-Fpn", "-p", "101,105"}, calls[1])
	assertEqual(t, map[int]string{}, table.Cwds(nil))
	assertEqual(t, 2, len(calls))
}

func Test_the_table_reads_proc_on_linux_and_marks_a_deleted_directory(t *testing.T) {
	links := map[string]string{"/proc/7/cwd": "/home/me/app", "/proc/8/cwd": "/home/me/repo/.claude/worktrees/x (deleted)"}
	table := ProcessTable{Platform: "linux", Runner: func(...string) (string, bool) { return "", true },
		Readlink: func(path string) (string, error) {
			if l, ok := links[path]; ok {
				return l, nil
			}
			return "", os.ErrNotExist
		}}
	assertEqual(t, map[int]string{7: "/home/me/app", 8: "/home/me/repo/.claude/worktrees/x"}, table.Cwds([]int{7, 8, 9}))
}

func Test_linux_asks_ps_for_the_tty_column(t *testing.T) {
	r := &recorder{}
	ProcessTable{Platform: "linux", Runner: r.run}.Rows()
	assertEqual(t, []string{"ps", "-e", "-ww", "-o", "pid=,ppid=,pgid=,uid=,etime=,tty=,command="}, r.calls[0])
}

// lsof exits 1 when one of the pids it was given has exited, and still
// prints the others.
func Test_capture_keeps_the_output_of_a_command_that_fails(t *testing.T) {
	out, ok := RealRunner("sh", "-c", "echo p1; exit 1")
	assertEqual(t, "p1\n", out)
	assertEqual(t, false, ok)
	out, ok = RealRunner("/nonexistent/command")
	assertEqual(t, "", out)
	assertEqual(t, false, ok)
	out, ok = RealRunner("sh", "-c", "printf x")
	if out != "x" || !ok {
		t.Errorf("a command that succeeds: %q %v", out, ok)
	}
}

func Test_the_ruby_helpers(t *testing.T) {
	assertEqual(t, []string{"1", "2", "3 4  5"}, splitN("  1 2\t3 4  5\n", 3))
	assertEqual(t, "a", strip("\x00 a\v\n"))
	assertEqual(t, "x", chomp("x\r\n"))
	assertEqual(t, "", basename(""))
	assertEqual(t, "/", basename("//"))
	assertEqual(t, "b", basename("a/b/"))
	for in, want := range map[string]int64{" 12": 12, "1_0": 10, "1__0": 1, "-3x": -3, "+-3": 0, "0x1A": 0, "08": 8, "\v12": 12, "_1": 0} {
		if got := toI(in); got != want {
			t.Errorf("toI(%q) = %d, want %d", in, got, want)
		}
	}
	for in, want := range map[string]float64{" 12abc": 12, "1_000.5": 1000.5, "_1": 0, "1__0": 1, "0x10": 0, ".5": 0.5, "5.": 5, "1e": 1, "1e+": 1, "250.0": 250} {
		if got := toF(in); got != want {
			t.Errorf("toF(%q) = %v, want %v", in, got, want)
		}
	}
	for in, want := range map[float64]string{87.8: "87.8", 90: "90.0", 1e16: "1.0e+16", 1e15: "1.0e+15", 999999999999999: "999999999999999.0",
		0.0001: "0.0001", 5e15: "5.0e+15", 9.5e14: "950000000000000.0", 999999999999999.9: "999999999999999.9", 0.00009999: "9.999e-05", 0.00001: "1.0e-05", 9.9e-5: "9.9e-05", 123456789012345.6: "123456789012345.6", 1e100: "1.0e+100", 2.5e-10: "2.5e-10"} {
		if got := floatString(in); got != want {
			t.Errorf("floatString(%v) = %q, want %q", in, got, want)
		}
	}
	assertEqual(t, 1.01, roundHalfUp(1.005, 2))
	assertEqual(t, 2.68, roundHalfUp(2.675, 2))
	assertEqual(t, 87.8, roundHalfUp((250+90.5+10+0.5)/4, 1))
	assertEqual(t, int64(3), roundInt(2.5))
	assertEqual(t, int64(-3), roundInt(-2.5))
	assertEqual(t, 0.30000000000000004, sum([]float64{0.1, 0.2}))
	assertEqual(t, 1.0, sum([]float64{0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1, 0.1}))
	assertEqual(t, `"\u0000\b\t\n\u000b\f\r\u001f/ é\u2028\"\\"`, strings.Replace(jsonString("\x00\b\t\n\v\f\r\x1f/ é\u2028\"\\"), "\u2028", `\u2028`, 1))
}

func Test_the_ported_regexps_pin_their_ruby_meaning(t *testing.T) {
	cases := []struct {
		re   *regexp.Regexp
		in   string
		want bool
	}{
		{systemDaemon, "/usr/lib/systemd/systemd-tmpfiles", true},
		{systemDaemon, "/lib/systemd/x", true},
		{systemDaemon, "/Users/me/Library/Helpers/sync-agent", true},
		{systemDaemon, "/Users/a b/Library/x", false},
		{systemDaemon, "/opt/x.xpc/y", true},
		{systemDaemon, "/opt/homebrew/bin/tmux", false},
		{keep, "tmux", true}, {keep, "mysqld", true}, {keep, "tmux2", false}, {keep, "mysqld\n", false},
		{launcher, "bun", true}, {launcher, "bunx", true}, {launcher, "bun bunx", false}, {launcher, "python3.12", true}, {launcher, "nodejs", false},
		{interpreter, "Python", true}, {interpreter, "python3", true}, {interpreter, "pythonx", false},
		{ide, "code", true}, {ide, "vscode", false},
		{claude, "/Users/me/.local/bin/claude --resume", true},
		{claude, "claude", true},
		{claude, "claude\v-p", true},
		{claude, "claudex", false},
		{claude, "/x/claude-code/2.1.0/claude -p", true},
		{claude, "node /x/@anthropic-ai/claude-code/cli.mjs", true},
		{claude, "grep claude", false},
		{wait, "x;sleep 5", true}, {wait, "until\vfoo", true}, {wait, "xsleep 5", false}, {wait, "sleep", false},
		{subreaper, "/usr/lib/systemd/systemd --user", true}, {subreaper, "systemd --system", false},
	}
	for _, c := range cases {
		if got := c.re.MatchString(c.in); got != c.want {
			t.Errorf("%s on %q = %v, want %v", c.re, c.in, got, c.want)
		}
	}
	m := evalBody.FindStringSubmatch("x eval 'a' b 'c\nd' && e")
	assertEqual(t, "a' b 'c\nd", m[1])
}
