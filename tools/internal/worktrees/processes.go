package worktrees

import (
	"math"
	"sort"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

var lsofArgv = []string{"lsof", "-n", "-P", "-w", "-b", "-O", "-d", "cwd", "-Fpn"}

// utf8Env runs lsof under UTF-8: under a C locale it prints every non-ASCII
// byte as \xNN.
var utf8Env = []string{"LC_ALL=en_US.UTF-8"}

// Processes is every process's working directory, read once per run.
type Processes struct {
	readable bool
	cwds     map[int64]string
}

// loadProcesses reads lsof on macOS and /proc elsewhere. The script's own
// process is always there: without it the read failed, and "no process
// inside" cannot be told from "could not look".
func loadProcesses(s System) *Processes {
	var cwds map[int64]string
	if s.Platform() == "macos" {
		cwds = lsof(s)
	} else {
		cwds = procFS(s)
	}
	self := int64(s.Pid())
	_, readable := cwds[self]
	delete(cwds, self)
	return &Processes{readable: readable, cwds: cwds}
}

// lsof takes a non-ASCII cwd as a realpath, the form worktree paths are
// compared in (macOS composes a name lsof prints as stored), and an ASCII
// one as printed: resolving every cwd would stat a dead network mount, which
// -b is there to avoid. A nonzero exit is a partial list: unreadable.
func lsof(s System) map[int64]string {
	cwds := map[int64]string{}
	listing := s.Run(lsofArgv, RunOpts{Env: utf8Env})
	if !listing.OK() {
		return cwds
	}
	var pid *int64
	for _, line := range rubyish.Lines(listing.Out) {
		switch line[0] {
		case 'p':
			n := toI(line[1:])
			pid = &n
		case 'n':
			if pid == nil {
				continue
			}
			cwd := unescape(rubyish.Chomp(line[1:]))
			if !asciiOnly(cwd) {
				cwd = s.Realpath(cwd)
			}
			cwds[*pid] = cwd
		}
	}
	return cwds
}

var lsofEscapes = map[byte]byte{'\\': '\\', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

// unescape undoes lsof's escapes of a backslash, \b \f \n \r \t and any
// other byte as \xNN, in one pass, so an escaped backslash before "x41"
// stays literal; the bytes are then scrubbed.
func unescape(text string) string {
	var out []byte
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '\\' && i+1 < len(text) {
			next := text[i+1]
			if next == 'x' && i+3 < len(text) && isHex(text[i+2]) && isHex(text[i+3]) {
				out = append(out, hexVal(text[i+2])<<4|hexVal(text[i+3]))
				i += 3
				continue
			}
			if v, ok := lsofEscapes[next]; ok {
				out = append(out, v)
				i++
				continue
			}
		}
		out = append(out, c)
	}
	return rubyish.Scrub(out)
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }

func hexVal(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c >= 'a':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

func asciiOnly(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// procFS reads each /proc/<pid>/cwd link. The kernel marks a removed cwd
// " (deleted)", which a live directory may also be named: only a marked
// cwd is checked on disk, since a stat on a hung network mount would block
// the sweep.
func procFS(s System) map[int64]string {
	cwds := map[int64]string{}
	for _, dir := range s.Glob("/proc/[0-9]*") {
		link, ok := s.Readlink(dir + "/cwd")
		if !ok {
			continue
		}
		cwd := rubyish.Scrub([]byte(link))
		if strings.HasSuffix(cwd, " (deleted)") && !s.IsDir(cwd) {
			cwd = strings.TrimSuffix(cwd, " (deleted)")
		}
		cwds[toI(basename(dir))] = cwd
	}
	return cwds
}

// Readable is whether the list could be read whole.
func (p *Processes) Readable() bool { return p.readable }

// Inside is the pids working in dir or below it, sorted.
func (p *Processes) Inside(dir string) []int64 {
	pids := []int64{}
	for pid, cwd := range p.cwds {
		if inside(cwd, dir) {
			pids = append(pids, pid)
		}
	}
	sort.Slice(pids, func(i, j int) bool { return pids[i] < pids[j] })
	return pids
}

// toI is String#to_i: leading whitespace, a sign, digits with single
// underscores between them; anything else ends it. It saturates where Ruby
// would make a Bignum, which no pid is.
func toI(s string) int64 {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] >= '\t' && s[i] <= '\r') {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	var n int64
	for ; i < len(s); i++ {
		c := s[i]
		if c == '_' && i > 0 && isDigit(s[i-1]) && i+1 < len(s) && isDigit(s[i+1]) {
			continue
		}
		if !isDigit(c) {
			break
		}
		if n > (math.MaxInt64-int64(c-'0'))/10 {
			n = math.MaxInt64
			continue
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		return -n
	}
	return n
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// basename is File.basename: the last name, trailing slashes ignored.
func basename(path string) string {
	trimmed := strings.TrimRight(path, "/")
	if trimmed == "" {
		if path == "" {
			return ""
		}
		return "/"
	}
	return trimmed[strings.LastIndexByte(trimmed, '/')+1:]
}

// dirname is File.dirname.
func dirname(path string) string {
	trimmed := strings.TrimRight(path, "/")
	if trimmed == "" {
		if strings.HasPrefix(path, "/") {
			return "/"
		}
		return "."
	}
	i := strings.LastIndexByte(trimmed, '/')
	if i < 0 {
		return "."
	}
	dir := strings.TrimRight(trimmed[:i], "/")
	if dir == "" {
		return "/"
	}
	return dir
}
