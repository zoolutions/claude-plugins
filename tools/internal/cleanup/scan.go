package cleanup

import (
	"encoding/json"
	"io/fs"
	"slices"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/machine"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/worktrees"
)

// suffix marks a worktree moved aside for removal.
const suffix = ".machine-removing"

// item is one worktree (or a directory git does not know), classed.
type item struct {
	Class   string
	Token   string
	Reasons []string
	Repo    string
	Path    string
	Branch  *string
	Head    *string
	PR      *prInfo
	Idle    *int64
	SizeKB  *int64
	Ignored []ignoredFile
	Setup   *string
}

type prInfo struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Base   string `json:"base"`
}

// scan is one invocation's answer. unchecked: something could not be asked.
type scan struct {
	items     []*item
	notes     []string
	unchecked bool
}

type collector struct {
	*env
	g          *guard
	opts       *options
	procs      processes
	readable   bool
	folders    []string
	registered map[string]bool // every worktree and primary checkout, by real path
	links      map[string]clonedLinks
	unchecked  bool
}

type clonedLinks struct {
	links   []link
	problem string
}

// collect scans and classifies; nothing is read from an earlier run.
func (e *env) collect(opts *options) (*scan, *collector) {
	g := newGuard(e.system)
	// Read before the scan, whose own git commands name the worktrees.
	procs := readProcesses(g, e.uid, e.isAgent)
	cwd, err := g.Getwd()
	if err != nil {
		cwd = "/"
	}
	found := worktrees.ScanAll(worktrees.Machine(g), opts.root,
		worktrees.Options{Cwd: cwd, Size: opts.size, Launcher: "flow-tools"})
	var config []string
	if dir := xdg(g, "XDG_CONFIG_HOME", ".config"); dir != "" {
		config = machine.ScratchRoots(dir)
	}
	c := &collector{env: e, g: g, opts: opts, procs: procs, readable: procs.readable && found.ProcessesRead,
		folders: automaticFolders(g, opts.root, config), registered: map[string]bool{}, links: map[string]clonedLinks{}}
	for _, repo := range found.Repos {
		c.registered[e.realpath(repo.Repo)] = true
		for _, entry := range repo.Worktrees {
			c.registered[e.realpath(entry.Path)] = true
		}
	}
	result := &scan{}
	for _, repo := range found.Repos {
		for _, entry := range repo.Worktrees {
			result.items = append(result.items, c.item(repo, entry))
		}
		for _, m := range repo.Manual {
			// The shared scan lists every link, a registered worktree's too.
			if slices.ContainsFunc(repo.Worktrees, func(w *worktrees.Entry) bool { return w.Path == m.Path }) {
				continue
			}
			result.items = append(result.items, &item{Class: "unregistered", Repo: repo.Repo, Path: m.Path,
				Reasons: []string{"git does not know it"}})
		}
	}
	sortItems(result.items)
	result.notes = g.notes()
	if !c.readable {
		result.notes = append(result.notes, "the process list could not be read")
	}
	result.unchecked = c.unchecked || len(result.notes) > 0
	return result, c
}

func (c *collector) item(repo *worktrees.Report, entry *worktrees.Entry) *item {
	it := &item{Repo: repo.Repo, Path: entry.Path, Branch: entry.Branch, Head: entry.Head, Idle: entry.IdleSeconds,
		SizeKB: entry.SizeKB, Setup: repo.Setup}
	head := ""
	if entry.Head != nil {
		head = *entry.Head
	}
	real := c.realpath(entry.Path)
	f := facts{Shared: entry.Verdict, SharedReason: entry.Reason, ProcessesRead: c.readable, Branch: entry.Branch, Head: head,
		Idle: entry.IdleSeconds, Floor: c.opts.olderThan, Setup: repo.Setup != nil}
	c.unchecked = c.unchecked || entry.Verdict == "unknown"
	if strings.HasSuffix(entry.Path, suffix) {
		f.Keep = append(f.Keep, "left by an interrupted removal; restore it with: git -C "+shellQuote(repo.Repo)+
			" worktree move "+shellQuote(entry.Path)+" "+shellQuote(strings.TrimSuffix(entry.Path, suffix)))
	}
	if entry.Verdict != "prunable" && !kept(entry.Verdict) && c.readable {
		c.gather(&f, it, real)
	}
	it.Class, it.Reasons = classify(f)
	it.Ignored, it.Idle = f.Ignored, f.Idle
	if it.Class == "ask" {
		branch := ""
		if it.Branch != nil {
			branch = *it.Branch
		}
		it.Token = tokenOf(real, head, branch, it.Class, it.Reasons, it.Ignored)
	}
	return it
}

// gather fills what only a worktree not yet kept is asked.
func (c *collector) gather(f *facts, it *item, real string) {
	keep := func(reason string) { f.Keep = append(f.Keep, reason) }
	failed := func(reason string) { c.unchecked = true; keep(reason) }

	if info, err := c.system.Lstat(it.Path); err != nil {
		failed("could not read " + it.Path)
		return
	} else if info.Mode()&fs.ModeSymlink != 0 {
		keep("the registered path is a symlink")
		return
	}
	if c.procs.names(it.Path) || c.procs.names(real) {
		keep("a process command line names it")
	}
	hidden, submodules, err := c.hiddenEdits(c.g, it.Path)
	if err != nil {
		failed(err.Error())
	}
	if len(hidden) > 0 {
		keep("edits hidden from git status (skip-worktree, assume-unchanged or a clean filter): " + listed(hidden))
	}
	if submodules {
		keep("it has submodules")
	}
	for other := range c.registered {
		if other != real && inside(other, real) {
			keep("holds another registered worktree or clone: " + other)
			break
		}
	}
	reasons, incomplete := c.checkTree(real)
	f.Keep = append(f.Keep, reasons...)
	c.unchecked = c.unchecked || incomplete

	clone := c.realpath(it.Repo)
	links, ok := c.links[clone]
	if !ok {
		links.links, links.problem = c.linksOf(clone, c.registered)
		c.links[clone] = links
	}
	if links.problem != "" {
		failed(links.problem)
	}
	for _, l := range links.links {
		if inside(l.target, real) {
			keep("the primary checkout links into it: " + l.path)
			break
		}
	}
	if f.Ignored, err = c.ignoredIn(c.g, it.Repo, it.Path); err != nil {
		failed(err.Error())
	}
	c.weigh(f, it, c.procs)
}

// weigh fills what decides between safe and ask, for the worktree at it.Path.
// The recheck asks it again: a PR or a session may have opened since.
func (c *collector) weigh(f *facts, it *item, procs processes) {
	clone, real := c.realpath(it.Repo), c.realpath(it.Path)
	f.Idle = c.idleSince(it.Path, f.Idle, f.Ignored)
	f.AutoFolder = underAny(real, c.folders) || underAny(real, []string{clone + "/.claude/worktrees"})
	f.Session = procs.session(clone, c.system.Realpath)
	f.HiddenSessions = hiddenSessions(c.system.Platform(), procs.pid1)
	f.Default = c.defaultBranch(it.Repo)
	if f.Branch != nil {
		f.PRs, f.PRsOK = c.pullRequests(it.Repo, *f.Branch)
		c.unchecked = c.unchecked || !f.PRsOK
		it.PR = shownPR(f.PRs, f.Head)
	}
}

// idleSince is the shortest of the shared idle time and the time since the
// worktree's HEAD, its reflog or an ignored file changed.
func (c *collector) idleSince(path string, shared *int64, ignored []ignoredFile) *int64 {
	dir := git(c.g, path, "rev-parse", "--absolute-git-dir")
	if shared == nil || !dir.OK() {
		return nil
	}
	idle := *shared
	now := c.system.Now()
	newer := func(seconds float64) { idle = min(idle, max(0, int64(seconds))) }
	gitdir := strings.TrimRight(string(dir.Stdout), "\n")
	for _, name := range []string{"/HEAD", "/logs/HEAD"} {
		if info, err := c.system.Stat(gitdir + name); err == nil {
			newer(now.Sub(info.ModTime()).Seconds())
		}
	}
	for _, file := range ignored {
		newer(now.Sub(file.Mtime).Seconds())
	}
	return &idle
}

// defaultBranch is origin's, "" when the clone does not say: a guess is no
// proof.
func (c *collector) defaultBranch(clone string) string {
	ref := git(c.g, clone, "symbolic-ref", "refs/remotes/origin/HEAD")
	name, ok := strings.CutPrefix(strings.TrimSpace(string(ref.Stdout)), "refs/remotes/origin/")
	if !ref.OK() || !ok {
		return ""
	}
	return name
}

func (c *collector) pullRequests(clone, branch string) ([]pullRequest, bool) {
	r := c.g.Run(sys.RunOpts{Dir: clone, Argv: []string{"gh", "pr", "list", "--head", branch, "--state", "all",
		"--json", "number,state,headRefOid,baseRefName"}})
	var prs []pullRequest
	if !r.OK() || json.Unmarshal(r.Stdout, &prs) != nil {
		return nil, false
	}
	return prs, true
}

// shownPR is the open one, else one at HEAD, else the first gh named.
func shownPR(prs []pullRequest, head string) *prInfo {
	var shown *pullRequest
	for i, pr := range prs {
		if pr.State == "OPEN" {
			shown = &prs[i]
			break
		}
		if shown == nil || shown.Head != head && pr.Head == head {
			shown = &prs[i]
		}
	}
	if shown == nil {
		return nil
	}
	return &prInfo{shown.Number, shown.State, shown.Base}
}
