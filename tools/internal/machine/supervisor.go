package machine

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
)

// The exit codes of `run`.
const (
	runTimeout       = 3600
	runPoll          = 0.1
	runMemEvery      = 3.0
	exitTimeout      = 124
	exitMemory       = 125
	exitNotExecuting = 126
	exitNotFound     = 127
)

// Supervisor runs a command in a process group of its own and answers for
// the group: when the command exits, whatever is left in it is killed; past
// the timeout or the memory limit the whole group is. It says what it did
// on Err; the command's own output is untouched. A terminal on stdin is not
// handed on: the group is in the background and a read would stop it, so
// the command reads end-of-file instead.
type Supervisor struct {
	Argv      []string
	Signals   Signals
	Err       io.Writer
	Timeout   float64 // seconds; 0 for none
	MaxMem    int64   // bytes, when HasMaxMem (0 is a limit, as in Ruby)
	HasMaxMem bool
	RSS       func(pgid int) int64
	TTY       func() bool
	Grace     float64
	Clock     func() float64
	Sleep     func(seconds float64)
	// Notify relays INT, TERM and HUP to the channel; nil is signal.Notify.
	Notify func(c chan<- os.Signal, sig ...os.Signal)
	Stop   func(c chan<- os.Signal)

	pid       int
	pending   string
	forwarded float64
	didFwd    bool
	killed    bool
}

// Run returns the exit code: the command's (128+signal when signalled),
// 124 on a timeout, 125 over the memory limit, 126 when it cannot be
// executed, 127 when it cannot be found.
func (s *Supervisor) Run() int {
	pid, err := s.spawn()
	if err != nil {
		fmt.Fprintf(s.Err, "machine: run: %s: %s\n", s.Argv[0], errText(err, s.program()))
		if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.ENOEXEC) {
			return exitNotExecuting
		}
		return exitNotFound
	}
	s.pid = pid
	notify, stop := s.Notify, s.Stop
	if notify == nil || stop == nil {
		notify, stop = signal.Notify, signal.Stop
	}
	ch := make(chan os.Signal, 4)
	notify(ch, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop(ch)
	return s.watch(ch)
}

// errText is a SystemCallError's message: strerror, then the program as
// it was named ("No such file or directory - sleepy").
func errText(err error, program string) string {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return err.Error()
	}
	return strerror(errno) + " - " + program
}

// strerror is the C library's text for an errno, as Ruby prints it.
func strerror(err error) string {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return err.Error()
	}
	text := errno.Error()
	if text != "" && text[0] >= 'a' && text[0] <= 'z' {
		text = string(text[0]-32) + text[1:]
	}
	return text
}

// program is the word the command runs: the first of a command line.
func (s *Supervisor) program() string {
	argv := s.Argv
	if len(argv) == 1 {
		argv = commandLine(argv[0])
	}
	if len(argv) == 0 {
		return ""
	}
	return argv[0]
}

// spawn is Process.spawn(*argv, pgroup: true): a lone argument is a
// command line, run by /bin/sh when it holds a shell character or starts
// with a shell word, else split on spaces; a file that is not a binary or
// a script with a #! line runs through /bin/sh, as Ruby retries it.
func (s *Supervisor) spawn() (int, error) {
	argv := s.Argv
	if len(argv) == 1 {
		argv = commandLine(argv[0])
	}
	if len(argv) == 0 || argv[0] == "" {
		return 0, &os.PathError{Op: "exec", Path: s.Argv[0], Err: syscall.ENOENT}
	}
	path := argv[0]
	if !strings.Contains(path, "/") {
		found, err := exec.LookPath(path)
		if err != nil && !errors.Is(err, exec.ErrDot) {
			return 0, &os.PathError{Op: "exec", Path: path, Err: syscall.ENOENT}
		}
		path = found
	}
	stdin := os.Stdin
	if s.TTY() {
		null, err := os.Open(os.DevNull)
		if err != nil {
			return 0, err
		}
		defer null.Close()
		stdin = null
	}
	attr := &os.ProcAttr{Files: []*os.File{stdin, os.Stdout, os.Stderr}, Sys: &syscall.SysProcAttr{Setpgid: true}}
	p, err := os.StartProcess(path, argv, attr)
	if errors.Is(err, syscall.ENOEXEC) {
		p, err = os.StartProcess("/bin/sh", append([]string{"sh", path}, argv[1:]...), attr)
	}
	if err != nil {
		return 0, err
	}
	pid := p.Pid
	p.Release()
	return pid, nil
}

// commandLine is how Ruby runs a single string: through /bin/sh when it
// holds a shell meta character, an assignment before the command or a
// shell reserved word or special built-in first, else split on spaces and
// tabs and run directly.
func commandLine(line string) []string {
	shell := strings.ContainsAny(line, "*?{}[]<>()~&|\\$;'`\"\n#")
	words := strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == '\t' })
	if !shell && len(words) > 0 {
		first := words[0]
		if i := strings.IndexAny(first, "=/"); i >= 0 && first[i] == '=' {
			shell = true
		}
		if !strings.Contains(first, "/") && shellWords[first] {
			shell = true
		}
	}
	if shell {
		return []string{"/bin/sh", "-c", line}
	}
	return words
}

var shellWords = map[string]bool{"!": true, ".": true, ":": true, "break": true, "case": true, "continue": true, "do": true, "done": true,
	"elif": true, "else": true, "esac": true, "eval": true, "exec": true, "exit": true, "export": true, "fi": true, "for": true,
	"if": true, "in": true, "readonly": true, "return": true, "set": true, "shift": true, "then": true, "times": true, "trap": true,
	"unset": true, "until": true, "while": true}

func (s *Supervisor) watch(ch chan os.Signal) int {
	started := s.Clock()
	nextMem := started + runMemEvery
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(s.pid, &ws, syscall.WNOHANG, nil)
		if err == nil && pid == s.pid {
			return s.finished(ws)
		}
		if err != nil && !errors.Is(err, syscall.EINTR) {
			// Ruby's Process.wait2 raises past main: exit 1, not the command's code.
			// Its group goes too, as it would had the wait seen the command exit.
			s.endGroup()
			fmt.Fprintf(s.Err, "machine: %s\n", strerror(err))
			return 1
		}
		s.drain(ch)
		now := s.Clock()
		s.forward(now)
		if s.Timeout > 0 && now-started >= s.Timeout {
			return s.stop(exitTimeout, fmt.Sprintf("timed out after %ss", trimFloat(s.Timeout)))
		}
		if s.HasMaxMem && now >= nextMem {
			used := s.RSS(s.pid)
			if used > s.MaxMem {
				return s.stop(exitMemory, fmt.Sprintf("over its memory limit (%s of %s)", memSize(used, s.MaxMem), memSize(s.MaxMem, s.MaxMem)))
			}
			nextMem = now + runMemEvery
		}
		s.Sleep(runPoll)
	}
}

func trimFloat(f float64) string {
	if f == float64(int64(f)) {
		return fmt.Sprintf("%d", int64(f))
	}
	return floatString(f)
}

// drain takes the signals that arrived; the latest one is the one pending.
func (s *Supervisor) drain(ch chan os.Signal) {
	for {
		select {
		case sig := <-ch:
			switch sig {
			case syscall.SIGINT:
				s.pending = "INT"
			case syscall.SIGTERM:
				s.pending = "TERM"
			case syscall.SIGHUP:
				s.pending = "HUP"
			}
		default:
			return
		}
	}
}

// forward: a TERM, INT or HUP sent to the wrapper goes to the group; a
// group that ignores it is killed after the grace period.
func (s *Supervisor) forward(now float64) {
	if s.pending != "" && !s.didFwd {
		s.didFwd, s.forwarded = true, now
		s.send(s.pending)
	} else if s.didFwd && !s.killed && now-s.forwarded >= s.Grace {
		s.killed = true
		s.send("KILL")
	}
}

func (s *Supervisor) finished(ws syscall.WaitStatus) int {
	code := ws.ExitStatus()
	if ws.Signaled() {
		code = 128 + int(ws.Signal())
	}
	if alive, _ := s.Signals.Alive(-s.pid); alive {
		fmt.Fprintln(s.Err, "machine: run: the command exited, killing what it left running")
		s.endGroup()
	}
	return code
}

func (s *Supervisor) stop(code int, why string) int {
	fmt.Fprintf(s.Err, "machine: run: %s, killing its process group\n", why)
	s.endGroup()
	var ws syscall.WaitStatus
	for {
		_, err := syscall.Wait4(s.pid, &ws, 0, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil { // as in watch: Ruby's Process.wait2 raises past main
			fmt.Fprintf(s.Err, "machine: %s\n", strerror(err))
			return 1
		}
		return code
	}
}

// endGroup: TERM to the group, KILL after the grace period for survivors.
func (s *Supervisor) endGroup() {
	s.send("TERM")
	deadline := s.Clock() + s.Grace
	for {
		alive, _ := s.Signals.Alive(-s.pid)
		if !alive || s.Clock() >= deadline {
			break
		}
		s.Sleep(runPoll)
	}
	if alive, _ := s.Signals.Alive(-s.pid); alive {
		s.send("KILL")
	}
}

func (s *Supervisor) send(name string) {
	_ = s.Signals.Kill(name, -s.pid)
}

// memSize is megabytes, or kilobytes when the limit is under one.
func memSize(bytes, limit int64) string {
	if limit >= 1048576 {
		return fmt.Sprintf("%d MB", bytes/1048576)
	}
	return fmt.Sprintf("%d KB", bytes/1024)
}

// groupRSS is the summed RSS of a process group in bytes (ps reports KB on
// both platforms).
func groupRSS(platform string, runner Runner, pgid int) int64 {
	sel := []string{"-e", "-o"}
	if platform == "macos" {
		sel = []string{"-axo"}
	}
	out, ok := runner(append(append([]string{"ps"}, sel...), "pgid=,rss=")...)
	if !ok {
		return 0
	}
	var total int64
	for _, line := range lines(out) {
		f := fields(line)
		g, kb := "", ""
		if len(f) > 0 {
			g = f[0]
		}
		if len(f) > 1 {
			kb = f[1]
		}
		if toI(g) == int64(pgid) {
			total += toI(kb) * 1024
		}
	}
	return total
}
