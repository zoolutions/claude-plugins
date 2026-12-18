package machine

import (
	"strconv"
	"strings"
)

// Row is one line of `ps`.
type Row struct {
	PID, PPID, PGID, UID int
	Age                  int64 // seconds
	TTY                  string
	Command              string
}

var noTTY = map[string]bool{"": true, "?": true, "??": true, "-": true}

// HasTTY is Row#tty?: a terminal other than ps's "none" spellings.
func (r Row) HasTTY() bool { return !noTTY[r.TTY] }

// parseEtime reads ps's etime, [[dd-]hh:]mm:ss, each part in base 10.
func parseEtime(text string) int64 {
	days, clock := "0", text
	if d, c, ok := strings.Cut(text, "-"); ok {
		days, clock = d, c
	}
	parts := splitDrop(clock, ":")
	var total int64
	mult := int64(1)
	for i := len(parts) - 1; i >= 0; i-- {
		total += toI(parts[i]) * mult
		mult *= 60
	}
	return total + toI(days)*86400
}

// parsePS reads `ps -o pid=,ppid=,pgid=,uid=,etime=,tty=,command=`: six
// fields and the command, its own spacing kept; a shorter line is skipped.
func parsePS(text string) []Row {
	var rows []Row
	for _, line := range lines(text) {
		f := splitN(line, 7)
		if len(f) < 7 {
			continue
		}
		rows = append(rows, Row{
			PID: int(toI(f[0])), PPID: int(toI(f[1])), PGID: int(toI(f[2])), UID: int(toI(f[3])),
			Age: parseEtime(f[4]), TTY: f[5], Command: f[6],
		})
	}
	return rows
}

// Runner runs a command without a shell, stderr discarded, and returns its
// stdout whatever its exit status; ok is true when it started and exited 0.
// Machine.capture is the output alone; Machine.run is the output when ok.
type Runner func(argv ...string) (out string, ok bool)

// Table is every process, and the working directory of the ones asked for.
type Table interface {
	Rows() []Row
	Cwds(pids []int) map[int]string
}

// ProcessTable reads ps, and lsof (macOS) or /proc (Linux).
type ProcessTable struct {
	Platform string // "macos" or "linux"
	Runner   Runner
	Readlink func(path string) (string, error)
}

// Rows lists every process. macOS's tdev is the tty column without
// resolving device names, which is three times faster than tty.
func (t ProcessTable) Rows() []Row {
	tty, sel := "tty", []string{"-e", "-ww"}
	if t.Platform == "macos" {
		tty, sel = "tdev", []string{"-axww"}
	}
	argv := append(append([]string{"ps"}, sel...), "-o", "pid=,ppid=,pgid=,uid=,etime=,"+tty+"=,command=")
	out, _ := t.Runner(argv...)
	return parsePS(out)
}

// Cwds is the working directory of each pid that still has one.
func (t ProcessTable) Cwds(pids []int) map[int]string {
	m := map[int]string{}
	if len(pids) == 0 {
		return m
	}
	if t.Platform != "macos" {
		for _, pid := range pids {
			link, err := t.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
			if err != nil {
				continue
			}
			m[pid] = strings.TrimSuffix(link, " (deleted)")
		}
		return m
	}
	list := make([]string, len(pids))
	for i, pid := range pids {
		list[i] = strconv.Itoa(pid)
	}
	out, _ := t.Runner("lsof", "-a", "-n", "-P", "-w", "-b", "-O", "-d", "cwd", "-Fpn", "-p", strings.Join(list, ","))
	pid, have := 0, false
	for _, line := range lines(out) {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, have = int(toI(line[1:])), true
		case strings.HasPrefix(line, "n") && have:
			m[pid] = chomp(line[1:])
		}
	}
	return m
}
