package worktrees

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Size, activity, patch merges, ignored files (worktrees_test.rb).
func TestSizeActivityPatchIgnored(t *testing.T) {
	t.Run("size_comes_from_du_and_the_total_is_what_safe_to_remove_frees", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(1), kb(2048)), tree("b", hx("b"), anc(0), kb(3*1024*1024)), tree("c", hx("c"), anc(1), status("?? x\n"), kb(500))}, repoOpts{})
		f.on("", 0, "git", "-C", main_, "merge-base", "origin/main", hx("a"))
		rep := report(t, f)
		sizes := map[string]int64{}
		for _, e := range rep.Worktrees {
			sizes[basename(e.Path)] = *e.SizeKB
		}
		eq(t, sizes, map[string]int64{"a": 2048, "b": 3 * 1024 * 1024, "c": 500})
		eq(t, *rep.Freed, Freed{3 * 1024 * 1024, 0})
		_, out, _ := cliRun(f, nil, "--repo", main_, "--cwd", "/elsewhere")
		if !strings.Contains(out, "Safe to remove (frees 3.0G):") || !regexp.MustCompile(`\ba\b.*\b2M\b`).MatchString(out) {
			t.Errorf("out = %s", out)
		}
	})
	t.Run("du_runs_under_a_time_limit_and_a_failure_prints_a_question_mark", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0), noKB), tree("b", hx("b"), anc(0), kb(10))}, repoOpts{})
		f.on("", 124, "du", "-sk", trees+"/a")
		_, out, _ := cliRun(f, nil, "--repo", main_, "--cwd", "/elsewhere")
		if verdictOf(t, f, "a").SizeKB != nil {
			t.Error("a size")
		}
		if !strings.Contains(out, "Safe to remove (frees at least 10K, 1 unmeasured):") || !regexp.MustCompile(`worktrees/a .* \? `).MatchString(out) {
			t.Errorf("out = %s", out)
		}
		for _, c := range f.calls {
			if c.argv[0] == "du" {
				eq(t, c.argv, []string{"du", "-sk", c.argv[2]})
			}
		}
	})
	t.Run("no_size_runs_no_du", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{})
		_, out, _ := cliRun(f, nil, "--repo", main_, "--cwd", "/elsewhere", "--no-size", "--json")
		eq(t, f.count("du"), 0)
		var doc struct {
			Repos []map[string]any `json:"repos"`
		}
		json.Unmarshal([]byte(out), &doc)
		eq(t, doc.Repos[0]["freed_kb"], nil)
		eq(t, doc.Repos[0]["worktrees"].([]any)[0].(map[string]any)["size_kb"], nil)
	})
	t.Run("last_activity_is_the_newest_of_commit_index_and_uncommitted_files", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(1), age(5), status(" M app.rb\n?? new.txt\n"))}, repoOpts{})
		f.file(trees+"/a/.git", "gitdir: "+main_+"/.git/worktrees/a\n", now.Add(-30*dayDur))
		f.file(main_+"/.git/worktrees/a/index", "", now.Add(-2*dayDur))
		f.file(trees+"/a/app.rb", "", now.Add(-5*time.Hour))
		f.file(trees+"/a/new.txt", "", now.Add(-9*time.Hour))
		e := verdictOf(t, f, "a")
		eq(t, []any{*e.IdleSeconds, *e.AgeDays, *e.LastActivity}, []any{int64(5 * 3600), int64(5), "2026-12-16T07:00:00Z"})
		_, out, _ := cliRun(f, nil, "--repo", main_, "--cwd", "/elsewhere")
		if !regexp.MustCompile(`\b5d\s+5h\b`).MatchString(out) {
			t.Errorf("out = %s", out)
		}
	})
	t.Run("activity_ages_print_as_minutes_hours_days", func(t *testing.T) {
		eq(t, []string{idle(12 * 60), idle(5*3600 + 59), idle(3*day + 5)}, []string{"12m", "5h", "3d"})
	})
	t.Run("activity_reads_only_the_listed_files_and_never_walks_a_tree", func(t *testing.T) {
		var lines []string
		for i := 1; i <= 300; i++ {
			lines = append(lines, fmt.Sprintf("?? f%d\n", i))
		}
		f := repo(t, []wt{tree("a", hx("a"), anc(1), status(strings.Join(lines, "")))}, repoOpts{})
		verdictOf(t, f, "a")
		for _, l := range f.listed {
			if strings.Contains(l, "worktrees/a") {
				t.Errorf("listed %s", l)
			}
		}
	})
	t.Run("a_squash_merge_is_removable_without_gh_and_says_why", func(t *testing.T) {
		f := patchFixture(t, patch{})
		e := verdictOf(t, f, "sq")
		eq(t, []any{e.Verdict, e.Reason}, []any{"removable", "no PR; merged by squash: its changes are on origin/main"})
		if len(e.Commands) == 0 {
			t.Error("no commands")
		}
	})
	t.Run("a_rebase_merge_where_every_commit_is_on_main_is_removable", func(t *testing.T) {
		f := patchFixture(t, patch{cherry: "- aaa\n- bbb\n"})
		e := verdictOf(t, f, "sq")
		eq(t, []any{e.Verdict, e.Reason}, []any{"removable", "no PR; merged by rebase: its changes are on origin/main"})
	})
	t.Run("one_commit_not_on_main_keeps_a_branch_unpushed", func(t *testing.T) {
		f := patchFixture(t, patch{cherry: "- aaa\n+ bbb\n", mine: "px", theirs: []string{"p0"}})
		eq(t, verdictOf(t, f, "sq").Verdict, "unknown")
	})
	t.Run("a_branch_whose_changes_are_not_on_main_stays_unpushed_when_gh_works", func(t *testing.T) {
		f := patchFixture(t, patch{mine: "px", theirs: []string{"p0"}})
		f.on("[]", 0, gh...)
		eq(t, verdictOf(t, f, "sq").Verdict, "unpushed")
	})
	t.Run("a_squash_merge_does_not_override_a_dirty_tree", func(t *testing.T) {
		f := patchFixture(t, patch{})
		f.on(" M a\n", 0, "git", "--no-optional-locks", "-C", trees+"/sq", "status", "--porcelain", "--untracked-files=normal")
		eq(t, verdictOf(t, f, "sq").Verdict, "dirty")
	})
	t.Run("a_closed_pr_with_other_commits_whose_changes_are_on_main_is_removable", func(t *testing.T) {
		f := patchFixture(t, patch{})
		body, _ := json.Marshal([]map[string]any{pr(5, "MERGED", "feature", hx("e"))})
		f.on(string(body), 0, gh...)
		f.on("", 1, "git", "-C", main_, "merge-base", "--is-ancestor", hx("d"), hx("e"))
		e := verdictOf(t, f, "sq")
		eq(t, []any{e.Verdict, e.Reason}, []any{"removable", "PR #5 merged; merged by squash: its changes are on origin/main"})
	})
	t.Run("ignored_files_that_are_not_regenerable_and_differ_keep_a_worktree", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0), ignoredFiles(".env\x00node_modules/\x00config/master.key\x00log/\x00tmp/\x00"))}, repoOpts{})
		f.same[[2]string{trees + "/a/config/master.key", main_ + "/config/master.key"}] = true
		e := verdictOf(t, f, "a")
		eq(t, []any{e.Verdict, e.Ignored, e.Reason}, []any{"ignored-files", []string{".env"}, "holds ignored files the primary checkout lacks or has different: .env"})
		eq(t, e.Commands, []string{})
	})
	t.Run("an_ignored_file_identical_to_the_primarys_is_a_copy_not_work", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0), ignoredFiles(".env\x00"))}, repoOpts{})
		f.same[[2]string{trees + "/a/.env", main_ + "/.env"}] = true
		eq(t, verdictOf(t, f, "a").Verdict, "removable")
	})
	t.Run("an_ignored_folder_is_compared_file_by_file", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0), ignoredFiles("secrets/\x00"))}, repoOpts{})
		f.trees[trees+"/a/secrets"] = []string{trees + "/a/secrets/k1", trees + "/a/secrets/k2"}
		f.same[[2]string{trees + "/a/secrets/k1", main_ + "/secrets/k1"}] = true
		eq(t, verdictOf(t, f, "a").Verdict, "ignored-files")
		f.same[[2]string{trees + "/a/secrets/k2", main_ + "/secrets/k2"}] = true
		eq(t, verdictOf(t, f, "a").Verdict, "removable")
	})
	t.Run("ignored_files_are_only_looked_for_when_the_worktree_would_be_removable", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(1), ignoredFiles(".env\x00"))}, repoOpts{})
		eq(t, verdictOf(t, f, "a").Verdict, "unpushed")
		for _, argv := range f.argvs() {
			if strings.Contains(strings.Join(argv, " "), "ls-files") {
				t.Error("ran ls-files")
			}
		}
	})
	t.Run("a_failed_ignored_listing_is_unknown_not_removable", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{})
		f.on("", 128, "git", "-C", trees+"/a", "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
		e := verdictOf(t, f, "a")
		eq(t, []any{e.Verdict, e.Reason}, []any{"unknown", "git could not list the ignored files"})
	})
}

type patch struct {
	cherry string
	mine   string
	theirs []string
}

// patchFixture: a squash merge leaves the branch's commits off the default
// branch by hash; patch-id finds its changes there without gh.
func patchFixture(t *testing.T, p patch) *fake {
	head, base := hx("d"), h(9)
	if p.mine == "" {
		p.mine = "p1"
	}
	if p.theirs == nil {
		p.theirs = []string{"p0", "p1"}
	}
	f := repo(t, []wt{tree("sq", head, br("feature"), anc(1))}, repoOpts{ghStatus: 1})
	f.on(base+"\n", 0, "git", "-C", main_, "merge-base", "origin/main", head)
	f.on(p.cherry, 0, "git", "-C", main_, "cherry", "origin/main", head)
	f.on("DIFF-MINE\n", 0, "git", "-C", main_, "diff", "--no-ext-diff", base, head)
	f.on("LOG-THEIRS\n", 0, "git", "-C", main_, "log", "-p", "--no-ext-diff", "--no-merges", "-n", "300", base+"..origin/main")
	f.hook = func(argv []string, stdin []byte) (Result, bool) {
		if key(argv...) != key("git", "-C", main_, "patch-id", "--stable") {
			return Result{}, false
		}
		if string(stdin) == "DIFF-MINE\n" {
			return Result{p.mine + " " + h(0) + "\n", 0}, true
		}
		var out strings.Builder
		for _, id := range p.theirs {
			out.WriteString(id + " " + h(1) + "\n")
		}
		return Result{out.String(), 0}, true
	}
	return f
}
