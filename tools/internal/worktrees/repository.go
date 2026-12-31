package worktrees

import (
	"math"
	"math/big"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

const (
	day      = 86400
	fresh    = 3600
	prLimit  = "1000"
	workers  = 8
	sizeJobs = 4
	// statLimit bounds the uncommitted files whose mtime is read, and the
	// files compared with the primary checkout's copy, per worktree.
	statLimit    = 200
	patchCommits = "300"
	patchBytes   = 8 * 1024 * 1024
	sizeTimeout  = 30 * time.Second
)

// regenerable are ignored paths a build or an install makes again; anything
// else ignored may be a local .env or a credentials file.
var regenerable = map[string]bool{"node_modules": true, "tmp": true, "log": true, "logs": true, "coverage": true,
	"build": true, "DerivedData": true, ".bundle": true, ".gradle": true, "Pods": true, "dist": true, ".next": true,
	".cache": true, ".terraform": true, "examples.txt": true, ".DS_Store": true}

// operations is a stopped rebase, merge, cherry-pick, revert or bisect, in
// the order they are looked for: their state lives in the git dir.
var operations = []struct{ name, label string }{
	{"rebase-merge", "a rebase"}, {"rebase-apply", "a rebase"}, {"MERGE_HEAD", "a merge"},
	{"CHERRY_PICK_HEAD", "a cherry-pick"}, {"REVERT_HEAD", "a revert"}, {"BISECT_LOG", "a bisect"},
}

const ws = rubyish.Ws

var (
	setupLine   = regexp.MustCompile(`(?m)^` + ws + `*(?:[-*]` + ws + `+)?\*\*Worktree setup:\*\*` + ws + `*(.+?)` + ws + `*$`)
	gitdirLine  = regexp.MustCompile(`(?m)\Agitdir:` + ws + `*(.+)$`)
	originHead  = regexp.MustCompile(`\Arefs/remotes/origin/(.+)\z`)
	digitsOnly  = regexp.MustCompile(`\A[0-9]+\z`)
	leadDigits  = regexp.MustCompile(`\A([0-9]+)`)
	gitEscape   = regexp.MustCompile(`\\(?:([0-7]{3})|(.))`)
	gitEscapes  = map[string]string{"n": "\n", "t": "\t", `"`: `"`, `\`: `\`}
	errNotARepo = crash{"not a git repository"}
)

// PR is the pull request an entry was matched to, as gh named it.
type PR struct {
	Number any
	State  any
}

// Entry is one worktree, classified.
type Entry struct {
	Path         string
	Repo         string
	Branch       *string
	PR           *PR
	Dirty        *bool
	AgeDays      *int64
	LastActivity *string
	IdleSeconds  *int64
	SizeKB       *int64
	Ignored      []string
	Pids         []int64
	Verdict      string
	Reason       string
	Commands     []string
	// Head is the worktree's HEAD. No output carries it.
	Head *string
}

// Manual is a directory under .claude/worktrees that git does not know.
type Manual struct {
	Path   string
	Reason string
}

// Freed is what Safe to remove frees, and how many removals it could not
// measure.
type Freed struct {
	Total   int64
	Unknown int64
}

// Report is one clone: its worktrees classified, the dangling directories,
// the commands that remove what is finished.
type Report struct {
	Repo          string
	DefaultBranch *string
	Worktrees     []*Entry
	Manual        []Manual
	Commands      []string
	Freed         *Freed
	// Setup is the repository's Worktree setup line. No output carries it.
	Setup *string
}

// notARepository is the script's NotARepository: git could not list the
// worktrees of path.
type notARepository struct{ path string }

func (e notARepository) Error() string { return "not a git repository: " + e.path }

// Options is what both scans take.
type Options struct {
	Cwd  string
	Size bool
	// Launcher is $FLOW_TOOLS_LAUNCHER, "flow-tools" when it is unset or
	// empty; LauncherBytes is a locale that is not UTF-8, where Ruby's ENV
	// is BINARY and Shellwords escapes it byte by byte.
	Launcher      string
	LauncherBytes bool
}

type repository struct {
	path      string
	sys       System
	opts      Options
	cwd       string
	processes *Processes

	mu       sync.Mutex
	ancestry map[string]*bool
	patched  map[string]*string

	main  string
	def   *string
	prs   []any
	prsOK bool
	setup *string
}

func newRepository(path string, s System, opts Options, processes *Processes) *repository {
	return &repository{path: path, sys: s, opts: opts, cwd: s.Realpath(opts.Cwd), processes: processes,
		ancestry: map[string]*bool{}, patched: map[string]*string{}}
}

func (r *repository) git(dir string, args ...string) Result {
	return r.sys.Run(append([]string{"git", "-C", dir}, args...), RunOpts{})
}

func (r *repository) report() (*Report, error) {
	// -z keeps a path with a newline whole; git before 2.36 lacks it.
	listing := r.git(r.path, "worktree", "list", "--porcelain", "-z")
	if !listing.OK() {
		listing = r.git(r.path, "worktree", "list", "--porcelain")
	}
	if !listing.OK() {
		return nil, notARepository{r.path}
	}
	trees := parsePorcelain(listing.Out)
	r.main = r.path
	if len(trees) > 0 {
		r.main = *trees[0].Path
		trees = trees[1:]
	}
	r.prsOK = true
	r.prs = []any{}
	if len(trees) > 0 {
		def := r.defaultBranch()
		r.def = &def
		r.prs, r.prsOK = r.pullRequests()
	}
	r.setup = r.worktreeSetup()
	entries := make([]*Entry, 0, len(trees))
	for _, tree := range trees {
		entries = append(entries, r.classify(tree))
	}
	if r.opts.Size {
		r.measure(entries)
	}
	rep := &Report{Repo: r.main, DefaultBranch: r.def, Worktrees: entries, Manual: r.dangling(trees), Commands: []string{}, Setup: r.setup}
	for _, e := range entries {
		if len(e.Commands) > 0 || e.Verdict == "prunable" {
			rep.Commands = r.repositoryCommands()
			break
		}
	}
	if r.opts.Size {
		rep.Freed = freed(entries)
	}
	return rep, nil
}

// gitStatus counts untracked files whatever status.showUntrackedFiles says
// (git worktree remove obeys it too), and never takes index.lock in a
// worktree another session is committing in.
func (r *repository) gitStatus(path string) Result {
	return r.sys.Run([]string{"git", "--no-optional-locks", "-C", path, "status", "--porcelain", "--untracked-files=normal"}, RunOpts{})
}

// operation is a rebase, merge, cherry-pick, revert or bisect stopped in
// the worktree, or "".
func (r *repository) operation(path string) string {
	dir := r.git(path, "rev-parse", "--absolute-git-dir")
	if !dir.OK() {
		return "git could not find its git dir"
	}
	for _, op := range operations {
		target := rubyish.Join(rubyish.Strip(dir.Out), op.name)
		if r.sys.IsDir(target) || r.sys.IsFile(target) {
			return op.label + " in progress"
		}
	}
	return ""
}

func (r *repository) defaultBranch() string {
	ref := r.git(r.main, "symbolic-ref", "refs/remotes/origin/HEAD")
	if ref.OK() {
		if m := originHead.FindStringSubmatch(rubyish.Strip(ref.Out)); m != nil {
			return m[1]
		}
	}
	return "main"
}

// pullRequests is one call for the repository: every PR, any state; not ok
// when gh failed or did not answer with an array.
func (r *repository) pullRequests() ([]any, bool) {
	result := r.sys.Run([]string{"gh", "pr", "list", "--state", "all", "--limit", prLimit,
		"--json", "number,state,headRefName,headRefOid"}, RunOpts{Dir: r.main})
	if !result.OK() {
		return nil, false
	}
	v, err := rubyish.ParseJSONHash([]byte(result.Out))
	if err != nil {
		return nil, false
	}
	list, ok := v.([]any)
	return list, ok
}

func (r *repository) worktreeSetup() *string {
	text, _ := r.sys.Read(rubyish.Join(r.main, "AGENTS.md"))
	m := setupLine.FindStringSubmatch(text)
	if m == nil || startsWithNone(rubyish.Strip(strings.ReplaceAll(m[1], "`", ""))) {
		return nil
	}
	return &m[1]
}

// startsWithNone is /\Anone\b/i: "none" in any case, then no word character.
func startsWithNone(s string) bool {
	if len(s) < 4 || !strings.EqualFold(s[:4], "none") {
		return false
	}
	for _, c := range []byte(s[:4]) {
		if c >= 0x80 {
			return false
		}
	}
	rest := s[4:]
	if rest == "" {
		return true
	}
	next := []rune(rest)[0]
	return !rubyish.IsWord(next)
}

// measure runs du on every worktree that exists, a few at a time; nil is
// "?".
func (r *repository) measure(entries []*Entry) {
	var present []*Entry
	for _, e := range entries {
		if r.sys.IsDir(e.Path) {
			present = append(present, e)
		}
	}
	inParallel(len(present), sizeJobs, func(i int) { present[i].SizeKB = r.sizeKB(present[i].Path) })
}

func (r *repository) sizeKB(path string) *int64 {
	result := r.sys.Run([]string{"du", "-sk", path}, RunOpts{Timeout: sizeTimeout})
	if result.Status == 124 || result.Status == 127 {
		return nil
	}
	m := leadDigits.FindStringSubmatch(result.Out)
	if m == nil {
		return nil
	}
	kb := toI(m[1])
	return &kb
}

func freed(entries []*Entry) *Freed {
	f := &Freed{}
	for _, e := range entries {
		if len(e.Commands) == 0 {
			continue
		}
		if e.SizeKB == nil {
			f.Unknown++
		} else {
			f.Total += *e.SizeKB
		}
	}
	return f
}

func (r *repository) classify(tree Tree) *Entry {
	path := *tree.Path
	exists := r.sys.IsDir(path)
	var status *Result
	var committed, active *time.Time
	if exists {
		st := r.gitStatus(path)
		status = &st
		committed = r.commitTime(path)
		active = r.lastActivity(path, status, committed)
	}
	e := &Entry{Path: path, Repo: r.main, Branch: tree.Branch, Head: tree.Head, Ignored: []string{}, Commands: []string{}}
	if status != nil && status.OK() {
		dirty := rubyish.Strip(status.Out) != ""
		e.Dirty = &dirty
	}
	e.AgeDays = r.daysSince(committed)
	if active != nil {
		stamp := iso8601(*active)
		e.LastActivity = &stamp
		idle := truncInt(seconds(r.sys.Now(), *active))
		if idle < 0 {
			idle = 0
		}
		e.IdleSeconds = &idle
	}
	e.Pids = r.processes.Inside(r.sys.Realpath(path))
	e.Verdict, e.Reason = r.verdict(tree, e, exists, status)
	if e.Verdict == "removable" {
		trees := rubyish.Join(rubyish.Join(r.main, ".claude"), "worktrees")
		if inside(r.sys.Realpath(path), r.sys.Realpath(trees)) {
			e.Commands = r.removal(tree)
		} else {
			e.Reason += "; outside .claude/worktrees, so no sweep removes it: a person decides"
		}
	}
	return e
}

func (r *repository) commitTime(path string) *time.Time {
	stamp := r.git(path, "log", "-1", "--format=%ct")
	if !stamp.OK() || !digitsOnly.MatchString(rubyish.Strip(stamp.Out)) {
		return nil
	}
	t := time.Unix(toI(stamp.Out), 0)
	return &t
}

func (r *repository) daysSince(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	n := floorInt(seconds(r.sys.Now(), *t) / day)
	return &n
}

// lastActivity is the newest of the last commit, the index and the files
// git status lists (a bounded few: an ignored tree is never walked).
func (r *repository) lastActivity(path string, status *Result, committed *time.Time) *time.Time {
	times := []*time.Time{committed}
	text, _ := r.sys.Read(rubyish.Join(path, ".git"))
	if m := gitdirLine.FindStringSubmatch(text); m != nil {
		dir := expandPath(r.sys, rubyish.Strip(m[1]), path)
		times = append(times, r.mtime(rubyish.Join(dir, "index")))
	}
	if status != nil && status.OK() {
		lines := rubyish.Lines(status.Out)
		if len(lines) > statLimit {
			lines = lines[:statLimit]
		}
		for _, line := range lines {
			times = append(times, r.mtimesOf(path, changedPath(line))...)
		}
	}
	var newest *time.Time
	for _, t := range times {
		if t != nil && (newest == nil || t.After(*newest)) {
			newest = t
		}
	}
	return newest
}

func (r *repository) mtime(path string) *time.Time {
	t, ok := r.sys.Mtime(path)
	if !ok {
		return nil
	}
	return &t
}

// changedPath is the path in a porcelain line (the new name of a rename),
// with git's quoting of unusual names undone.
func changedPath(line string) string {
	rest := []rune(rubyish.Chomp(line))
	name := ""
	if len(rest) > 3 {
		parts := strings.Split(string(rest[3:]), " -> ")
		for len(parts) > 0 && parts[len(parts)-1] == "" {
			parts = parts[:len(parts)-1]
		}
		if len(parts) > 0 {
			name = parts[len(parts)-1]
		}
	}
	if strings.HasPrefix(name, `"`) && strings.HasSuffix(name, `"`) {
		inner := ""
		if len(name) >= 2 {
			inner = name[1 : len(name)-1]
		}
		return unquote(inner)
	}
	return name
}

// unquote undoes git's C quoting: \NNN in octal is a byte, \n \t \" \\ their
// character, any other escaped character itself. An octal byte past 255
// cannot be a character, and a byte past ASCII cannot join a name that
// already holds UTF-8: Ruby raises for both.
func unquote(name string) string {
	var out strings.Builder
	last := 0
	high := !asciiOnly(name)
	for _, m := range gitEscape.FindAllStringSubmatchIndex(name, -1) {
		out.WriteString(name[last:m[0]])
		if m[2] >= 0 {
			n, _ := new(big.Int).SetString(name[m[2]:m[3]], 8)
			v := n.Int64()
			if v > 255 {
				raise("out of char range")
			}
			if v >= 0x80 && high {
				raise("incompatible character encodings")
			}
			out.WriteByte(byte(v))
		} else {
			c := name[m[4]:m[5]]
			if v, ok := gitEscapes[c]; ok {
				c = v
			}
			out.WriteString(c)
		}
		last = m[1]
	}
	out.WriteString(name[last:])
	return out.String()
}

// mtimesOf is the file's time, or a new directory's and each of its files':
// git lists a new directory as one entry, and editing a file in it does not
// change the directory's own time.
func (r *repository) mtimesOf(path, name string) []*time.Time {
	here := rubyish.Join(path, name)
	if !strings.HasSuffix(name, "/") {
		return []*time.Time{r.mtime(here)}
	}
	dir := strings.TrimSuffix(here, "/")
	times := []*time.Time{r.mtime(dir)}
	files := r.sys.FilesUnder(dir, statLimit)
	if len(files) > statLimit {
		files = files[:statLimit]
	}
	for _, f := range files {
		times = append(times, r.mtime(f))
	}
	return times
}

// expandPath is File.expand_path(path, dir); what Ruby raises on (a "~"
// with no home) ends the run.
func expandPath(s System, path, dir string) string {
	expanded, err := rubyish.ExpandPath(path, dir, "/", s.Getenv)
	if err != nil {
		raise(err.Error())
	}
	return expanded
}

// seconds is Time#- as Ruby computes it: the nanoseconds between, as a
// Float, divided by 1e9.
func seconds(a, b time.Time) float64 {
	ns := new(big.Int).Mul(big.NewInt(a.Unix()-b.Unix()), big.NewInt(1e9))
	ns.Add(ns, big.NewInt(int64(a.Nanosecond()-b.Nanosecond())))
	f, _ := new(big.Float).SetInt(ns).Float64()
	return f / 1e9
}

// floorInt is Float#floor; truncInt is Float#to_i.
func floorInt(f float64) int64 { return clampInt(math.Floor(f)) }

func truncInt(f float64) int64 { return clampInt(math.Trunc(f)) }

func clampInt(f float64) int64 {
	switch {
	case f >= math.MaxInt64:
		return math.MaxInt64
	case f <= math.MinInt64:
		return math.MinInt64
	}
	return int64(f)
}

// iso8601 is Time#utc.iso8601: whole seconds, "Z".
func iso8601(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

// inParallel runs work(0..n-1) on at most jobs goroutines; a crash in one
// is raised again once all are done, as Thread#join raises it.
func inParallel(n, jobs int, work func(i int)) {
	if jobs > n {
		jobs = n
	}
	next := make(chan int, n)
	for i := 0; i < n; i++ {
		next <- i
	}
	close(next)
	var wg sync.WaitGroup
	var once sync.Once
	var failure any
	for j := 0; j < jobs; j++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if p := recover(); p != nil {
					once.Do(func() { failure = p })
				}
			}()
			for i := range next {
				work(i)
			}
		}()
	}
	wg.Wait()
	if failure != nil {
		panic(failure)
	}
}
