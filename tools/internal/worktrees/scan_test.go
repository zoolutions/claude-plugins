package worktrees

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

const root = "/code"

// machineOf is a root of clones, each path → its origin URL.
func machineOf(t *testing.T, clones map[string]string) *fake {
	f := newFake(t)
	f.on(defaultLsof2(), 0, lsofArgv...)
	byParent := map[string][]string{}
	for path, origin := range clones {
		f.dir(path, path+"/.git")
		f.on(origin+"\n", 0, "git", "-C", path, "remote", "get-url", "origin")
		f.on(z("worktree "+path+"\nHEAD "+h(0)+"\nbranch refs/heads/main\n"), 0, "git", "-C", path, "worktree", "list", "--porcelain", "-z")
		parent := dirname(path)
		byParent[parent] = append(byParent[parent], path)
		if parent != root {
			byParent[root] = append(byParent[root], parent)
		}
	}
	for parent, kids := range byParent {
		sort.Strings(kids)
		var uniq []string
		for _, k := range kids {
			if len(uniq) == 0 || uniq[len(uniq)-1] != k {
				uniq = append(uniq, k)
			}
		}
		f.list(parent, uniq...)
	}
	return f
}

func defaultLsof2() string { return *defaultLsof() }

func all(f *fake) *Scan { return ScanAll(f, root, scanOpts("/elsewhere")) }

func ncPaths(scan *Scan) []string {
	out := []string{}
	for _, n := range scan.NotCanonical {
		out = append(out, n.Path)
	}
	sort.Strings(out)
	return out
}

func TestScanAll(t *testing.T) {
	t.Run("all_discovers_clones_shallowly", func(t *testing.T) {
		f := machineOf(t, map[string]string{"/code/acme/app": "git@github.com:acme/app.git", "/code/solo": "https://github.com/me/solo"})
		scan := all(f)
		targets := map[string]bool{}
		for _, argv := range f.argvs() {
			if argv[0] == "git" {
				targets[argv[2]] = true
			}
		}
		eq(t, targets, map[string]bool{"/code/acme/app": true, "/code/solo": true})
		eq(t, []int{f.count("lsof"), f.count("gh"), scan.Clones}, []int{1, 0, 2})
		// Only the root and its children are listed: never inside a checkout.
		for _, l := range f.listed {
			if strings.Count(l, "/") > 2 && !strings.Contains(l, ".claude/worktrees") {
				t.Errorf("listed %s", l)
			}
		}
	})
	t.Run("all_finds_duplicates_across_url_forms", func(t *testing.T) {
		f := machineOf(t, map[string]string{"/code/acme/app": "git@github.com:Acme/App.git", "/code/other/app": "https://github.com/acme/app",
			"/code/old/app-copy": "ssh://git@github.com/acme/app.git"})
		eq(t, all(f).Duplicates, []Duplicate{{"acme/app", []string{"/code/acme/app", "/code/old/app-copy", "/code/other/app"}}})
	})
	t.Run("numbered_clones_beside_their_primary_are_parallel_not_duplicates", func(t *testing.T) {
		f := machineOf(t, map[string]string{"/code/acme/app": "git@github.com:acme/app.git", "/code/acme/app-2": "git@github.com:acme/app.git",
			"/code/acme/app-3": "https://github.com/acme/app.git"})
		scan := all(f)
		eq(t, scan.Duplicates, []Duplicate{})
		eq(t, scan.Parallel, []Parallel{{"/code/acme/app", []string{"/code/acme/app-2", "/code/acme/app-3"}}})
		eq(t, scan.NotCanonical, []NotCanonical{})
	})
	t.Run("a_numbered_clone_elsewhere_is_a_duplicate", func(t *testing.T) {
		f := machineOf(t, map[string]string{"/code/acme/app": "git@github.com:acme/app.git", "/code/old/app-2": "git@github.com:acme/app.git"})
		eq(t, all(f).Duplicates[0].Clones, []string{"/code/acme/app", "/code/old/app-2"})
	})
	t.Run("a_numbered_clone_of_a_primary_that_is_not_utf8_is_parallel", func(t *testing.T) {
		primary, slot := "/code/acme/caf\xe9", "/code/acme/caf\xe9-2"
		f := machineOf(t, map[string]string{primary: "git@github.com:acme/cafe.git", slot: "git@github.com:acme/cafe.git"})
		scan := all(f)
		eq(t, scan.Parallel, []Parallel{{primary, []string{slot}}})
		eq(t, scan.Duplicates, []Duplicate{})
	})
	t.Run("all_survives_a_clone_folder_that_is_not_utf8", func(t *testing.T) {
		f := machineOf(t, map[string]string{"/code/acme/caf\xe9": "git@github.com:acme/cafe.git", "/code/acme/cafe-2": "git@github.com:acme/cafe.git"})
		code, out, _ := cliRun(f, nil, "--all", "--root", root, "--cwd", "/elsewhere")
		eq(t, code, 0)
		if !strings.Contains(out, "/code/acme/caf\ufffd") {
			t.Errorf("out = %s", out)
		}
	})
	t.Run("not_canonical_unless_owner_folder_or_alias_folder", func(t *testing.T) {
		f := machineOf(t, map[string]string{"/code/Acme/App": "git@github.com:acme/app.git", "/code/zoo/lib": "git@github.com:zoolutions/lib.git",
			"/code/zoo/kit": "git@github.com:zoolutions/kit.git", "/code/mixed/one": "git@github.com:a/one.git",
			"/code/mixed/two": "git@github.com:b/two.git", "/code/acme/renamed": "git@github.com:acme/real-name.git",
			"/code/top": "git@github.com:me/top.git"})
		scan := all(f)
		eq(t, ncPaths(scan), []string{"/code/acme/renamed", "/code/mixed/one", "/code/mixed/two", "/code/top"})
		for _, n := range scan.NotCanonical {
			if n.Path == "/code/acme/renamed" {
				eq(t, []string{n.Origin, n.Expected}, []string{"acme/real-name", "/code/acme/real-name"})
			}
		}
	})
	t.Run("an_alias_folder_is_the_owner_most_of_its_clones_have", func(t *testing.T) {
		f := machineOf(t, map[string]string{"/code/manza/app": "git@github.com:getmanza/app.git", "/code/manza/api": "git@github.com:getmanza/api.git",
			"/code/manza/web": "git@github.com:getmanza/web.git", "/code/manza/zazu": "git@github.com:getzazu/zazu.git"})
		eq(t, ncPaths(all(f)), []string{"/code/manza/zazu"})
	})
	t.Run("numbered_slots_do_not_make_a_majority", func(t *testing.T) {
		f := machineOf(t, map[string]string{"/code/co/a": "git@github.com:x/a.git", "/code/co/a-2": "git@github.com:x/a.git",
			"/code/co/a-3": "git@github.com:x/a.git", "/code/co/b": "git@github.com:y/b.git", "/code/co/c": "git@github.com:y/c.git"})
		eq(t, ncPaths(all(f)), []string{"/code/co/a"})
	})
	t.Run("an_owner_folder_is_no_alias_for_another_owner", func(t *testing.T) {
		f := machineOf(t, map[string]string{"/code/y/a": "git@github.com:x/a.git", "/code/y/b": "git@github.com:x/b.git", "/code/y/c": "git@github.com:y/c.git"})
		eq(t, ncPaths(all(f)), []string{"/code/y/a", "/code/y/b"})
	})
	t.Run("all_reports_worktrees_of_every_clone", func(t *testing.T) {
		app := "/code/acme/app"
		x := app + "/.claude/worktrees/x"
		f := machineOf(t, map[string]string{app: "git@github.com:acme/app.git"})
		f.on(z("worktree "+app+"\nHEAD "+h(0)+"\nbranch refs/heads/main\n\nworktree "+x+"\nHEAD "+hx("a")+"\nbranch refs/heads/x\n"), 0,
			"git", "-C", app, "worktree", "list", "--porcelain", "-z")
		f.on("[]", 0, gh...)
		f.dir(x)
		f.on("", 0, "git", "--no-optional-locks", "-C", x, "status", "--porcelain", "--untracked-files=normal")
		f.on(app+"/.git/worktrees/x\n", 0, "git", "-C", x, "rev-parse", "--absolute-git-dir")
		f.on("", 0, "git", "-C", x, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
		f.on("refs/remotes/origin/main\n", 0, "git", "-C", app, "symbolic-ref", "refs/remotes/origin/HEAD")
		f.on("", 0, "git", "-C", app, "merge-base", "--is-ancestor", hx("a"), "origin/main")
		scan := all(f)
		eq(t, len(scan.Repos), 1)
		eq(t, []string{scan.Repos[0].Repo, scan.Repos[0].Worktrees[0].Verdict}, []string{app, "removable"})
	})
	t.Run("a_broken_clone_is_skipped_not_fatal", func(t *testing.T) {
		app := "/code/acme/app"
		f := machineOf(t, map[string]string{app: "git@github.com:acme/app.git", "/code/acme/broken": "git@github.com:acme/broken.git"})
		f.on("", 128, "git", "-C", "/code/acme/broken", "worktree", "list", "--porcelain", "-z")
		f.on(z("worktree "+app+"\nHEAD "+h(0)+"\nbranch refs/heads/main\n\nworktree "+app+"/.claude/worktrees/x\nHEAD "+hx("a")+"\nbranch refs/heads/x\nlocked\n"), 0,
			"git", "-C", app, "worktree", "list", "--porcelain", "-z")
		f.dir(app + "/.claude/worktrees/x")
		f.on("[]", 0, gh...)
		scan := all(f)
		eq(t, scan.Clones, 2)
		eq(t, len(scan.Repos), 1)
		eq(t, scan.Repos[0].Repo, app)
	})
	// No glob pattern is ever built from a path: a root or a folder named
	// with a glob character lists literally, and a dot name is skipped.
	t.Run("the_scans_escape_their_fixed_paths", func(t *testing.T) {
		f := newFake(t)
		f.on(defaultLsof2(), 0, lsofArgv...)
		ScanAll(f, "/code/[x]", scanOpts("/elsewhere"))
		eq(t, f.listed, []string{"/code/[x]"})
	})
	t.Run("a_non_ascii_root_from_a_c_locale_still_flags_a_clone_directly_under_it", func(t *testing.T) {
		r := "/caf\u00e9"
		f := newFake(t)
		f.on(defaultLsof2(), 0, lsofArgv...)
		f.list(r, r+"/top")
		f.dir(r+"/top", r+"/top/.git")
		f.on("git@github.com:me/top.git\n", 0, "git", "-C", r+"/top", "remote", "get-url", "origin")
		f.on(z("worktree "+r+"/top\nHEAD "+h(0)+"\nbranch refs/heads/main\n"), 0, "git", "-C", r+"/top", "worktree", "list", "--porcelain", "-z")
		system := sysfake.New()
		system.Env["LC_ALL"] = "C"
		var stdout, stderr strings.Builder
		eq(t, run(system, f, []string{"--all", "--root", r, "--cwd", "/elsewhere", "--json"}, &stdout, &stderr), 0)
		var doc struct {
			NotCanonical []struct{ Path string } `json:"not_canonical"`
		}
		json.Unmarshal([]byte(stdout.String()), &doc)
		eq(t, len(doc.NotCanonical), 1)
		eq(t, doc.NotCanonical[0].Path, r+"/top")
	})
	t.Run("normalising_origins", func(t *testing.T) {
		for _, url := range []string{"https://github.com/Acme/App.git", "git@github.com:acme/app", "ssh://git@github.com/acme/app.git", "https://github.com/acme/app/"} {
			eq(t, *normalizeOrigin(url), "acme/app", url)
		}
		eq(t, normalizeOrigin("  \n"), (*string)(nil))
		eq(t, *normalizeOrigin("https://GitLab.com/A/B.git//"), "https://gitlab.com/a/b")
	})
}
