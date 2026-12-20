package effort

import (
	"bytes"
	"errors"
	"fmt"
	osuser "os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// How a session file was found.
const (
	howBranch   = "branch"   // a checkout of this repository whose session, or one of its agents, names the branch
	howTrailer  = "trailer"  // a commit's Claude-Session trailer names it, in any checkout
	howExplicit = "explicit" // --session
)

// Found is find_sessions' Hash: the files in the order first found, each
// with how; finding a file again changes how, not its place.
type Found struct {
	files []string
	how   map[string]string
}

func newFound() *Found { return &Found{how: map[string]string{}} }

func (f *Found) set(file, how string) {
	if _, ok := f.how[file]; !ok {
		f.files = append(f.files, file)
	}
	f.how[file] = how
}

// Files is the files in order.
func (f *Found) Files() []string { return f.files }

// How is how a file was found.
func (f *Found) How(file string) string { return f.how[file] }

// SameRepo decides whether another clone's checkout (its recorded cwd) is
// this repository.
type SameRepo func(cwd string) (bool, error)

// SessionQuery is find_sessions' arguments.
type SessionQuery struct {
	Projects, RepoRoot, Branch string
	BridgeIDs, Explicit        []string
	Floor                      *time.Time
	SameRepo                   SameRepo // nil is env.sameRepo
}

var bridgePrefix = regexp.MustCompile(`\A(?:session|cse)_`)

// FindSessions is find_sessions: the session files that may hold the
// branch's work. Floor bounds only the trailer scan over every checkout's
// transcripts (a session that wrote a commit was alive when it did).
func (e *env) FindSessions(q SessionQuery) (*Found, error) {
	if q.SameRepo == nil {
		q.SameRepo = e.sameRepo
	}
	found := newFound()
	files, err := e.checkouts(q.Projects, q.RepoRoot, q.SameRepo)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		named, err := e.contains(file, q.Branch)
		if err != nil {
			return nil, err
		}
		if !named {
			for _, sub := range e.subagentFiles(file) {
				if named, err = e.contains(sub, q.Branch); err != nil {
					return nil, err
				} else if named {
					break
				}
			}
		}
		if named {
			found.set(file, howBranch)
		}
	}
	var names, bridges []string
	for _, id := range q.Explicit {
		if bridgePrefix.MatchString(id) {
			bridges = append(bridges, id)
		} else {
			names = append(names, id)
		}
	}
	var trailers []string
	seen := map[string]bool{}
	for _, id := range append(append([]string(nil), q.BridgeIDs...), bridges...) {
		id = bridgePrefix.ReplaceAllString(id, "")
		if !seen[id] {
			seen[id] = true
			trailers = append(trailers, id)
		}
	}
	if len(trailers) > 0 {
		for _, file := range e.glob2(q.Projects, func(string) bool { return true }, hasSuffix(".jsonl")) {
			if q.Floor != nil {
				info, err := e.sys.Stat(file)
				if err != nil {
					return nil, fmt.Errorf("cannot read the transcript's mtime (%s)", file)
				}
				if info.ModTime().Before(*q.Floor) {
					continue
				}
			}
			raw, err := e.sys.ReadFile(file)
			if err != nil {
				raw = nil // read rescues SystemCallError: ""
			}
			var hit []string
			for _, id := range trailers {
				in, err := includes(raw, "cse_"+id)
				if err != nil {
					return nil, err
				}
				if in {
					hit = append(hit, id)
				}
			}
			if len(hit) == 0 {
				continue
			}
			how := howTrailer
			for _, id := range bridges {
				if contains(hit, bridgePrefix.ReplaceAllString(id, "")) {
					how = howExplicit
					break
				}
			}
			found.set(file, how)
		}
	}
	for _, name := range names {
		if info, err := e.sys.Stat(name); err == nil && info.Mode().IsRegular() {
			path, err := e.expandPath(name)
			if err != nil {
				return nil, err
			}
			found.set(path, howExplicit)
			continue
		}
		file := basename(name, ".jsonl") + ".jsonl"
		for _, dir := range e.globDirs(q.Projects, func(string) bool { return true }) {
			path := dir + "/" + file
			if _, err := e.sys.Lstat(path); err == nil {
				found.set(path, howExplicit)
			}
		}
	}
	return found, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func hasSuffix(suffix string) func(string) bool {
	return func(name string) bool { return strings.HasSuffix(name, suffix) }
}

// contains is contains?: the file's bytes include the needle; an unreadable
// file includes nothing. Ruby compares the file as binary with a UTF-8
// needle: a needle that is not ASCII in a file that is not raises
// Encoding::CompatibilityError, ported as an error.
func (e *env) contains(file, needle string) (bool, error) {
	raw, err := e.sys.ReadFile(file)
	if err != nil {
		return false, nil
	}
	return includes(raw, needle)
}

// includes is String#include? of a binary string and a UTF-8 needle.
func includes(raw []byte, needle string) (bool, error) {
	if !ascii([]byte(needle)) && !ascii(raw) {
		return false, errors.New("incompatible character encodings: BINARY (ASCII-8BIT) and UTF-8 (a branch or session id that is not ASCII)")
	}
	return bytes.Contains(raw, []byte(needle)), nil
}

func ascii(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

// checkouts is the repository's own session files: its checkout's
// directory and the worktrees inside it (`<slug>--…`), and another clone of
// it (`<slug>-2`) once the checkout it recorded has the same origin.
func (e *env) checkouts(projects, repoRoot string, sameRepo SameRepo) ([]string, error) {
	if repoRoot == "" {
		return nil, nil
	}
	own := slug(repoRoot)
	var files []string
	for _, dir := range e.globEntries(projects, func(name string) bool { return strings.HasPrefix(name, own) }) {
		name := dir[strings.LastIndexByte(dir, '/')+1:]
		inside := e.globFiles(dir, hasSuffix(".jsonl"))
		if name == own || strings.HasPrefix(name, own+"--") {
			files = append(files, inside...)
			continue
		}
		for _, file := range inside {
			cwd, ok := e.recordedCwd(file)
			if !ok {
				continue
			}
			same, err := sameRepo(cwd)
			if err != nil {
				return nil, err
			}
			if same {
				files = append(files, file)
			}
		}
	}
	return files, nil
}

var cwdRe = regexp.MustCompile(`"cwd":"((?:[^"\\]|\\.)*)"`)

// recordedCwd is recorded_cwd: the first "cwd" in the file's first 200
// lines; none when a line's cwd is no JSON string.
func (e *env) recordedCwd(file string) (string, bool) {
	raw, err := e.sys.ReadFile(file)
	if err != nil {
		return "", false
	}
	for n := 0; n < 200 && len(raw) > 0; n++ {
		end := bytes.IndexByte(raw, '\n') + 1
		if end == 0 {
			end = len(raw)
		}
		line := rubyish.Scrub(raw[:end])
		raw = raw[end:]
		m := cwdRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		v, err := rubyish.ParseJSONHash([]byte(`"` + m[1] + `"`))
		if err != nil {
			return "", false
		}
		s, _ := v.(string)
		return s, true
	}
	return "", false
}

// sameRepo is same_repo?: the checkout has this repository's origin. Each
// origin is asked of git once per run.
func (e *env) sameRepo(cwd string) (bool, error) {
	if !e.oursKnown {
		e.ours = originKey(e.run(nil, "git", "config", "--get", "remote.origin.url"))
		e.oursKnown = true
	}
	if e.ours == "" {
		return false, nil
	}
	if info, err := e.sys.Stat(cwd); err != nil || !info.IsDir() {
		return false, nil
	}
	theirs, ok := e.origins[cwd]
	if !ok {
		theirs = originKey(e.run(nil, "git", "-C", cwd, "config", "--get", "remote.origin.url"))
		e.origins[cwd] = theirs
	}
	return theirs == e.ours, nil
}

var (
	schemeRe   = regexp.MustCompile(`\A[a-z+]+://`)
	userRe     = regexp.MustCompile(`\A[^@/]+@`)
	slashesRe  = regexp.MustCompile(`/+\z`)
	gitSuffixR = regexp.MustCompile(`\.git\z`)
)

// originKey is origin_key: host/owner/name of a remote URL, so an ssh
// clone and an https clone of one repository compare equal.
func originKey(url *string) string {
	s := ""
	if url != nil {
		s = *url
	}
	s = rubyish.Strip(s)
	s = subFirst(schemeRe, s, "")
	s = subFirst(userRe, s, "")
	// sub(/:(?!\d)/, "/"): the first colon not followed by a digit.
	for i := 0; i < len(s); i++ {
		if s[i] == ':' && (i+1 == len(s) || !isDigit(s[i+1])) {
			s = s[:i] + "/" + s[i+1:]
			break
		}
	}
	s = subFirst(slashesRe, s, "")
	s = subFirst(gitSuffixR, s, "")
	return rubyish.Downcase(s)
}

func subFirst(re *regexp.Regexp, s, with string) string {
	loc := re.FindStringIndex(s)
	if loc == nil {
		return s
	}
	return s[:loc[0]] + with + s[loc[1]:]
}

// slug is how Claude Code names a checkout's directory: every character
// but an ASCII letter or digit is a "-".
func slug(path string) string {
	var sb strings.Builder
	for _, r := range path {
		if r < 0x80 && (isDigit(byte(r)) || (byte(r)|0x20 >= 'a' && byte(r)|0x20 <= 'z')) {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('-')
		}
	}
	return sb.String()
}

// --- Dir.glob, as effort.rb's patterns use it -------------------------------

// globEntries is Dir.glob(File.join(dir, "<name>*")).sort: the entries of
// dir (no dot names) that match, each as dir + "/" + name.
func (e *env) globEntries(dir string, match func(string) bool) []string {
	prefix := strings.TrimRight(dir, "/")
	list := prefix
	if list == "" {
		list = "/"
	}
	entries, err := e.sys.ReadDir(list)
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		if name := entry.Name(); !strings.HasPrefix(name, ".") && match(name) {
			out = append(out, prefix+"/"+name)
		}
	}
	return out
}

// globDirs is the entries of globEntries that are directories, symlinks
// followed.
func (e *env) globDirs(dir string, match func(string) bool) []string {
	var out []string
	for _, entry := range e.globEntries(dir, match) {
		if info, err := e.sys.Stat(entry); err == nil && info.IsDir() {
			out = append(out, entry)
		}
	}
	return out
}

// globFiles is Dir.glob(File.join(dir, "*<suffix>")).
func (e *env) globFiles(dir string, match func(string) bool) []string {
	return e.globEntries(dir, match)
}

// glob2 is Dir.glob(File.join(dir, "*", "*.jsonl")).sort.
func (e *env) glob2(dir string, first, second func(string) bool) []string {
	var out []string
	for _, sub := range e.globDirs(dir, first) {
		out = append(out, e.globEntries(sub, second)...)
	}
	sort.Strings(out) // whole paths: "-a--b/x" before "-a/x"
	return out
}

// subagentFiles is subagent_files: the session's subagents/*.jsonl.
func (e *env) subagentFiles(session string) []string {
	return e.globFiles(strings.TrimSuffix(session, ".jsonl")+"/subagents", hasSuffix(".jsonl"))
}

// expandPath is File.expand_path: absolute from the working directory as
// getcwd gives it (symlinks resolved, never $PWD's spelling), "~" read as
// the home (a HOME that is set but not absolute raises), "." and ".."
// resolved lexically.
func (e *env) expandPath(name string) (string, error) {
	switch {
	case name == "~" || strings.HasPrefix(name, "~/"):
		home := e.home()
		if !strings.HasPrefix(home, "/") {
			return "", errors.New("non-absolute home")
		}
		return under(home, strings.TrimPrefix(name[1:], "/")), nil
	case strings.HasPrefix(name, "/"):
		return cleanPath(name), nil
	case filepath.VolumeName(name) != "": // an absolute path on Windows
		return filepath.Clean(name), nil
	}
	return under(e.cwd(), name), nil
}

// under is rel expanded under dir as File.expand_path joins them: dir is
// kept as written and names join it with one slash; a ".." takes back the
// last name joined (all of them gone, dir's trailing slashes go too), else
// dir's last name as text ("." and ".." in dir are names; the first gone
// leaves "/"). With nothing joined, one trailing slash goes, or all of
// them after a "..". A dir on a Windows volume is joined by filepath.
func under(dir, rel string) string {
	if filepath.VolumeName(dir) != "" {
		return filepath.Clean(dir + "/" + rel)
	}
	var names []string
	climbed := false
	for _, part := range strings.Split(rel, "/") {
		switch part {
		case "", ".":
		case "..":
			climbed = true
			switch {
			case len(names) > 0:
				names = names[:len(names)-1]
				if len(names) == 0 {
					if strings.Trim(dir, "/") == "" {
						dir = "/" // the first name of the path is gone
					} else {
						dir = strings.TrimRight(dir, "/")
					}
				}
			case strings.Trim(dir, "/") != "":
				dir = strings.TrimRight(dir, "/") // dir's last name is cut as text, dots and all
				if dir = strings.TrimRight(dir[:strings.LastIndexByte(dir, '/')+1], "/"); dir == "" {
					dir = "/"
				}
			}
		default:
			names = append(names, part)
		}
	}
	if len(names) > 0 {
		if !strings.HasSuffix(dir, "/") {
			dir += "/"
		}
		return dir + strings.Join(names, "/")
	}
	if strings.Trim(dir, "/") == "" {
		return dir
	}
	if climbed {
		return strings.TrimRight(dir, "/")
	}
	return strings.TrimSuffix(dir, "/")
}

// cleanPath resolves an absolute path lexically as File.expand_path does:
// a leading run of slashes is kept (`//a` stays `//a`) until a ".." takes
// away the first name, which leaves a single "/".
func cleanPath(name string) string {
	rest := strings.TrimLeft(name, "/")
	root := name[:len(name)-len(rest)]
	if len(root) == 1 {
		return filepath.Clean(name)
	}
	var names []string
	for _, part := range strings.Split(rest, "/") {
		switch part {
		case "", ".":
		case "..":
			if len(names) == 1 {
				root = "/"
			}
			if len(names) > 0 {
				names = names[:len(names)-1]
			}
		default:
			names = append(names, part)
		}
	}
	return root + strings.Join(names, "/")
}

// cwd is Dir.pwd: getcwd(3), the physical directory as the disk spells
// it. os.Getwd prefers a $PWD that names it through a symlink (/tmp for
// /private/tmp) or in another case on a case-insensitive disk, so on the
// real machine the kernel is asked; a test's System gets symlinks resolved.
func (e *env) cwd() string {
	if _, real := e.sys.(sys.Real); real {
		if cwd, err := syscall.Getwd(); err == nil {
			return cwd
		}
	}
	cwd, _ := e.sys.Getwd()
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		return real
	}
	return cwd
}

// home is Dir.home: HOME when set (even empty), else the user's passwd
// entry.
func (e *env) home() string {
	if home, ok := e.sys.Getenv("HOME"); ok {
		return home
	}
	if u, err := osuser.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

// basename is File.basename(name, suffix): the last component, trailing
// slashes dropped, the suffix cut unless it is the whole name.
func basename(name, suffix string) string {
	trimmed := strings.TrimRight(name, "/")
	if trimmed == "" {
		if name == "" {
			return ""
		}
		return "/"
	}
	base := trimmed[strings.LastIndexByte(trimmed, '/')+1:]
	if suffix != "" && base != suffix && strings.HasSuffix(base, suffix) {
		base = strings.TrimSuffix(base, suffix)
	}
	return base
}

// dirname is File.dirname.
func dirname(name string) string {
	trimmed := strings.TrimRight(name, "/")
	if trimmed == "" {
		if name == "" {
			return "."
		}
		return "/"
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

// joinPath is File.join of two parts: one separator between them.
func joinPath(a, b string) string {
	if strings.HasPrefix(b, "/") {
		return strings.TrimRight(a, "/") + b
	}
	if strings.HasSuffix(a, "/") {
		return a + b
	}
	return a + "/" + b
}
