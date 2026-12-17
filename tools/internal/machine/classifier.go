package machine

import (
	"regexp"
	"strconv"
	"strings"
)

// Finding is one process in one class; Cwd is "" with HasCwd false when
// its working directory is unknown. Auto: killed by `reap --auto`.
type Finding struct {
	Class  string
	Row    Row
	Cwd    string
	HasCwd bool
	Auto   bool
}

// tmpRoots is where Claude's scratchpads live: <root>/claude-<uid>/. Without
// TMPDIR (a launchd job) the system's per-user temp dir stands in; each
// gets its /private twin, and duplicates go.
func tmpRoots(tmpdir, systmp string) []string {
	roots := []string{"/tmp", "/private/tmp"}
	for _, path := range []string{tmpdir, systmp} {
		dir := strings.TrimSuffix(path, "/")
		if dir == "" {
			continue
		}
		twin := "/private" + dir
		if strings.HasPrefix(dir, "/private/") {
			twin = strings.Replace(dir, "/private", "", 1)
		}
		roots = append(roots, dir, twin)
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range roots {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// index is the pid → row map of a table.
func index(rows []Row) map[int]Row {
	m := make(map[int]Row, len(rows))
	for _, r := range rows {
		m[r.PID] = r
	}
	return m
}

// ancestors is the chain from self up to (not including) PID 1: the pids a
// process must never be.
func ancestors(byPID map[int]Row, self int) map[int]bool {
	chain := map[int]bool{}
	pid := self
	for pid > 1 && !chain[pid] {
		chain[pid] = true
		r, ok := byPID[pid]
		if !ok {
			break
		}
		pid = r.PPID
	}
	return chain
}

// lineage calls f with each parent of row up the table, nearest first,
// until f returns true (then lineage does too) or the chain ends.
func lineage(byPID map[int]Row, row Row, f func(parent Row) bool) bool {
	seen := map[int]bool{}
	pid := row.PPID
	for pid > 1 && !seen[pid] {
		parent, ok := byPID[pid]
		if !ok {
			break
		}
		seen[pid] = true
		if f(parent) {
			return true
		}
		pid = parent.PPID
	}
	return false
}

// Classifier puts each process in at most one class.
type Classifier struct {
	byPID     map[int]Row
	rows      []Row
	uid       int
	tmpRoots  func() []string
	scratch   *regexp.Regexp
	olderThan *int64
	dirExists func(string) bool
	runner    Patterns
}

// NewClassifier drops PID 1, other users' processes, the caller's
// ancestors and system daemons. tmpRoots is read on the first scratchpad
// test, not before.
func NewClassifier(rows []Row, uid, self int, olderThan *int64, dirExists func(string) bool, tmpRoots func() []string) *Classifier {
	c := &Classifier{byPID: index(rows), uid: uid, tmpRoots: tmpRoots, olderThan: olderThan, dirExists: dirExists,
		runner: NewPatterns(RunnerPatterns)}
	protected := ancestors(c.byPID, self)
	for _, r := range rows {
		if r.PID <= 1 || r.UID != uid || protected[r.PID] || c.daemon(r) {
			continue
		}
		c.rows = append(c.rows, r)
	}
	return c
}

// CwdPids are the processes whose class needs a working directory.
func (c *Classifier) CwdPids() []int {
	var pids []int
	for _, r := range c.rows {
		if c.orphanCandidate(r) || c.runner.Match(r.Command) {
			pids = append(pids, r.PID)
		}
	}
	return pids
}

// Findings keep the table's order.
func (c *Classifier) Findings(cwds map[int]string) []Finding {
	var found []Finding
	for _, r := range c.rows {
		cwd, has := cwds[r.PID]
		for _, k := range Classes {
			if c.old(r, k) && c.is(k.Name, r, cwd, has) {
				found = append(found, Finding{Class: k.Name, Row: r, Cwd: cwd, HasCwd: has, Auto: k.Auto})
				break
			}
		}
	}
	return found
}

func (c *Classifier) is(class string, r Row, cwd string, has bool) bool {
	switch class {
	case "orphan":
		return c.reparented(r) && has && (c.scratchpad().MatchString(cwd) || strings.Contains(cwd, worktree))
	case "stale-wait":
		if !strings.Contains(r.Command, snapshot) {
			return false
		}
		body := r.Command
		if m := evalBody.FindStringSubmatch(r.Command); m != nil {
			body = m[1]
		}
		return wait.MatchString(body)
	case "runaway":
		// A read-only tool an agent's tool call started and never ended.
		return readOnlyTool(r.Command) && lineage(c.byPID, r, func(p Row) bool { return claude.MatchString(p.Command) })
	case "gone-worktree":
		return has && c.runner.Match(r.Command) && !c.dirExists(cwd)
	case "headless-claude":
		if r.HasTTY() || !claude.MatchString(r.Command) {
			return false
		}
		return !lineage(c.byPID, r, c.app)
	default: // idle-session
		return r.HasTTY() && claude.MatchString(r.Command)
	}
}

func (c *Classifier) scratchpad() *regexp.Regexp {
	if c.scratch == nil {
		var quoted []string
		for _, root := range c.tmpRoots() {
			quoted = append(quoted, regexp.QuoteMeta(root))
		}
		c.scratch = regexp.MustCompile(`\A(?:` + strings.Join(quoted, "|") + `)/claude-` + strconv.Itoa(c.uid) + `(?:/|\z)`)
	}
	return c.scratch
}

// daemon: a reparented process run from a system or app location. A runner
// or a claude CLI never is, wherever it is installed.
func (c *Classifier) daemon(r Row) bool {
	if !c.reparented(r) {
		return false
	}
	if claude.MatchString(r.Command) || c.runner.Match(r.Command) {
		return false
	}
	if keep.MatchString(executableName(r.Command)) {
		return true
	}
	executable := head(r.Command)
	last := executable[strings.LastIndexByte(executable, '/')+1:]
	if f := fields(last); len(f) > 0 && interpreter.MatchString(f[0]) {
		return false
	}
	return systemDaemon.MatchString(executable)
}

// reparented: under PID 1, or under a Linux session's subreaper.
func (c *Classifier) reparented(r Row) bool {
	if r.PPID == 1 {
		return true
	}
	parent, ok := c.byPID[r.PPID]
	return ok && subreaper.MatchString(parent.Command)
}

func (c *Classifier) app(r Row) bool {
	return strings.Contains(head(r.Command), ".app/Contents/MacOS/") || ide.MatchString(executableName(r.Command))
}

func (c *Classifier) old(r Row, k Class) bool {
	if c.olderThan != nil {
		return r.Age >= *c.olderThan
	}
	return r.Age >= k.MinAge
}

func (c *Classifier) orphanCandidate(r Row) bool {
	k, _ := classNamed("orphan")
	return c.reparented(r) && c.old(r, k)
}
