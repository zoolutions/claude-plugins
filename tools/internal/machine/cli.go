package machine

import (
	"errors"
	"fmt"
	"io"
	"math/big"
	"strings"
	"time"
)

// Context is everything a command takes from the machine; tests fill it
// with fakes, the binary with Default.
type Context struct {
	Table     Table
	UID       int
	SelfPID   int
	Platform  string // "macos" or "linux"
	Signals   Signals
	Runner    Runner
	StateDir  string // governed.json
	ConfigDir string // machine/config.json under it
	LogDir    string // load.jsonl
	Now       time.Time
	Out, Err  io.Writer
	Load      func() (float64, error)
	Cores     int
	DirExists func(path string) bool
	ReadFile  func(path string) (string, error)
	Sleep     func(seconds float64)
	Clock     func() float64 // monotonic seconds
	TmpRoots  func() []string
	TTY       func() bool
}

// Usage is machine.rb's, which names the script: stderr may differ, and
// this keeps the commands' own words.
const Usage = "usage: machine.rb report [--json] [--older-than AGE] | reap (--auto | --kill CLASS...) [--dry-run] " +
	"[--older-than AGE] [--notify] | govern [--dry-run] | status | " +
	"run [--timeout DUR] [--max-mem SIZE] -- COMMAND [ARGS...] | " +
	"log [--cpu PERCENT] [--keep MB] | log --show [--since DUR]"

// Commands are the words machine-tools takes, in usage order.
// worktrees is internal/cleanup's, with its own command line: the binary
// routes it there before Main, and Usage stays machine.rb's.
var Commands = []string{"report", "reap", "govern", "status", "run", "log", "worktrees"}

var flagsOf = map[string][]string{
	"report": {"json", "older-than"},
	"reap":   {"auto", "kill", "dry-run", "older-than", "notify"},
	"govern": {"dry-run"},
	"log":    {"cpu", "keep", "show", "since"},
}

// options is what the shared parser found, in the order first given.
type options struct {
	order     []string
	json      bool
	auto      bool
	classes   []*string
	dryRun    bool
	olderThan *big.Int
	notify    bool
	cpu       *float64
	keep      *int64
	show      bool
	since     *big.Int
	rest      []string
}

func (o *options) seen(name string) {
	for _, n := range o.order {
		if n == name {
			return
		}
	}
	o.order = append(o.order, name)
}

func (o *options) anyClass() bool {
	for _, c := range o.classes {
		if c != nil {
			return true
		}
	}
	return false
}

func parseOptions(args []string) (*options, error) {
	o := &options{}
	p := &optParser{switches: []switchSpec{
		{name: "json"},
		{name: "auto"},
		{name: "kill", arg: "CLASS", kind: requiredArg, accept: acceptArray},
		{name: "dry-run"},
		{name: "older-than", arg: "AGE", kind: requiredArg},
		{name: "notify"},
		{name: "cpu", arg: "PERCENT", kind: requiredArg, accept: acceptFloat},
		{name: "keep", arg: "MB", kind: requiredArg, accept: acceptInteger},
		{name: "show"},
		{name: "since", arg: "DUR", kind: requiredArg},
	}}
	p.set = func(name string, v optValue) error {
		switch name {
		case "json":
			o.json = true
		case "auto":
			o.auto = true
		case "kill":
			o.classes = append(o.classes, v.list...)
			return nil // --kill lands in classes, not among the flags
		case "dry-run":
			o.dryRun = true
		case "older-than":
			d, err := duration(v.str)
			if err != nil {
				return &parseError{err.Error()}
			}
			o.olderThan = d
		case "notify":
			o.notify = true
		case "cpu":
			f := v.float
			o.cpu = &f
		case "keep":
			n := v.int
			o.keep = &n
		case "show":
			o.show = true
		case "since":
			d, err := duration(v.str)
			if err != nil {
				return &parseError{err.Error()}
			}
			o.since = d
		}
		o.seen(name)
		return nil
	}
	rest, err := p.parse(args)
	if err != nil {
		return nil, err
	}
	// Bare words after --kill are more classes.
	if o.anyClass() {
		for _, r := range rest {
			r := r
			o.classes = append(o.classes, &r)
		}
		rest = nil
	}
	o.rest = rest
	return o, nil
}

// Main is machine.rb's main: the exit code of one command.
func Main(args []string, ctx *Context) (code int) {
	command, rest := "", args
	hasCommand := len(args) > 0
	if hasCommand {
		command, rest = args[0], args[1:]
	}
	defer func() {
		if r := recover(); r != nil {
			if command == "status" {
				fmt.Fprintf(ctx.Err, "machine: status: %v\n", r)
				code = 0
				return
			}
			fmt.Fprintf(ctx.Err, "machine: %v\n", r)
			code = 1
		}
	}()
	if command == "status" {
		return status(ctx)
	}
	err := dispatch(ctx, command, hasCommand, rest, &code)
	var pe *parseError
	var ee *exitError
	switch {
	case err == nil:
		return code
	case errors.As(err, &ee):
		io.WriteString(ctx.Out, ee.stdout)
		io.WriteString(ctx.Err, ee.stderr)
		return ee.code
	case errors.As(err, &pe):
		fmt.Fprintf(ctx.Err, "machine: %s\n%s\n", pe.msg, Usage)
		return 2
	}
	fmt.Fprintf(ctx.Err, "machine: %s\n", err)
	return 1
}

func dispatch(ctx *Context, command string, hasCommand bool, args []string, code *int) error {
	if command == "run" {
		c, err := supervise(ctx, args)
		*code = c
		return err
	}
	o, err := parseOptions(args)
	if err != nil {
		return err
	}
	if len(o.rest) > 0 {
		return &parseError{"invalid argument: " + strings.Join(o.rest, " ")}
	}
	allowed := map[string]bool{}
	for _, f := range flagsOf[command] {
		allowed[f] = true
	}
	extra := []string{}
	for _, f := range o.order {
		if !allowed[f] {
			extra = append(extra, f)
		}
	}
	if o.anyClass() && !allowed["kill"] {
		extra = append(extra, "kill")
	}
	if len(extra) > 0 {
		return &parseError{fmt.Sprintf("%s takes no --%s", command, extra[0])}
	}
	switch command {
	case "report":
		return report(ctx, o)
	case "reap":
		return reap(ctx, o)
	case "govern":
		return govern(ctx, o)
	case "log":
		return logCommand(ctx, o)
	}
	if !hasCommand {
		return &parseError{"invalid argument: "}
	}
	return &parseError{"invalid argument: " + command}
}

func olderThan(o *options) *int64 {
	if o.olderThan == nil {
		return nil
	}
	v := bigClamp(o.olderThan)
	return &v
}

func findingsOf(ctx *Context, rows []Row, older *int64) []Finding {
	c := NewClassifier(rows, ctx.UID, ctx.SelfPID, older, ctx.DirExists, ctx.TmpRoots)
	return c.Findings(ctx.Table.Cwds(c.CwdPids()))
}

// statusLine is the one line for a SessionStart hook, "" when clean.
func statusLine(findings []Finding, load float64, cores int) string {
	if len(findings) == 0 {
		return ""
	}
	auto := 0
	for _, f := range findings {
		if f.Auto {
			auto++
		}
	}
	review := len(findings) - auto
	var counts []string
	if auto > 0 {
		counts = append(counts, fmt.Sprintf("%d auto-reapable", auto))
	}
	if review > 0 {
		counts = append(counts, fmt.Sprintf("%d to review", review))
	}
	return fmt.Sprintf("load %d/%d · %s · /machine:reap", roundInt(load), cores, strings.Join(counts, ", "))
}

// currentStatus is the status line, "" when clean or when the table cannot
// be read (said on stderr). except: pids just killed, which ps may still
// list for a moment.
func currentStatus(ctx *Context, except []int) (line string) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(ctx.Err, "machine: status: %v\n", r)
			line = ""
		}
	}()
	skip := map[int]bool{}
	for _, p := range except {
		skip[p] = true
	}
	var found []Finding
	for _, f := range findingsOf(ctx, ctx.Table.Rows(), nil) {
		if !skip[f.Row.PID] {
			found = append(found, f)
		}
	}
	load, err := ctx.Load()
	if err != nil {
		fmt.Fprintf(ctx.Err, "machine: status: %s\n", err)
		return ""
	}
	return statusLine(found, load, ctx.Cores)
}

func status(ctx *Context) int {
	if line := currentStatus(ctx, nil); line != "" {
		fmt.Fprintln(ctx.Out, line)
	}
	return 0
}

func report(ctx *Context, o *options) error {
	found := findingsOf(ctx, ctx.Table.Rows(), olderThan(o))
	if o.json {
		io.WriteString(ctx.Out, reportJSON(found)+"\n")
		return nil
	}
	if len(found) == 0 {
		fmt.Fprintln(ctx.Out, "nothing to reap")
		return nil
	}
	for _, f := range found {
		cwd := "-"
		if f.HasCwd {
			cwd = f.Cwd
		}
		fmt.Fprintf(ctx.Out, "%-15s %7d %4s  %s  %s\n", f.Class, f.Row.PID, age(f.Row.Age), cwd, truncate(f.Row.Command, reportWidth))
	}
	return nil
}

// reportJSON is JSON.pretty_generate of the findings: two-space indent,
// keys class, auto, pid, ppid, age_seconds, cwd, command; [] when empty.
func reportJSON(found []Finding) string {
	if len(found) == 0 {
		return "[]"
	}
	var b strings.Builder
	b.WriteString("[\n")
	for i, f := range found {
		cwd := "null"
		if f.HasCwd {
			cwd = jsonString(f.Cwd)
		}
		fmt.Fprintf(&b, "  {\n    \"class\": %s,\n    \"auto\": %t,\n    \"pid\": %d,\n    \"ppid\": %d,\n    \"age_seconds\": %d,\n    \"cwd\": %s,\n    \"command\": %s\n  }",
			jsonString(f.Class), f.Auto, f.Row.PID, f.Row.PPID, f.Row.Age, cwd, jsonString(f.Row.Command))
		if i < len(found)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("]")
	return b.String()
}

func reap(ctx *Context, o *options) error {
	// An empty list element is nil in Ruby: listed among the unknown (", bogus")
	// but never unknown by itself.
	var unknown []string
	var classes []string
	named := false
	for _, c := range o.classes {
		if c == nil {
			unknown = append(unknown, "")
			continue
		}
		if _, ok := classNamed(*c); !ok {
			unknown = append(unknown, *c)
			named = true
		}
		classes = append(classes, *c)
	}
	if named {
		names := make([]string, len(Classes))
		for i, c := range Classes {
			names[i] = c.Name
		}
		return &parseError{fmt.Sprintf("unknown class: %s (classes: %s)", strings.Join(unknown, ", "), strings.Join(names, ", "))}
	}
	if !o.auto && !o.anyClass() {
		return &parseError{"reap needs --auto or --kill CLASS"}
	}
	if o.auto && o.anyClass() {
		return &parseError{"reap takes --auto or --kill CLASS, not both"}
	}
	rows := ctx.Table.Rows()
	targets := SelectTargets(findingsOf(ctx, rows, olderThan(o)), o.auto, classes)
	done, err := NewReaper(rows, ctx.SelfPID, ctx.UID, ctx.Signals, ctx.Out, ctx.Clock, ctx.Sleep).Reap(targets, o.dryRun)
	if err != nil {
		return err
	}
	if o.notify && !o.dryRun {
		if message := notification(len(done), currentStatus(ctx, done)); message != "" {
			notify(ctx, message)
		}
	}
	return nil
}

// notification is what the scheduled reap tells the desktop; "" when it
// killed nothing and nothing is left.
func notification(killed int, left string) string {
	if killed == 0 && left == "" {
		return ""
	}
	if left == "" {
		left = "nothing left"
	}
	return fmt.Sprintf("killed %d · %s", killed, left)
}

func notify(ctx *Context, message string) {
	if ctx.Platform == "macos" {
		text := strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(message)
		ctx.Runner("osascript", "-e", `display notification "`+text+`" with title "machine:reap"`)
		return
	}
	ctx.Runner("notify-send", "machine:reap", message)
}

func govern(ctx *Context, o *options) error {
	patterns := configList(ctx.ConfigDir, "govern_patterns", GovernPatterns)
	exempt := configList(ctx.ConfigDir, "govern_exempt", []string{})
	return NewGovernor(ctx.Table.Rows(), ctx.UID, ctx.SelfPID, patterns, exempt, ctx.Platform, ctx.Runner,
		fileJoin(ctx.StateDir, "governed.json"), ctx.Now, ctx.Out).Govern(o.dryRun)
}

func logCommand(ctx *Context, o *options) error {
	if o.show {
		if o.cpu != nil || o.keep != nil {
			flag := "cpu"
			for _, f := range o.order {
				if f == "cpu" || f == "keep" {
					flag = f
					break
				}
			}
			return &parseError{"log --show takes no --" + flag}
		}
		since := big.NewInt(logSince)
		if o.since != nil {
			since = o.since
		}
		sec := new(big.Int).Sub(big.NewInt(ctx.Now.Unix()), since)
		cutoff := time.Unix(bigClamp(sec), int64(ctx.Now.Nanosecond()))
		text, err := logSummary(readLog(ctx.LogDir, cutoff), bigAge(since))
		if err != nil {
			return err
		}
		fmt.Fprintln(ctx.Out, text)
		return nil
	}
	if o.since != nil {
		return &parseError{"log takes --since only with --show"}
	}
	limit := logCPU
	if o.cpu != nil {
		limit = *o.cpu
	}
	keep := int64(logKeepMB)
	if o.keep != nil {
		keep = *o.keep
	}
	if !(limit >= 0 && limit <= 100) {
		return &parseError{"--cpu is a percentage from 0 to 100"}
	}
	if keep < 1 {
		return &parseError{"--keep is a size in MB, at least 1"}
	}
	sampler := Sampler{Platform: ctx.Platform, Runner: ctx.Runner, ReadFile: ctx.ReadFile, Sleep: ctx.Sleep, Cores: ctx.Cores}
	sample := sampler.Sample()
	if !sample.Busy(limit) {
		return nil
	}
	var procs []Proc
	for _, p := range sample.Procs {
		if p.PID != ctx.SelfPID {
			procs = append(procs, p)
		}
	}
	sample.Procs = procs
	top := sample.Top()
	pids := make([]int, len(top))
	for i, p := range top {
		pids[i] = p.PID
	}
	cwds := safeCwds(ctx, pids)
	return appendLog(ctx.LogDir, logEntry(sample, top, cwds, ctx.Now), keep)
}

func safeCwds(ctx *Context, pids []int) (m map[int]string) {
	defer func() {
		if recover() != nil {
			m = map[int]string{}
		}
	}()
	return ctx.Table.Cwds(pids)
}

// supervise is `run`: what follows "--" is the command, verbatim.
func supervise(ctx *Context, args []string) (int, error) {
	own, argv := args, []string(nil)
	for i, a := range args {
		if a == "--" {
			own, argv = args[:i], args[i+1:]
			break
		}
	}
	var timeout *big.Int
	var maxMem *int64
	p := &optParser{switches: []switchSpec{
		{name: "timeout", arg: "DUR", kind: requiredArg},
		{name: "max-mem", arg: "SIZE", kind: requiredArg},
	}}
	p.set = func(name string, v optValue) error {
		if name == "timeout" {
			d, err := duration(v.str)
			if err != nil {
				return &parseError{err.Error()}
			}
			timeout = d
			return nil
		}
		n, err := size(v.str)
		if err != nil {
			return &parseError{err.Error()}
		}
		maxMem = &n
		return nil
	}
	rest, err := p.parse(own)
	if err != nil {
		return 0, err
	}
	if len(rest) > 0 {
		return 0, &parseError{"invalid argument: " + strings.Join(rest, " ")}
	}
	if len(argv) == 0 {
		return 0, &parseError{"run needs a command after --"}
	}
	secs := float64(runTimeout)
	if timeout != nil {
		secs, _ = new(big.Float).SetInt(timeout).Float64()
	}
	s := &Supervisor{Argv: argv, Signals: ctx.Signals, Err: ctx.Err, Timeout: secs, Grace: grace,
		RSS: func(pgid int) int64 { return groupRSS(ctx.Platform, ctx.Runner, pgid) }, TTY: ctx.TTY,
		Clock: ctx.Clock, Sleep: ctx.Sleep}
	if maxMem != nil {
		s.MaxMem, s.HasMaxMem = *maxMem, true
	}
	return s.Run(), nil
}

// loadAverage is the first number of the load average: sysctl on macOS,
// /proc/loadavg on Linux (an error when it cannot be read there).
func loadAverage(platform string, runner Runner, readFile func(string) (string, error)) (float64, error) {
	var text string
	if platform == "macos" {
		out, ok := runner("sysctl", "-n", "vm.loadavg")
		if ok {
			text = out
		}
	} else {
		t, err := readFile("/proc/loadavg")
		if err != nil {
			return 0, err
		}
		text = t
	}
	if m := loadNumbers.FindString(text); m != "" {
		return toF(m), nil
	}
	return 0, nil
}
