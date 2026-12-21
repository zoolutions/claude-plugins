package worktrees

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func eq(t *testing.T, got, want any, what ...any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v: got %#v, want %#v", what, got, want)
	}
}

func lsofOf(lines ...string) *string {
	s := fmt.Sprintf("p%d\nfcwd\nn/elsewhere\n", self) + strings.Join(lines, "")
	return &s
}

func proc(pid int, cwd string) string { return fmt.Sprintf("p%d\nfcwd\nn%s\n", pid, cwd) }

// The verdicts, first match wins (worktrees_test.rb → verdicts).
func TestVerdicts(t *testing.T) {
	t.Run("the_main_checkout_is_never_listed", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{})
		var got []string
		for _, e := range entries(t, f) {
			got = append(got, e.Path)
		}
		eq(t, got, []string{trees + "/a"})
	})
	t.Run("current_contains_the_given_cwd", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{})
		e := verdictOf(t, f, "a", trees+"/a/lib")
		eq(t, e.Verdict, "current")
		eq(t, e.Commands, []string{})
	})
	t.Run("in_use_lists_the_pids_inside_and_respects_path_boundaries", func(t *testing.T) {
		f := repo(t, []wt{tree("b", hx("b"), anc(0)), tree("b-2", hx("c"), anc(0))},
			repoOpts{lsof: lsofOf(proc(77, trees+"/b/app"), proc(78, trees+"/b-2"))})
		b := verdictOf(t, f, "b")
		eq(t, b.Verdict, "in-use")
		eq(t, b.Pids, []int64{77})
		eq(t, verdictOf(t, f, "b-2").Pids, []int64{78})
	})
	t.Run("a_process_cwd_spelled_differently_still_counts", func(t *testing.T) {
		nfd, nfc := trees+"/cafe\u0301", trees+"/caf\u00e9"
		f := repo(t, []wt{tree("x", hx("a"), anc(0), at(nfc))}, repoOpts{lsof: lsofOf(proc(71, nfd+"/lib"))})
		f.resolve(nfd+"/lib", nfc+"/lib", true)
		e := entries(t, f)[0]
		eq(t, []any{e.Verdict, e.Pids}, []any{"in-use", []int64{71}})
	})
	t.Run("lsof_runs_under_utf8_and_its_escapes_are_decoded", func(t *testing.T) {
		f := repo(t, []wt{tree("x", hx("a"), anc(0), at(trees+"/caf\u00e9"))},
			repoOpts{lsof: lsofOf(proc(72, trees+`/caf\xc3\xa9`))})
		eq(t, entries(t, f)[0].Pids, []int64{72})
		for _, c := range f.calls {
			if c.argv[0] == "lsof" {
				eq(t, c.env, []string{"LC_ALL=en_US.UTF-8"})
			}
		}
	})
	t.Run("lsof_backslash_and_control_escapes_are_decoded_in_one_pass", func(t *testing.T) {
		paths := map[string]string{"back": trees + `/back\slash`, "tab": trees + "/tab\there", "lit": trees + `/lit\x41`}
		var ws []wt
		for _, name := range []string{"back", "tab", "lit"} {
			ws = append(ws, tree(name, hx("a"), anc(0), at(paths[name])))
		}
		f := repo(t, ws, repoOpts{lsof: lsofOf(proc(81, trees+`/back\\slash`), proc(82, trees+`/tab\there`),
			proc(83, trees+`/lit\\x41`))})
		got := map[string][]int64{}
		for _, e := range entries(t, f) {
			got[e.Path] = e.Pids
		}
		eq(t, []any{got[paths["back"]], got[paths["tab"]], got[paths["lit"]]}, []any{[]int64{81}, []int64{82}, []int64{83}})
	})
	t.Run("an_ascii_cwd_is_taken_as_printed", func(t *testing.T) {
		f := repo(t, []wt{tree("x", hx("a"), anc(0))}, repoOpts{lsof: lsofOf(proc(74, "/mnt/link"))})
		f.resolve("/mnt/link", trees+"/x")
		eq(t, entries(t, f)[0].Pids, []int64{})
	})
	t.Run("a_proc_cwd_is_taken_as_the_kernel_gives_it", func(t *testing.T) {
		f := repo(t, []wt{tree("x", hx("a"), anc(0))}, repoOpts{platform: "linux"})
		f.globs["/proc/[0-9]*"] = []string{fmt.Sprintf("/proc/%d", self), "/proc/94"}
		f.link(fmt.Sprintf("/proc/%d/cwd", self), "/elsewhere").link("/proc/94/cwd", "/mnt/link")
		f.resolve("/mnt/link", trees+"/x")
		eq(t, entries(t, f)[0].Pids, []int64{})
	})
	t.Run("a_proc_link_not_tagged_utf8_does_not_crash", func(t *testing.T) {
		f := repo(t, []wt{tree("x", hx("a"), anc(0), at(trees+"/caf\u00e9"))}, repoOpts{platform: "linux"})
		f.globs["/proc/[0-9]*"] = []string{fmt.Sprintf("/proc/%d", self), "/proc/93"}
		f.link(fmt.Sprintf("/proc/%d/cwd", self), "/elsewhere").link("/proc/93/cwd", trees+"/caf\xc3\xa9")
		eq(t, entries(t, f)[0].Pids, []int64{93})
	})
	t.Run("a_worktree_named_with_a_newline_is_read_whole", func(t *testing.T) {
		f := repo(t, []wt{tree("new\nline", hx("a"), detached, anc(0))}, repoOpts{})
		f.on("worktree "+main_+"\x00HEAD "+h(0)+"\x00branch refs/heads/main\x00\x00worktree "+trees+"/new\nline\x00HEAD "+hx("a")+"\x00detached\x00",
			0, "git", "-C", main_, "worktree", "list", "--porcelain", "-z")
		eq(t, verdictOf(t, f, "new\nline").Verdict, "removable")
		eq(t, report(t, f).Manual, []Manual{})
	})
	t.Run("the_plain_listing_is_read_when_git_has_no_z", func(t *testing.T) {
		f := repo(t, []wt{tree("x", hx("a"), anc(0))}, repoOpts{})
		f.on("", 129, "git", "-C", main_, "worktree", "list", "--porcelain", "-z")
		f.on(porcelain([]wt{tree("x", hx("a"))}), 0, "git", "-C", main_, "worktree", "list", "--porcelain")
		eq(t, verdictOf(t, f, "x").Verdict, "removable")
	})
	t.Run("prunable_when_registered_but_gone", func(t *testing.T) {
		f := repo(t, []wt{tree("gone", hx("d"), missing, prunable), tree("missing", hx("e"), missing)}, repoOpts{})
		eq(t, verdictOf(t, f, "gone").Verdict, "prunable")
		eq(t, verdictOf(t, f, "missing").Verdict, "prunable")
		eq(t, verdictOf(t, f, "gone").Commands, []string{})
		if cmds := report(t, f).Commands; !strings.Contains(strings.Join(cmds, "\n"), "git -C "+main_+" worktree prune") {
			t.Errorf("commands = %q", cmds)
		}
	})
	t.Run("locked_is_kept", func(t *testing.T) {
		f := repo(t, []wt{tree("l", hx("f"), anc(0), locked)}, repoOpts{})
		eq(t, verdictOf(t, f, "l").Verdict, "locked")
	})
	t.Run("fresh_is_kept_while_its_agent_may_be_starting", func(t *testing.T) {
		f := repo(t, []wt{tree("agent-1a2b", hx("a"), br("worktree-agent-1a2b"), anc(0), made(600e9))}, repoOpts{})
		e := verdictOf(t, f, "agent-1a2b")
		eq(t, []any{e.Verdict, e.Reason}, []any{"fresh", "made 10 min ago; an agent may be starting in it"})
		eq(t, e.Commands, []string{})
	})
	t.Run("dirty_counts_untracked_files_and_a_failed_status", func(t *testing.T) {
		f := repo(t, []wt{tree("u", hx("a"), anc(0), status("?? notes.md\n")), tree("s", hx("b"), anc(0), statusExit(128))}, repoOpts{})
		u := verdictOf(t, f, "u")
		eq(t, []any{u.Verdict, u.Reason, *u.Dirty}, []any{"dirty", "1 uncommitted or untracked file", true})
		s := verdictOf(t, f, "s")
		eq(t, []any{s.Verdict, s.Reason, s.Dirty}, []any{"dirty", "git status failed", (*bool)(nil)})
	})
	t.Run("open_pr_is_kept", func(t *testing.T) {
		f := repo(t, []wt{tree("o", hx("a"), br("feat-x"), anc(1))}, repoOpts{prs: []map[string]any{pr(12, "OPEN", "feat-x", hx("a"))}})
		e := verdictOf(t, f, "o")
		eq(t, []any{e.Verdict, e.Reason}, []any{"open-pr", "PR #12 is open"})
		eq(t, *e.PR, PR{int64(12), "OPEN"})
	})
	t.Run("an_open_pr_on_a_reused_branch_name_wins", func(t *testing.T) {
		f := repo(t, []wt{tree("r", hx("a"), br("fix"), anc(1))},
			repoOpts{prs: []map[string]any{pr(3, "MERGED", "fix", hx("a")), pr(40, "OPEN", "fix", h(9))}})
		eq(t, verdictOf(t, f, "r").Verdict, "open-pr")
	})
	t.Run("unpushed_when_the_merged_head_differs_or_nothing_reached_main", func(t *testing.T) {
		f := repo(t, []wt{tree("m", hx("a"), br("merged-ahead"), anc(1)), tree("n", hx("b"), br("no-pr"), anc(1))},
			repoOpts{prs: []map[string]any{pr(5, "MERGED", "merged-ahead", hx("c"))}})
		m := verdictOf(t, f, "m")
		eq(t, []any{m.Verdict, m.Reason}, []any{"unpushed", "PR #5 merged at ccccccc, but HEAD is aaaaaaa"})
		n := verdictOf(t, f, "n")
		eq(t, []any{n.Verdict, n.Reason}, []any{"unpushed", "no PR, and HEAD is not on origin/main"})
	})
	t.Run("unknown_when_gh_fails_and_head_is_not_on_the_default_branch", func(t *testing.T) {
		f := repo(t, []wt{tree("k", hx("a"), anc(1)), tree("j", hx("b"), anc(0)), tree("pr-4", hx("c"), detached, anc(1))}, repoOpts{ghStatus: 1})
		k := verdictOf(t, f, "k")
		eq(t, []any{k.Verdict, k.Reason}, []any{"unknown", "gh pr list failed and HEAD is not on origin/main"})
		eq(t, verdictOf(t, f, "j").Verdict, "removable")
		eq(t, verdictOf(t, f, "pr-4").Verdict, "unknown")
	})
	t.Run("unknown_when_the_ancestry_check_errors", func(t *testing.T) {
		f := repo(t, []wt{tree("e", hx("a"), anc(128))}, repoOpts{})
		e := verdictOf(t, f, "e")
		eq(t, []any{e.Verdict, e.Reason}, []any{"unknown", "git could not compare HEAD with origin/main"})
	})
	t.Run("removable_squash_merged_closed_detached_and_stale", func(t *testing.T) {
		f := repo(t, []wt{tree("sq", hx("a"), br("squashed"), anc(1)), tree("cl", hx("b"), br("dropped"), anc(1)),
			tree("de", hx("c"), detached, anc(0)), tree("st", hx("d"), br("stale"), anc(0))},
			repoOpts{prs: []map[string]any{pr(7, "MERGED", "squashed", hx("a")), pr(8, "CLOSED", "dropped", hx("b"))}})
		want := map[string]string{"sq": "PR #7 merged; HEAD is its head", "cl": "PR #8 closed; HEAD is its head",
			"de": "detached at a commit already on origin/main", "st": "no PR; nothing ahead of origin/main"}
		for name, reason := range want {
			e := verdictOf(t, f, name)
			eq(t, []any{e.Verdict, e.Reason}, []any{"removable", reason}, name)
		}
		eq(t, *verdictOf(t, f, "sq").PR, PR{int64(7), "MERGED"})
	})
	t.Run("a_merged_pr_beside_an_older_one_on_the_same_name_matches_by_head", func(t *testing.T) {
		f := repo(t, []wt{tree("f", hx("a"), br("fix"), anc(1))},
			repoOpts{prs: []map[string]any{pr(2, "MERGED", "fix", h(1)), pr(9, "MERGED", "fix", hx("a"))}})
		e := verdictOf(t, f, "f")
		eq(t, []any{e.Verdict, e.PR.Number}, []any{"removable", int64(9)})
	})
	t.Run("nothing_is_removable_when_the_process_list_is_unreadable", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{lsof: ptr("")})
		e := verdictOf(t, f, "a")
		eq(t, []any{e.Verdict, e.Reason}, []any{"unknown", "the process list could not be read"})
		eq(t, e.Commands, []string{})
	})
	t.Run("the_default_branch_comes_from_origin_head_else_main", func(t *testing.T) {
		f := repo(t, []wt{tree("t", hx("a"), anc(0))}, repoOpts{defaultRef: ptr("refs/remotes/origin/trunk\n")})
		eq(t, *report(t, f).DefaultBranch, "trunk")
		eq(t, verdictOf(t, f, "t").Verdict, "removable")
		f = repo(t, []wt{tree("t", hx("a"), anc(0))}, repoOpts{defaultRef: ptr("")})
		eq(t, *report(t, f).DefaultBranch, "main")
	})
	t.Run("untracked_files_count_whatever_the_config_says", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{})
		report(t, f)
		for _, argv := range f.argvs() {
			if strings.Contains(strings.Join(argv, " "), " status ") {
				eq(t, argv, []string{"git", "--no-optional-locks", "-C", trees + "/a", "status", "--porcelain", "--untracked-files=normal"})
			}
		}
	})
	t.Run("a_stopped_rebase_merge_or_bisect_is_kept_as_dirty", func(t *testing.T) {
		f := repo(t, []wt{tree("rb", hx("a"), detached, anc(0), operation("rebase-merge")),
			tree("mg", hx("b"), anc(0), operation("MERGE_HEAD")), tree("bi", hx("c"), anc(0), operation("BISECT_LOG"))}, repoOpts{})
		rb := verdictOf(t, f, "rb")
		eq(t, []any{rb.Verdict, rb.Reason}, []any{"dirty", "a rebase in progress"})
		eq(t, verdictOf(t, f, "mg").Reason, "a merge in progress")
		eq(t, verdictOf(t, f, "bi").Reason, "a bisect in progress")
	})
	t.Run("a_finished_worktree_outside_the_clone_gets_no_command", func(t *testing.T) {
		f := repo(t, []wt{tree("hand", hx("a"), br("release-1"), anc(0), at("/code/acme/app-hand"))}, repoOpts{})
		rep := report(t, f)
		e := rep.Worktrees[0]
		eq(t, []any{e.Verdict, e.Reason}, []any{"removable", "no PR; nothing ahead of origin/main; outside .claude/worktrees, so no sweep removes it: a person decides"})
		eq(t, e.Commands, []string{})
		eq(t, rep.Commands, []string{})
	})
	t.Run("a_detached_worktree_is_matched_to_its_pr_by_head", func(t *testing.T) {
		f := repo(t, []wt{tree("pr-31", hx("a"), detached, anc(1)), tree("review-32", hx("b"), detached, anc(1))},
			repoOpts{prs: []map[string]any{pr(31, "MERGED", "feat", hx("a")), pr(32, "OPEN", "other", hx("b"))}})
		e := verdictOf(t, f, "pr-31")
		eq(t, []any{e.Verdict, *e.PR}, []any{"removable", PR{int64(31), "MERGED"}})
		eq(t, verdictOf(t, f, "review-32").Verdict, "open-pr")
	})
	t.Run("a_branch_behind_its_merged_pr_head_is_removable", func(t *testing.T) {
		f := repo(t, []wt{tree("b", hx("a"), br("behind"), anc(1)), tree("x", hx("b"), br("ahead"), anc(1))},
			repoOpts{prs: []map[string]any{pr(8, "MERGED", "behind", hx("c")), pr(9, "MERGED", "ahead", hx("d"))}})
		f.on("", 0, "git", "-C", main_, "merge-base", "--is-ancestor", hx("a"), hx("c"))
		f.on("", 1, "git", "-C", main_, "merge-base", "--is-ancestor", hx("b"), hx("d"))
		e := verdictOf(t, f, "b")
		eq(t, []any{e.Verdict, e.Reason}, []any{"removable", "PR #8 merged; HEAD is behind PR #8's head"})
		eq(t, verdictOf(t, f, "x").Verdict, "unpushed")
	})
	t.Run("a_setup_line_of_none_is_not_quoted", func(t *testing.T) {
		f := repo(t, []wt{tree("st", hx("d"), br("stale"), anc(0))}, repoOpts{agents: "- **Worktree setup:** none\n"})
		e := verdictOf(t, f, "st")
		eq(t, e.Verdict, "removable")
		eq(t, e.Commands, []string{"git -C " + main_ + " worktree remove " + trees + "/st && git -C " + main_ + " branch -D stale"})
	})
}

// Each pair of neighbours, the earlier wins (worktrees_test.rb → precedence).
func TestPrecedence(t *testing.T) {
	t.Run("current_wins_over_in_use", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{lsof: lsofOf(proc(70, trees+"/a"))})
		eq(t, verdictOf(t, f, "a", trees+"/a").Verdict, "current")
	})
	t.Run("in_use_wins_over_prunable_and_prunable_over_locked", func(t *testing.T) {
		f := repo(t, []wt{tree("gone", hx("a"), missing, prunable), tree("lp", hx("b"), missing, prunable, locked)},
			repoOpts{lsof: lsofOf(proc(70, trees+"/gone"))})
		eq(t, verdictOf(t, f, "gone").Verdict, "in-use")
		eq(t, verdictOf(t, f, "lp").Verdict, "prunable")
	})
	t.Run("locked_wins_over_fresh_and_fresh_over_dirty", func(t *testing.T) {
		f := repo(t, []wt{tree("lf", hx("a"), anc(0), locked, made(60e9)), tree("fd", hx("b"), anc(0), made(60e9), status("?? x\n"))}, repoOpts{})
		eq(t, verdictOf(t, f, "lf").Verdict, "locked")
		eq(t, verdictOf(t, f, "fd").Verdict, "fresh")
	})
	t.Run("dirty_wins_over_open_pr_and_open_pr_over_an_ancestor", func(t *testing.T) {
		f := repo(t, []wt{tree("dp", hx("a"), br("dp"), anc(1), status(" M x\n")), tree("oa", hx("b"), br("oa"), anc(0))},
			repoOpts{prs: []map[string]any{pr(1, "OPEN", "dp", hx("a")), pr(2, "OPEN", "oa", hx("b"))}})
		eq(t, verdictOf(t, f, "dp").Verdict, "dirty")
		eq(t, verdictOf(t, f, "oa").Verdict, "open-pr")
	})
	t.Run("a_merged_or_closed_pr_with_another_head_is_unpushed_unless_head_is_on_main", func(t *testing.T) {
		f := repo(t, []wt{tree("m", hx("a"), br("m"), anc(1)), tree("c", hx("b"), br("c"), anc(1)), tree("on", hx("f"), br("on"), anc(0))},
			repoOpts{prs: []map[string]any{pr(5, "MERGED", "m", hx("c")), pr(6, "CLOSED", "c", hx("d")), pr(7, "MERGED", "on", hx("e"))}})
		eq(t, verdictOf(t, f, "m").Verdict, "unpushed")
		c := verdictOf(t, f, "c")
		eq(t, []any{c.Verdict, *c.PR}, []any{"unpushed", PR{int64(6), "CLOSED"}})
		on := verdictOf(t, f, "on")
		eq(t, []any{on.Verdict, *on.PR, on.Reason}, []any{"removable", PR{int64(7), "MERGED"}, "PR #7 merged; nothing ahead of origin/main"})
	})
	t.Run("the_scripts_own_process_never_keeps_a_worktree", func(t *testing.T) {
		own := fmt.Sprintf("p%d\nfcwd\nn%s/a\n", self, trees)
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{lsof: &own})
		e := verdictOf(t, f, "a")
		eq(t, []any{e.Pids, e.Verdict}, []any{[]int64{}, "removable"})
	})
	t.Run("fresh_means_under_an_hour", func(t *testing.T) {
		f := repo(t, []wt{tree("young", hx("a"), anc(0), made(59*60e9)), tree("old", hx("b"), anc(0), made(61*60e9))}, repoOpts{})
		eq(t, verdictOf(t, f, "young").Verdict, "fresh")
		eq(t, verdictOf(t, f, "old").Verdict, "removable")
	})
}
