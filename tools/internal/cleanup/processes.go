package cleanup

import (
	"path/filepath"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/machine"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// processes is the process table as this package asks it. The tool and its
// ancestors are left out.
type processes struct {
	readable bool
	commands []string
	agents   []string // each agent session's working directory, "" when unknown
	pid1     string
}

func readProcesses(system sys.System, uid int, isAgent func(string) bool) processes {
	platform := "linux"
	if system.Platform() == "darwin" {
		platform = "macos"
	}
	listed := false
	table := machine.ProcessTable{Platform: platform, Readlink: system.Readlink,
		Runner: func(argv ...string) (string, bool) {
			r := system.Run(sys.RunOpts{Argv: argv})
			if argv[0] == "ps" {
				listed = r.OK()
			}
			return string(r.Stdout), r.OK()
		}}
	rows := table.Rows()
	self := system.Pid()
	excluded := machine.Ancestors(rows, self)
	p := processes{}
	var agents []int
	for _, row := range rows {
		if row.PID == 1 {
			p.pid1 = row.Command
		}
		// The tool itself is in any whole list.
		if row.PID == self {
			p.readable = listed
		}
		if excluded[row.PID] {
			continue
		}
		p.commands = append(p.commands, row.Command)
		if row.UID == uid && isAgent(row.Command) {
			agents = append(agents, row.PID)
		}
	}
	cwds := table.Cwds(agents)
	for _, pid := range agents {
		p.agents = append(p.agents, cwds[pid])
	}
	return p
}

// names is whether a command line holds path as a whole path.
func (p processes) names(path string) bool {
	for _, command := range p.commands {
		for rest := command; ; {
			i := strings.Index(rest, path)
			if i < 0 {
				break
			}
			rest = rest[i+len(path):]
			if rest == "" || !wordByte(rest[0]) {
				return true
			}
		}
	}
	return false
}

func wordByte(c byte) bool {
	return c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

type session int

const (
	noSession session = iota
	sessionOpen
	sessionUnknown
)

// session is whether an agent works in the clone, or may.
func (p processes) session(clone string, realpath func(string) (string, error)) session {
	found := noSession
	for _, cwd := range p.agents {
		if cwd == "" {
			found = sessionUnknown
			continue
		}
		if real, err := realpath(cwd); err == nil {
			cwd = real
		}
		if inside(cwd, clone) {
			return sessionOpen
		}
	}
	return found
}

// hiddenSessions is whether the tool may be in a PID namespace, where it
// cannot see the sessions outside.
func hiddenSessions(platform, pid1 string) bool {
	if platform != "linux" {
		return false
	}
	words := strings.Fields(pid1)
	if len(words) == 0 {
		return true
	}
	name := filepath.Base(words[0])
	return name != "systemd" && name != "init"
}
