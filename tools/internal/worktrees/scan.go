package worktrees

import (
	"regexp"
	"sort"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// Result is the whole scan: one repository's report, or with --all every
// clone's under a root and how the clones relate.
type Scan struct {
	All          bool
	Root         string
	Clones       int
	Repos        []*Report
	Duplicates   []Duplicate
	Parallel     []Parallel
	NotCanonical []NotCanonical
	// ProcessesRead is whether the process list was read whole. No output
	// carries it.
	ProcessesRead bool
}

// Duplicate is clones of one origin that are not numbered slots.
type Duplicate struct {
	Origin string
	Clones []string
}

// Parallel is <repo>-<n> beside its primary <repo>, the same origin: one
// slot per concurrent session, kept on purpose.
type Parallel struct {
	Primary string
	Clones  []string
}

// NotCanonical is a clone neither at <root>/<owner>/<repo> nor in its
// owner's alias folder.
type NotCanonical struct {
	Path     string
	Origin   string
	Expected string
}

// ScanRepo is one repository: repo, else the one cwd is in.
func ScanRepo(s System, repo *string, opts Options) (*Scan, error) {
	path := ""
	if repo != nil {
		path = *repo
	} else {
		top, err := toplevel(opts.Cwd, s)
		if err != nil {
			return nil, err
		}
		path = top
	}
	processes := loadProcesses(s)
	rep, err := newRepository(path, s, opts, processes).report()
	if err != nil {
		return nil, err
	}
	return &Scan{Repos: []*Report{rep}, ProcessesRead: processes.Readable()}, nil
}

// toplevel keeps a trailing space: git prints the top level with one
// newline, and a name may end in a space.
func toplevel(cwd string, s System) (string, error) {
	top := s.Run([]string{"git", "-C", cwd, "rev-parse", "--show-toplevel"}, RunOpts{})
	if !top.OK() {
		return "", notARepository{cwd}
	}
	return rubyish.Chomp(top.Out), nil
}

// ScanAll finds clones at <root>/*/.git and <root>/*/*/.git only, never
// inside a checkout, and works through them on a few goroutines.
func ScanAll(s System, root string, opts Options) *Scan {
	processes := loadProcesses(s)
	var clones []string
	seen := map[string]bool{}
	add := func(dir string) {
		if s.IsDir(rubyish.Join(dir, ".git")) && !seen[dir] {
			seen[dir] = true
			clones = append(clones, dir)
		}
	}
	top := s.Children(root)
	for _, dir := range top {
		add(dir)
	}
	for _, dir := range top {
		for _, sub := range s.Children(dir) {
			add(sub)
		}
	}
	sort.Strings(clones)

	origins := make([]*string, len(clones))
	inParallel(len(clones), workers, func(i int) { origins[i] = origin(clones[i], s) })
	reports := make([]*Report, len(clones))
	inParallel(len(clones), workers, func(i int) {
		if rep, err := newRepository(clones[i], s, opts, processes).report(); err == nil {
			reports[i] = rep
		}
	})
	result := &Scan{All: true, Root: root, Clones: len(clones), Repos: []*Report{}, ProcessesRead: processes.Readable()}
	for _, rep := range reports {
		if rep != nil && (len(rep.Worktrees) > 0 || len(rep.Manual) > 0) {
			result.Repos = append(result.Repos, rep)
		}
	}
	groups := byOrigin(clones, origins)
	result.Parallel = parallelClones(groups)
	result.Duplicates = duplicates(groups, result.Parallel)
	result.NotCanonical = notCanonical(root, clones, origins, result.Parallel)
	return result
}

func origin(clone string, s System) *string {
	url := s.Run([]string{"git", "-C", clone, "remote", "get-url", "origin"}, RunOpts{})
	if !url.OK() {
		return nil
	}
	return normalizeOrigin(url.Out)
}

type originGroup struct {
	origin string
	paths  []string
}

// byOrigin is the clones with an origin, grouped by it, each group's paths
// sorted, the groups sorted by origin.
func byOrigin(clones []string, origins []*string) []originGroup {
	index := map[string]int{}
	var groups []originGroup
	for i, clone := range clones {
		if origins[i] == nil {
			continue
		}
		o := *origins[i]
		if _, ok := index[o]; !ok {
			index[o] = len(groups)
			groups = append(groups, originGroup{origin: o})
		}
		g := &groups[index[o]]
		g.paths = append(g.paths, clone)
	}
	for i := range groups {
		sort.Strings(groups[i].paths)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].origin < groups[j].origin })
	return groups
}

var numbered = regexp.MustCompile(`\A(.+)-([0-9]+)\z`)

func parallelClones(groups []originGroup) []Parallel {
	result := []Parallel{}
	for _, g := range groups {
		index := map[string]int{}
		var found []Parallel
		for _, path := range g.paths {
			m := numbered.FindStringSubmatch(basename(path))
			if m == nil {
				continue
			}
			primary := rubyish.Join(dirname(path), m[1])
			if !contains(g.paths, primary) {
				continue
			}
			if _, ok := index[primary]; !ok {
				index[primary] = len(found)
				found = append(found, Parallel{Primary: primary})
			}
			p := &found[index[primary]]
			p.Clones = append(p.Clones, path)
		}
		for i := range found {
			sort.Strings(found[i].Clones)
		}
		result = append(result, found...)
	}
	return result
}

func slots(parallel []Parallel) []string {
	var all []string
	for _, p := range parallel {
		all = append(all, p.Clones...)
	}
	return all
}

func duplicates(groups []originGroup, parallel []Parallel) []Duplicate {
	taken := slots(parallel)
	result := []Duplicate{}
	for _, g := range groups {
		rest := []string{}
		for _, path := range g.paths {
			if !contains(taken, path) {
				rest = append(rest, path)
			}
		}
		if len(rest) > 1 {
			result = append(result, Duplicate{g.origin, rest})
		}
	}
	return result
}

// notCanonical is a clone not at <root>/<owner>/<repo>, nor <repo> in an
// alias folder: one named for none of its owners, where most of the
// repositories have that owner (a fork beside them does not undo it;
// numbered slots count once).
func notCanonical(root string, clones []string, origins []*string, parallel []Parallel) []NotCanonical {
	taken := slots(parallel)
	folders := map[string][]string{}
	for i, clone := range clones {
		if !isGitHub(origins[i]) {
			continue
		}
		folder := dirname(clone)
		if !contains(folders[folder], *origins[i]) {
			folders[folder] = append(folders[folder], *origins[i])
		}
	}
	owners := map[string][]string{}
	for folder, list := range folders {
		for _, o := range list {
			owner, _, _ := strings.Cut(o, "/")
			owners[folder] = append(owners[folder], owner)
		}
	}
	type pair struct {
		path   string
		origin *string
	}
	pairs := make([]pair, len(clones))
	for i := range clones {
		pairs[i] = pair{clones[i], origins[i]}
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].path < pairs[j].path })
	result := []NotCanonical{}
	for _, p := range pairs {
		if contains(taken, p.path) || !isGitHub(p.origin) {
			continue
		}
		owner, name, _ := strings.Cut(*p.origin, "/")
		folder := dirname(p.path)
		if canonical(p.path, name, folder, root, owner, owners[folder]) {
			continue
		}
		result = append(result, NotCanonical{p.path, *p.origin, rubyish.Join(rubyish.Join(root, owner), name)})
	}
	return result
}

func canonical(path, name, folder, root, owner string, folderOwners []string) bool {
	if folder == root || !caseEqual(basename(path), name) {
		return false
	}
	named := basename(folder)
	if caseEqual(named, owner) {
		return true
	}
	for _, other := range folderOwners {
		if caseEqual(named, other) {
			return false
		}
	}
	count := 0
	for _, o := range folderOwners {
		if o == owner {
			count++
		}
	}
	return count*2 > len(folderOwners)
}

// caseEqual is a.casecmp(b).zero?: ASCII letters fold, nothing else does.
func caseEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}
