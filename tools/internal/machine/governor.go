package machine

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// sameStart is how far apart two start times may be and still be one
// process: ps's etime is rounded, and `now` moves between runs.
const sameStart = 5

// Governor demotes test processes to background QoS, once each; the pids
// done are remembered with their start time in governed.json, so a reused
// pid is demoted again. A process that matches exempt, or carries
// --machine-normal-qos on its command line, is left alone.
type Governor struct {
	all       []Row
	rows      []Row // to demote
	exempt    []Row
	platform  string
	runner    Runner
	statePath string
	now       time.Time
	out       io.Writer
}

func NewGovernor(rows []Row, uid, self int, patterns, exempt []string, platform string, runner Runner, statePath string, now time.Time, out io.Writer) *Governor {
	g := &Governor{all: rows, platform: platform, runner: runner, statePath: statePath, now: now, out: out}
	protected := ancestors(index(rows), self)
	match, skip := NewPatterns(patterns), NewPatterns(exempt)
	for _, r := range rows {
		if r.PID <= 1 || r.UID != uid || protected[r.PID] || !match.Match(r.Command) {
			continue
		}
		if hasWord(r.Command, normalQoS) || skip.Match(r.Command) {
			g.exempt = append(g.exempt, r)
		} else {
			g.rows = append(g.rows, r)
		}
	}
	return g
}

func hasWord(command, word string) bool {
	for _, w := range fields(command) {
		if w == word {
			return true
		}
	}
	return false
}

// state is governed.json: pid → start time, in the file's key order.
type state struct {
	keys []string
	vals map[string]*jsonValue
}

func (s *state) has(k string) bool { _, ok := s.vals[k]; return ok }

func (s *state) del(k string) {
	if !s.has(k) {
		return
	}
	delete(s.vals, k)
	for i, key := range s.keys {
		if key == k {
			s.keys = append(s.keys[:i], s.keys[i+1:]...)
			break
		}
	}
}

func (s *state) set(k string, v int64) {
	if !s.has(k) {
		s.keys = append(s.keys, k)
	}
	raw := strconv.FormatInt(v, 10)
	s.vals[k] = &jsonValue{kind: 'n', raw: []byte(raw), num: float64(v)}
}

// Govern demotes what it has not demoted yet; with dryRun it says what it
// would do and writes nothing.
func (g *Governor) Govern(dryRun bool) error {
	st, err := g.live(g.read())
	if err != nil {
		return err
	}
	for _, r := range g.exempt {
		st.del(strconv.Itoa(r.PID))
		if dryRun {
			fmt.Fprintf(g.out, "exempt %d %s\n", r.PID, truncate(r.Command, reportWidth))
		}
	}
	for _, r := range g.rows {
		started := g.now.Unix() - r.Age
		key := strconv.Itoa(r.PID)
		if v, ok := st.vals[key]; ok {
			if v.kind != 'n' {
				return fmt.Errorf("undefined method '-' for the %s recorded for pid %s in %s", kindName(v), key, g.statePath)
			}
			if math.Abs(v.num-float64(started)) <= sameStart {
				continue
			}
		}
		if dryRun {
			fmt.Fprintf(g.out, "would demote %d %s\n", r.PID, truncate(r.Command, reportWidth))
			continue
		}
		// Recorded once the first command (taskpolicy, renice) succeeded:
		// renice never runs twice for one process, with or without ionice.
		first := false
		for i, argv := range g.commands(r.PID) {
			if _, ok := g.runner(argv...); i == 0 {
				first = ok
			}
		}
		if first {
			st.set(key, started)
			fmt.Fprintf(g.out, "demoted %d %s\n", r.PID, truncate(r.Command, reportWidth))
		}
	}
	if dryRun {
		return nil
	}
	return g.write(st)
}

func kindName(v *jsonValue) string {
	return map[byte]string{'s': "string", 'b': "boolean", '0': "null", 'a': "array", 'o': "object", 'n': "number"}[v.kind]
}

func (g *Governor) commands(pid int) [][]string {
	p := strconv.Itoa(pid)
	if g.platform == "macos" {
		return [][]string{{"taskpolicy", "-b", "-p", p}}
	}
	return [][]string{{"renice", "-n", "10", "-p", p}, {"ionice", "-c3", "-p", p}}
}

// live keeps only the pids still running with the start time recorded.
func (g *Governor) live(s *state) (*state, error) {
	started := map[string]int64{}
	for _, r := range g.all {
		started[strconv.Itoa(r.PID)] = g.now.Unix() - r.Age
	}
	out := &state{vals: map[string]*jsonValue{}}
	for _, k := range s.keys {
		v := s.vals[k]
		st, running := started[k]
		if !running {
			continue
		}
		at, ok := v.toI()
		if !ok {
			return nil, fmt.Errorf("undefined method 'to_i' for the %s recorded for pid %s in %s", kindName(v), k, g.statePath)
		}
		if d := st - at; d <= sameStart && d >= -sameStart {
			out.keys = append(out.keys, k)
			out.vals[k] = v
		}
	}
	return out, nil
}

// read is the state file, or none when it is missing, unreadable, not
// JSON or not an object.
func (g *Governor) read() *state {
	empty := &state{vals: map[string]*jsonValue{}}
	data, err := os.ReadFile(g.statePath)
	if err != nil {
		return empty
	}
	v, err := parseJSON(data)
	if err != nil || v.kind != 'o' {
		return empty
	}
	return &state{keys: v.keys, vals: v.fields}
}

func (g *Governor) write(s *state) error {
	if err := os.MkdirAll(filepath.Dir(g.statePath), 0o777); err != nil {
		return err
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range s.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(jsonString(k) + ":")
		b.Write(s.vals[k].raw)
	}
	b.WriteByte('}')
	return os.WriteFile(g.statePath, b.Bytes(), 0o666)
}

// configList is a list of strings from <configDir>/machine/config.json, or
// the fallback when the file is missing, unreadable, not JSON, not an
// object, or its key is not an array of strings. [] is a list.
func configList(configDir, key string, fallback []string) []string {
	data, err := os.ReadFile(fileJoin(configDir, "machine", "config.json"))
	if err != nil {
		return fallback
	}
	v, err := parseJSON(data)
	if err != nil || v.kind != 'o' {
		return fallback
	}
	list, ok := v.fields[key]
	if !ok || list.kind != 'a' {
		return fallback
	}
	out := []string{}
	for _, item := range list.items {
		if item.kind != 's' {
			return fallback
		}
		out = append(out, item.str)
	}
	return out
}
