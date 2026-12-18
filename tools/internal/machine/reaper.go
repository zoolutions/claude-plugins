package machine

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"syscall"
)

// Signals sends TERM and KILL and tells whether a pid or a group (a
// negative target) still runs. Kill returns syscall.ESRCH for a target that
// is gone and syscall.EPERM for one it may not signal.
type Signals interface {
	Kill(signal string, target int) error
	Alive(target int) (bool, error)
}

var signalNumbers = map[string]syscall.Signal{"TERM": syscall.SIGTERM, "KILL": syscall.SIGKILL, "INT": syscall.SIGINT, "HUP": syscall.SIGHUP}

// RealSignals are the machine's: kill(2), and `ps` for the zombie a
// signal-0 probe still finds.
type RealSignals struct {
	Platform string
	Runner   Runner
	// Probe is kill(target, 0); nil is the real one.
	Probe func(target int) error
}

func (s RealSignals) Kill(signal string, target int) error {
	return syscall.Kill(target, signalNumbers[signal])
}

// Alive: a zombie answers the probe but is dead, so ps decides. A target
// that may not be signalled is alive; one that is gone is not.
func (s RealSignals) Alive(target int) (bool, error) {
	probe := s.Probe
	if probe == nil {
		probe = func(t int) error { return syscall.Kill(t, 0) }
	}
	if err := probe(target); err != nil {
		switch {
		case errors.Is(err, syscall.ESRCH):
			return false, nil
		case errors.Is(err, syscall.EPERM):
			return true, nil
		}
		return false, err
	}
	if target > 0 {
		out, _ := s.Runner("ps", "-o", "stat=", "-p", strconv.Itoa(target))
		return running(out), nil
	}
	every := []string{"-e", "-o"}
	if s.Platform == "macos" {
		every = []string{"-axo"}
	}
	out, _ := s.Runner(append(append([]string{"ps"}, every...), "pgid=,stat=")...)
	for _, line := range lines(out) {
		f := fields(line)
		group, stat := "", ""
		if len(f) > 0 {
			group = f[0]
		}
		if len(f) > 1 {
			stat = f[1]
		}
		if toI(group) == int64(-target) && running(stat) {
			return true, nil
		}
	}
	return false, nil
}

func running(stat string) bool {
	stat = strip(stat)
	return stat != "" && stat[0] != 'Z'
}

// SelectTargets is Reaper.select: the auto classes, or the named ones.
func SelectTargets(findings []Finding, auto bool, classes []string) []Finding {
	var out []Finding
	for _, f := range findings {
		if auto && f.Auto {
			out = append(out, f)
		}
		if !auto {
			for _, c := range classes {
				if c == f.Class {
					out = append(out, f)
					break
				}
			}
		}
	}
	return out
}

// Reaper sends TERM to each target's process group (or the pid alone) and
// KILL after the grace period to what survives.
type Reaper struct {
	rows      []Row
	byPID     map[int]Row
	protected map[int]bool
	ownGroup  int
	knowsOwn  bool // the caller's own group is known (it is in the table)
	uid       int
	signals   Signals
	out       io.Writer
	clock     func() float64
	sleep     func(seconds float64)
}

const grace = 5.0

func NewReaper(rows []Row, self, uid int, signals Signals, out io.Writer, clock func() float64, sleep func(float64)) *Reaper {
	r := &Reaper{rows: rows, byPID: index(rows), uid: uid, signals: signals, out: out, clock: clock, sleep: sleep}
	r.protected = ancestors(r.byPID, self)
	if own, ok := r.byPID[self]; ok {
		r.ownGroup, r.knowsOwn = own.PGID, true
	}
	return r
}

type outcome int

const (
	sent outcome = iota
	killed
	gone
	denied
)

// Reap returns the pids it killed. An error is one kill(2) gave that is
// neither "gone" nor "not permitted".
func (r *Reaper) Reap(targets []Finding, dryRun bool) ([]int, error) {
	if dryRun {
		for _, f := range targets {
			fmt.Fprintf(r.out, "would kill %s\n", findingLine(f))
		}
		return nil, nil
	}
	pids := map[int]bool{}
	for _, f := range targets {
		pids[f.Row.PID] = true
	}
	type step struct {
		f      Finding
		to     int
		result outcome
	}
	steps := make([]step, 0, len(targets))
	var live []int
	for _, f := range targets {
		to := r.target(f.Row, pids)
		res, err := r.signal("TERM", to)
		if err != nil {
			return nil, err
		}
		steps = append(steps, step{f, to, res})
		if res == sent {
			live = append(live, to)
		}
	}
	// A group target survives while any member does.
	survivors, err := r.await(live)
	if err != nil {
		return nil, err
	}
	var done []int
	for _, s := range steps {
		res := s.result
		if survivors[s.to] {
			k, err := r.signal("KILL", s.to)
			if err != nil {
				return nil, err
			}
			res = gone
			if k == sent {
				res = killed
			}
		}
		fmt.Fprintln(r.out, outcomeLine(s.f, res))
		if res == sent || res == killed {
			done = append(done, s.f.Row.PID)
		}
	}
	return done, nil
}

// target is the group when every process in it is a target or a target's
// descendant (and it is neither PID 1's nor the caller's), else the pid.
func (r *Reaper) target(row Row, pids map[int]bool) int {
	whole := row.PGID > 1 && (!r.knowsOwn || row.PGID != r.ownGroup)
	if whole {
		for _, m := range r.rows {
			if m.PGID != row.PGID {
				continue
			}
			if m.UID != r.uid || r.protected[m.PID] || !(pids[m.PID] || lineage(r.byPID, m, func(p Row) bool { return pids[p.PID] })) {
				whole = false
				break
			}
		}
	}
	if whole {
		return -row.PGID
	}
	return row.PID
}

func (r *Reaper) signal(name string, target int) (outcome, error) {
	err := r.signals.Kill(name, target)
	switch {
	case err == nil:
		return sent, nil
	case errors.Is(err, syscall.ESRCH):
		return gone, nil
	case errors.Is(err, syscall.EPERM):
		return denied, nil
	}
	return 0, err
}

func (r *Reaper) await(targets []int) (map[int]bool, error) {
	deadline := r.clock() + grace
	for {
		var still []int
		for _, t := range targets {
			alive, err := r.signals.Alive(t)
			if err != nil {
				return nil, err
			}
			if alive {
				still = append(still, t)
			}
		}
		targets = still
		if len(targets) == 0 || r.clock() >= deadline {
			m := map[int]bool{}
			for _, t := range targets {
				m[t] = true
			}
			return m, nil
		}
		r.sleep(0.2)
	}
}

func outcomeLine(f Finding, res outcome) string {
	switch res {
	case sent:
		return "killed " + findingLine(f) + " (TERM)"
	case killed:
		return "killed " + findingLine(f) + " (KILL)"
	case gone:
		return "already gone: " + findingLine(f)
	}
	return "not permitted: " + findingLine(f)
}

func findingLine(f Finding) string {
	return fmt.Sprintf("%s %d %s %s", f.Class, f.Row.PID, age(f.Row.Age), truncate(f.Row.Command, reportWidth))
}
