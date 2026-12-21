package worktrees

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

var now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

const (
	dayDur = 24 * time.Hour
	main_  = "/code/acme/app"
	trees  = main_ + "/.claude/worktrees"
	self   = 4242
)

var gh = []string{"gh", "pr", "list", "--state", "all", "--limit", "1000", "--json", "number,state,headRefName,headRefOid"}

// allowed is the only commands the script may run (#58): everything else,
// mutating or not, fails the test that ran it.
var allowed = []*regexp.Regexp{
	regexp.MustCompile(`\Agit -C \S+ worktree list --porcelain( -z)?\z`),
	regexp.MustCompile(`(?s)\Agit --no-optional-locks -C .+ status --porcelain --untracked-files=normal\z`),
	regexp.MustCompile(`(?s)\Agit -C .+ log -1 --format=%ct\z`),
	regexp.MustCompile(`\Agit -C \S+ merge-base --is-ancestor [0-9a-fA-F]+ (origin/\S+|[0-9a-fA-F]+)\z`),
	regexp.MustCompile(`(?s)\Agit -C .+ rev-parse (--show-toplevel|--absolute-git-dir)\z`),
	regexp.MustCompile(`\Agit -C \S+ remote get-url origin\z`),
	regexp.MustCompile(`\Agit -C \S+ symbolic-ref refs/remotes/origin/HEAD\z`),
	regexp.MustCompile(`\Agh pr list --state all --limit [0-9]+ --json number,state,headRefName,headRefOid\z`),
	regexp.MustCompile(`\Alsof -n -P -w -b -O -d cwd -Fpn\z`),
	regexp.MustCompile(`(?s)\Adu -sk .+\z`),
	regexp.MustCompile(`\Agit -C \S+ merge-base origin/\S+ [0-9a-fA-F]+\z`),
	regexp.MustCompile(`\Agit -C \S+ cherry origin/\S+ [0-9a-fA-F]+\z`),
	regexp.MustCompile(`\Agit -C \S+ diff --no-ext-diff [0-9a-fA-F]+ [0-9a-fA-F]+\z`),
	regexp.MustCompile(`\Agit -C \S+ log -p --no-ext-diff --no-merges -n [0-9]+ [0-9a-fA-F]+\.\.origin/\S+\z`),
	regexp.MustCompile(`\Agit -C \S+ patch-id --stable\z`),
	regexp.MustCompile(`(?s)\Agit -C .+ ls-files --others --ignored --exclude-standard --directory -z\z`),
}

type call struct {
	argv  []string
	dir   string
	env   []string
	stdin []byte
}

// fake is a git, gh, lsof and filesystem that answer from tables and
// record every call. An unknown command does not start (127), so the code
// can only lean on what a test sets up.
type fake struct {
	mu       sync.Mutex
	platform string
	runs     map[string]Result
	dirs     map[string]bool
	files    map[string]string
	mtimes   map[string]time.Time
	children map[string][]string
	globs    map[string][]string
	links    map[string]string
	real     map[string]string
	symlinks map[string]bool
	trees    map[string][]string
	same     map[[2]string]bool
	env      map[string]string
	hook     func(argv []string, stdin []byte) (Result, bool)

	calls   []call
	checked []string
	listed  []string
}

func newFake(t *testing.T) *fake {
	f := &fake{platform: "macos", runs: map[string]Result{}, dirs: map[string]bool{}, files: map[string]string{},
		mtimes: map[string]time.Time{}, children: map[string][]string{}, globs: map[string][]string{},
		links: map[string]string{}, real: map[string]string{}, symlinks: map[string]bool{},
		trees: map[string][]string{}, same: map[[2]string]bool{}, env: map[string]string{}}
	t.Cleanup(func() {
		for _, c := range f.calls {
			line := rubyish.Scrub([]byte(strings.Join(c.argv, " ")))
			ok := false
			for _, re := range allowed {
				if re.MatchString(line) {
					ok = true
					break
				}
			}
			if !ok {
				t.Errorf("the scan ran a command off the list: %q", line)
			}
		}
	})
	return f
}

func key(argv ...string) string { return strings.Join(argv, "\x00") }

func (f *fake) on(out string, status int, argv ...string) *fake {
	f.runs[key(argv...)] = Result{out, status}
	return f
}

func (f *fake) dir(paths ...string) *fake {
	for _, p := range paths {
		f.dirs[p] = true
	}
	return f
}

func (f *fake) file(path, text string, mtime ...time.Time) *fake {
	f.files[path] = text
	if len(mtime) > 0 {
		f.mtimes[path] = mtime[0]
	}
	return f
}

// list is Ruby's glob_result("<dir>/*", paths).
func (f *fake) list(dir string, paths ...string) *fake {
	f.children[dir] = paths
	return f
}

func (f *fake) link(path, target string) *fake {
	f.links[path] = target
	return f
}

// resolve makes path's realpath target: a symlink unless plain, a plain
// directory whose realpath is spelled differently (macOS composes a
// decomposed name).
func (f *fake) resolve(path, target string, plain ...bool) *fake {
	f.real[path] = target
	if len(plain) == 0 || !plain[0] {
		f.symlinks[path] = true
	}
	return f
}

func (f *fake) Run(argv []string, opts RunOpts) Result {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{append([]string(nil), argv...), opts.Dir, opts.Env, opts.Stdin})
	if f.hook != nil {
		if r, ok := f.hook(argv, opts.Stdin); ok {
			return r
		}
	}
	if r, ok := f.runs[key(argv...)]; ok {
		return r
	}
	return Result{"", 127}
}

func (f *fake) FilesUnder(dir string, _ int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.trees[dir]
}

func (f *fake) SameFile(left, right string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.same[[2]string{left, right}]
}

func (f *fake) IsDir(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checked = append(f.checked, path)
	return f.dirs[path]
}

func (f *fake) IsFile(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.files[path]
	return ok
}

func (f *fake) Read(path string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	text, ok := f.files[path]
	return text, ok
}

func (f *fake) Mtime(path string) (time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.mtimes[path]
	return t, ok
}

func (f *fake) Realpath(path string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if real, ok := f.real[path]; ok {
		return real
	}
	return path
}

func (f *fake) Readlink(path string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	target, ok := f.links[path]
	return target, ok
}

func (f *fake) IsSymlink(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.symlinks[path]
}

func (f *fake) Children(dir string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listed = append(f.listed, dir)
	paths := append([]string(nil), f.children[dir]...)
	sort.Strings(paths)
	return paths
}

func (f *fake) Glob(pattern string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.globs[pattern]
}

func (f *fake) Now() time.Time   { return now }
func (f *fake) Pid() int         { return self }
func (f *fake) Platform() string { return f.platform }

func (f *fake) Getenv(key string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.env[key]
	return v, ok
}

func (f *fake) argvs() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.calls {
		out = append(out, c.argv)
	}
	return out
}

func (f *fake) count(first string) int {
	n := 0
	for _, argv := range f.argvs() {
		if argv[0] == first {
			n++
		}
	}
	return n
}

// --- fixtures ---------------------------------------------------------------

// wt is one worktree of a fixture repository.
type wt struct {
	name, head string
	branch     *string
	path       string
	status     string
	statusExit int
	ancestor   int
	missing    bool
	locked     bool
	prunable   bool
	ageDays    int
	made       time.Duration
	operation  string
	kb         *int64
	ignored    string
}

type wopt func(*wt)

func tree(name, head string, opts ...wopt) wt {
	b := "issue-" + name
	w := wt{name: name, head: head, branch: &b, ancestor: 1, ageDays: 3, made: 30 * dayDur, kb: ptr(int64(100))}
	for _, o := range opts {
		o(&w)
	}
	return w
}

func br(name string) wopt          { return func(w *wt) { w.branch = &name } }
func detached(w *wt)               { w.branch = nil }
func anc(status int) wopt          { return func(w *wt) { w.ancestor = status } }
func at(path string) wopt          { return func(w *wt) { w.path = path } }
func status(out string) wopt       { return func(w *wt) { w.status = out } }
func statusExit(code int) wopt     { return func(w *wt) { w.statusExit = code } }
func missing(w *wt)                { w.missing = true }
func locked(w *wt)                 { w.locked = true }
func prunable(w *wt)               { w.prunable = true }
func age(days int) wopt            { return func(w *wt) { w.ageDays = days } }
func made(ago time.Duration) wopt  { return func(w *wt) { w.made = ago } }
func operation(name string) wopt   { return func(w *wt) { w.operation = name } }
func kb(n int64) wopt              { return func(w *wt) { w.kb = &n } }
func noKB(w *wt)                   { w.kb = nil }
func ignoredFiles(out string) wopt { return func(w *wt) { w.ignored = out } }

func (w wt) at() string {
	if w.path != "" {
		return w.path
	}
	return trees + "/" + w.name
}

// repoOpts is the repository's own answers.
type repoOpts struct {
	prs        []map[string]any
	ghStatus   int
	lsof       *string
	lsofStatus int
	defaultRef *string
	agents     string
	platform   string
}

func defaultLsof() *string { return ptr(fmt.Sprintf("p%d\nfcwd\nn/elsewhere\n", self)) }

// repo is one repository: its main checkout and the worktrees given.
func repo(t *testing.T, worktrees []wt, o repoOpts) *fake {
	f := newFake(t)
	if o.platform != "" {
		f.platform = o.platform
	}
	if o.lsof == nil && o.lsofStatus == 0 {
		o.lsof = defaultLsof()
	}
	def := "refs/remotes/origin/main\n"
	if o.defaultRef != nil {
		def = *o.defaultRef
	}
	f.dir(main_)
	f.on(z(porcelain(worktrees)), 0, "git", "-C", main_, "worktree", "list", "--porcelain", "-z")
	if def == "" {
		f.on("", 128, "git", "-C", main_, "symbolic-ref", "refs/remotes/origin/HEAD")
	} else {
		f.on(def, 0, "git", "-C", main_, "symbolic-ref", "refs/remotes/origin/HEAD")
	}
	prs := o.prs
	if prs == nil {
		prs = []map[string]any{}
	}
	body, _ := json.Marshal(prs)
	f.on(string(body), o.ghStatus, gh...)
	if o.lsof == nil {
		f.on("", 1, lsofArgv...)
	} else {
		f.on(*o.lsof, o.lsofStatus, lsofArgv...)
	}
	if o.agents != "" {
		f.file(main_+"/AGENTS.md", o.agents)
	}
	branch := "main"
	if def != "" {
		branch = strings.TrimPrefix(rubyish.Strip(def), "refs/remotes/origin/")
	}
	for _, w := range worktrees {
		path := w.at()
		if w.missing {
			continue
		}
		f.dir(path)
		gitdir := main_ + "/.git/worktrees/" + w.name
		f.file(path+"/.git", "gitdir: "+gitdir+"\n", now.Add(-w.made))
		f.on(w.status, w.statusExit, "git", "--no-optional-locks", "-C", path, "status", "--porcelain", "--untracked-files=normal")
		f.on(gitdir+"\n", 0, "git", "-C", path, "rev-parse", "--absolute-git-dir")
		if w.operation != "" {
			f.file(gitdir+"/"+w.operation, "")
		}
		if w.kb != nil {
			f.on(fmt.Sprintf("%d\t%s\n", *w.kb, path), 0, "du", "-sk", path)
		}
		f.on(w.ignored, 0, "git", "-C", path, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
		f.on(fmt.Sprintf("%d\n", now.Add(-time.Duration(w.ageDays)*dayDur).Unix()), 0, "git", "-C", path, "log", "-1", "--format=%ct")
		f.on("", w.ancestor, "git", "-C", main_, "merge-base", "--is-ancestor", w.head, "origin/"+branch)
	}
	return f
}

// z is the listing as -z prints it: every line ends in NUL; the system
// scrubs what a command prints.
func z(text string) string { return rubyish.Scrub([]byte(strings.ReplaceAll(text, "\n", "\x00"))) }

func porcelain(worktrees []wt) string {
	blocks := []string{"worktree " + main_ + "\nHEAD " + strings.Repeat("0", 40) + "\nbranch refs/heads/main\n"}
	for _, w := range worktrees {
		lines := []string{"worktree " + w.at(), "HEAD " + w.head}
		if w.branch != nil {
			lines = append(lines, "branch refs/heads/"+*w.branch)
		} else {
			lines = append(lines, "detached")
		}
		if w.locked {
			lines = append(lines, "locked")
		}
		if w.prunable {
			lines = append(lines, "prunable gitdir file points to non-existent location")
		}
		blocks = append(blocks, strings.Join(lines, "\n")+"\n")
	}
	return strings.Join(blocks, "\n")
}

func pr(number any, state, branch, oid string) map[string]any {
	return map[string]any{"number": number, "state": state, "headRefName": branch, "headRefOid": oid}
}

func scanOpts(cwd string) Options {
	return Options{Cwd: cwd, Size: true, Launcher: "flow-tools"}
}

func report(t *testing.T, f *fake, cwd ...string) *Report {
	t.Helper()
	dir := "/elsewhere"
	if len(cwd) > 0 {
		dir = cwd[0]
	}
	scan, err := ScanRepo(f, ptr(main_), scanOpts(dir))
	if err != nil {
		t.Fatal(err)
	}
	return scan.Repos[0]
}

func entries(t *testing.T, f *fake, cwd ...string) []*Entry {
	t.Helper()
	return report(t, f, cwd...).Worktrees
}

func verdictOf(t *testing.T, f *fake, name string, cwd ...string) *Entry {
	t.Helper()
	for _, e := range entries(t, f, cwd...) {
		if e.Path == trees+"/"+name {
			return e
		}
	}
	t.Fatalf("%s is not listed", name)
	return nil
}

func h(n int) string { return strings.Repeat(fmt.Sprint(n), 40) }

func hx(c string) string { return strings.Repeat(c, 40) }

// cliRun runs the command line against the fake, with sysfake for the
// working directory and the environment.
func cliRun(f *fake, env map[string]string, args ...string) (int, string, string) {
	system := sysfake.New()
	system.Env["LANG"] = "en_US.UTF-8"
	for k, v := range env {
		system.Env[k] = v
	}
	var stdout, stderr bytes.Buffer
	code := run(system, f, args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func paths(manual []Manual) []string {
	out := []string{}
	for _, m := range manual {
		out = append(out, m.Path)
	}
	return out
}
