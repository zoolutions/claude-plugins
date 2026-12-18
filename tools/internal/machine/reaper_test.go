package machine

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"testing"
)

func fxReaper(signals Signals, out *bytes.Buffer) *Reaper {
	clock := 0.0
	return NewReaper(fxRows(fxPS), fxSelf, fxUID, signals, out, func() float64 { return clock }, func(s float64) { clock += s })
}

func sortedPids(found []Finding) []int {
	p := pidsOf(found)
	sort.Ints(p)
	return p
}

func Test_auto_kills_only_orphans_and_stale_waits(t *testing.T) {
	assertEqual(t, []int{101, 105, 200, 204}, sortedPids(SelectTargets(fxFindings(nil, fxPS), true, nil)))
}

// The issue settled stale-wait as auto: a six-hour wait loop under a live
// (often idle) session is exactly the case it was written for.
func Test_a_stale_wait_is_auto_whether_or_not_its_session_is_alive(t *testing.T) {
	for _, f := range fxFindings(nil, fxPS) {
		if (f.Row.PID == 204 || f.Row.PID == 200) && !f.Auto {
			t.Errorf("%d not auto", f.Row.PID)
		}
	}
}

func Test_kill_selects_the_named_classes(t *testing.T) {
	assertEqual(t, []int{300, 402}, sortedPids(SelectTargets(fxFindings(nil, fxPS), false, []string{"idle-session", "gone-worktree"})))
}

func Test_term_goes_to_the_group_when_the_group_is_all_targets_and_kill_follows_for_survivors(t *testing.T) {
	signals := newFakeSignals(101, -200)
	var out bytes.Buffer
	if _, err := fxReaper(signals, &out).Reap(SelectTargets(fxFindings(nil, fxPS), true, nil), false); err != nil {
		t.Fatal(err)
	}
	// 101 shares group 50 with an unrelated live process: only the pid. 105
	// leads a group of its own; 200's group holds only its own child, and a
	// member of a group that outlives TERM gets KILL too.
	assertEqual(t, [][2]any{{"TERM", 101}, {"TERM", -105}, {"TERM", -200}, {"TERM", -204}, {"KILL", 101}, {"KILL", -200}}, signals.sent)
	if !regexp.MustCompile(`killed orphan 101 .*KILL`).MatchString(out.String()) || !strings.Contains(out.String(), "killed stale-wait 200 ") {
		t.Errorf("out %q", out.String())
	}
}

// Two findings in one group both report KILL when the group survives.
func Test_two_findings_in_one_surviving_group_both_report_kill(t *testing.T) {
	text := "1 0 1 0 12-00:00:00 ?? /sbin/launchd\n" +
		"710 1 710 501 05-00:00:00 ?? ruby a.rb\n" +
		"711 710 710 501 05-00:00:00 ?? ruby b.rb\n"
	rows := parsePS(text)
	c := NewClassifier(rows, fxUID, fxSelf, nil, notGone, fxTmpRoots)
	found := c.Findings(map[int]string{710: scratch, 711: scratch})
	assertEqual(t, []int{710}, pidsOf(found))
	found = append(found, Finding{Class: "orphan", Row: rows[2], Auto: true})
	signals := newFakeSignals(-710)
	var out bytes.Buffer
	clock := 0.0
	done, err := NewReaper(rows, fxSelf, fxUID, signals, &out, func() float64 { return clock }, func(s float64) { clock += s }).Reap(found, false)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, []int{710, 711}, done)
	assertEqual(t, 2, strings.Count(out.String(), "(KILL)"))
	assertEqual(t, [][2]any{{"TERM", -710}, {"TERM", -710}, {"KILL", -710}, {"KILL", -710}}, signals.sent)
}

func Test_the_grace_period_polls_every_fifth_of_a_second_for_five_seconds(t *testing.T) {
	signals := newFakeSignals(101)
	var out bytes.Buffer
	clock, sleeps := 0.0, 0
	r := NewReaper(fxRows(fxPS), fxSelf, fxUID, signals, &out, func() float64 { return clock }, func(s float64) { clock += s; sleeps++ })
	r.Reap(SelectTargets(fxFindings(nil, fxPS), true, nil), false)
	if sleeps < 24 || sleeps > 26 || clock < 5 {
		t.Errorf("slept %d times, clock %v", sleeps, clock)
	}
}

func Test_dry_run_signals_nothing_and_names_each_target(t *testing.T) {
	signals := newFakeSignals()
	var out bytes.Buffer
	fxReaper(signals, &out).Reap(SelectTargets(fxFindings(nil, fxPS), true, nil), true)
	assertEqual(t, 0, len(signals.sent))
	assertEqual(t, 4, countPrefix(out.String(), "would kill "))
}

func Test_an_already_gone_target_is_not_an_error(t *testing.T) {
	signals := newFakeSignals()
	signals.killErr = syscall.ESRCH
	var out bytes.Buffer
	if _, err := fxReaper(signals, &out).Reap(SelectTargets(fxFindings(nil, fxPS), true, nil), false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "already gone") {
		t.Errorf("out %q", out.String())
	}
	signals.killErr = syscall.EPERM
	out.Reset()
	fxReaper(signals, &out).Reap(SelectTargets(fxFindings(nil, fxPS), true, nil), false)
	assertEqual(t, 4, countPrefix(out.String(), "not permitted: "))
	signals.killErr = syscall.EINVAL
	if _, err := fxReaper(signals, &out).Reap(SelectTargets(fxFindings(nil, fxPS), true, nil), false); err == nil {
		t.Error("an unexpected kill error passes")
	}
}

func Test_a_zombie_is_not_alive(t *testing.T) {
	stat := map[string]string{"ps -o stat= -p 123": "Z+\n", "ps -o stat= -p 124": "S\n", "ps -axo pgid=,stat=": "  50 Z\n  51 S\n  50 Z+\n"}
	runner := func(argv ...string) (string, bool) { return stat[strings.Join(argv, " ")], true }
	probe := func(int) error { return nil }
	signals := RealSignals{Platform: "macos", Runner: runner, Probe: probe}
	for target, want := range map[int]bool{123: false, 124: true, -50: false, -51: true} {
		if got, _ := signals.Alive(target); got != want {
			t.Errorf("Alive(%d) = %v", target, got)
		}
	}
	linux := RealSignals{Platform: "linux", Probe: probe, Runner: func(argv ...string) (string, bool) {
		if strings.Join(argv, " ") == "ps -e -o pgid=,stat=" {
			return "51 S\n", true
		}
		return "", true
	}}
	if alive, _ := linux.Alive(-51); !alive {
		t.Error("linux group")
	}
	gone := RealSignals{Probe: func(int) error { return syscall.ESRCH }, Runner: func(...string) (string, bool) { panic("unused") }}
	if alive, _ := gone.Alive(123); alive {
		t.Error("gone")
	}
	denied := RealSignals{Probe: func(int) error { return syscall.EPERM }, Runner: func(...string) (string, bool) { panic("unused") }}
	if alive, _ := denied.Alive(123); !alive {
		t.Error("denied")
	}
	if _, err := (RealSignals{Probe: func(int) error { return fmt.Errorf("wrapped: %w", syscall.EINVAL) }}).Alive(1); err == nil {
		t.Error("another error passes")
	}
}
