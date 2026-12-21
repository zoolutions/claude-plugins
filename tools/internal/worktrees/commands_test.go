package worktrees

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// The JSON shape and the commands (worktrees_test.rb).
func TestCommands(t *testing.T) {
	t.Run("the_json_shape", func(t *testing.T) {
		f := repo(t, []wt{tree("sq", hx("a"), br("squashed"), anc(1), age(12))}, repoOpts{prs: []map[string]any{pr(7, "MERGED", "squashed", hx("a"))}})
		code, out, _ := cliRun(f, nil, "--repo", main_, "--cwd", "/elsewhere", "--json")
		eq(t, code, 0)
		var doc struct {
			Repos []struct {
				Worktrees []map[string]any `json:"worktrees"`
			} `json:"repos"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatal(err)
		}
		entry := doc.Repos[0].Worktrees[0]
		var keys []string
		for k := range entry {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		want := []string{"age_days", "branch", "commands", "dirty", "idle_seconds", "ignored", "last_activity", "path", "pids", "pr", "reason", "repo", "size_kb", "verdict"}
		eq(t, keys, want)
		eq(t, entry["pr"], map[string]any{"number": float64(7), "state": "MERGED"})
		eq(t, []any{entry["age_days"], entry["repo"], entry["dirty"]}, []any{float64(12), main_, false})
		// The script's key order, as pretty_generate writes it.
		order := []string{`"path"`, `"repo"`, `"branch"`, `"pr"`, `"dirty"`, `"age_days"`, `"last_activity"`, `"idle_seconds"`,
			`"size_kb"`, `"ignored"`, `"pids"`, `"verdict"`, `"reason"`, `"commands"`}
		at := -1
		body := out[strings.Index(out, `"worktrees"`):]
		for _, k := range order {
			i := strings.Index(body, k)
			if i <= at {
				t.Errorf("%s out of order in %s", k, body)
			}
			at = i
		}
	})
	t.Run("safe_commands_remove_without_force_then_delete_a_named_branch", func(t *testing.T) {
		f := repo(t, []wt{tree("st", hx("d"), br("stale"), anc(0)), tree("de", hx("c"), detached, anc(0))}, repoOpts{})
		st := verdictOf(t, f, "st").Commands
		eq(t, st, []string{"git -C " + main_ + " worktree remove " + trees + "/st && git -C " + main_ + " branch -D stale"})
		eq(t, verdictOf(t, f, "de").Commands, []string{"git -C " + main_ + " worktree remove " + trees + "/de"})
		if strings.Contains(strings.Join(st, " "), "--force") {
			t.Error("--force")
		}
	})
	t.Run("the_default_branch_is_never_deleted", func(t *testing.T) {
		f := repo(t, []wt{tree("onmain", hx("d"), br("main"), anc(0))}, repoOpts{})
		eq(t, verdictOf(t, f, "onmain").Commands, []string{"git -C " + main_ + " worktree remove " + trees + "/onmain"})
	})
	// With FLOW_TOOLS_LAUNCHER unset the port names flow-tools, where the
	// script names its plugin's launcher by path (a documented gap).
	t.Run("the_repository_lines_run_once_after_every_removal", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0)), tree("b", hx("b"), anc(0))}, repoOpts{})
		eq(t, report(t, f).Commands, []string{"flow-tools snapshot prune --root " + main_, "git -C " + main_ + " worktree prune"})
		code, out, _ := cliRun(f, map[string]string{"FLOW_TOOLS_LAUNCHER": ""}, "--repo", main_, "--cwd", "/elsewhere")
		eq(t, code, 0)
		if strings.Count(out, "snapshot prune") != 1 || !strings.Contains(out, "  flow-tools snapshot prune --root "+main_+"\n") {
			t.Errorf("out = %s", out)
		}
	})
	t.Run("the_launcher_the_environment_names_wins", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{})
		_, out, _ := cliRun(f, map[string]string{"FLOW_TOOLS_LAUNCHER": "/opt/flow tools/bin/flow-tools"}, "--repo", main_, "--cwd", "/elsewhere")
		if !strings.Contains(out, `/opt/flow\ tools/bin/flow-tools snapshot prune --root `+main_) {
			t.Errorf("out = %s", out)
		}
	})
	t.Run("no_repository_lines_when_nothing_is_removable", func(t *testing.T) {
		f := repo(t, []wt{tree("u", hx("a"), anc(0), status(" M app.rb\n"))}, repoOpts{})
		eq(t, report(t, f).Commands, []string{})
	})
	t.Run("the_worktree_setup_undo_comes_first", func(t *testing.T) {
		agents := "# App\n\n## Workflow\n\n- **Worktree setup:** `bin/setup-worktree <N>`; undo `bin/drop-worktree <N>`\n"
		f := repo(t, []wt{tree("st", hx("d"), br("stale"), anc(0))}, repoOpts{agents: agents})
		cmds := verdictOf(t, f, "st").Commands
		eq(t, cmds[0], "# undo first (Workflow → Worktree setup): `bin/setup-worktree <N>`; undo `bin/drop-worktree <N>`")
		if !strings.HasPrefix(cmds[len(cmds)-1], "git -C ") || !strings.Contains(cmds[len(cmds)-1], "worktree remove") {
			t.Errorf("last = %q", cmds[len(cmds)-1])
		}
	})
	t.Run("the_human_output_quotes_the_undo_once_per_repository", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0)), tree("b", hx("b"), anc(0))}, repoOpts{agents: "- **Worktree setup:** `bin/setup <N>`; undo `bin/drop <N>`\n"})
		_, out, _ := cliRun(f, nil, "--repo", main_, "--cwd", "/elsewhere")
		eq(t, []int{strings.Count(out, "# undo first"), strings.Count(out, "worktree remove")}, []int{1, 2})
	})
	t.Run("paths_with_spaces_are_quoted", func(t *testing.T) {
		f := repo(t, []wt{tree("x", hx("d"), br("stale"), anc(0), at(trees+"/my tree"))}, repoOpts{})
		eq(t, entries(t, f)[0].Commands, []string{"git -C " + main_ + " worktree remove " + trees + `/my\ tree && git -C ` + main_ + " branch -D stale"})
	})
}

// Dangling directories (worktrees_test.rb).
func TestDangling(t *testing.T) {
	t.Run("dangling_directories_go_to_manual_and_never_get_a_command", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{})
		f.list(trees, trees+"/a", trees+"/orphan", trees+"/stray")
		f.dir(trees+"/orphan", trees+"/stray")
		f.file(trees+"/orphan/.git", "gitdir: "+main_+"/.git/worktrees/orphan\n")
		rep := report(t, f)
		eq(t, rep.Manual, []Manual{
			{trees + "/orphan", "its .git points at " + main_ + "/.git/worktrees/orphan, which is gone"},
			{trees + "/stray", "no .git file; not registered in git worktree list"}})
		all := append(append([]string{}, rep.Commands...), rep.Worktrees[0].Commands...)
		for _, c := range all {
			if strings.Contains(c, "rm ") {
				t.Errorf("command %q", c)
			}
		}
	})
	t.Run("a_symlink_to_an_ancestor_is_not_followed", func(t *testing.T) {
		f := repo(t, []wt{tree("w1", hx("a"), anc(0))}, repoOpts{})
		f.list(trees, trees+"/w1", trees+"/loop")
		f.dir(trees + "/loop")
		f.resolve(trees+"/loop", main_+"/.claude")
		eq(t, report(t, f).Manual, []Manual{{trees + "/loop", "a link to " + main_ + "/.claude"}})
		for _, l := range f.listed {
			if l == trees+"/loop" {
				t.Error("followed the link")
			}
		}
	})
	t.Run("a_link_back_to_a_grouping_folder_is_read_once", func(t *testing.T) {
		f := repo(t, []wt{tree("w1", hx("a"), anc(0), at(trees+"/grp/w1"))}, repoOpts{})
		f.list(trees, trees+"/grp").list(trees+"/grp", trees+"/grp/back", trees+"/grp/w1")
		f.dir(trees+"/grp", trees+"/grp/back")
		f.resolve(trees+"/grp/back", trees+"/grp")
		eq(t, paths(report(t, f).Manual), []string{trees + "/grp/back"})
		n := 0
		for _, l := range f.listed {
			if l == trees+"/grp" {
				n++
			}
		}
		eq(t, n, 1)
	})
	t.Run("a_link_to_a_grouping_folder_sorting_first_is_reported_not_followed", func(t *testing.T) {
		f := repo(t, []wt{tree("w1", hx("a"), anc(0), at(trees+"/grp/w1"))}, repoOpts{})
		f.list(trees, trees+"/alias", trees+"/grp").list(trees+"/grp", trees+"/grp/w1")
		f.dir(trees+"/alias", trees+"/grp")
		f.resolve(trees+"/alias", trees+"/grp")
		eq(t, report(t, f).Manual, []Manual{{trees + "/alias", "a link to " + trees + "/grp"}})
		for _, l := range f.listed {
			if l == trees+"/alias" {
				t.Error("followed the link")
			}
		}
	})
	t.Run("a_plain_folder_whose_realpath_is_spelled_differently_is_no_link", func(t *testing.T) {
		nfd, nfc := trees+"/cafe\u0301", trees+"/caf\u00e9"
		f := repo(t, []wt{tree("w1", hx("a"), anc(0), at(nfc+"/w1"))}, repoOpts{})
		f.list(trees, nfd).list(nfd, nfd+"/w1", nfd+"/stray")
		f.dir(nfd, nfd+"/stray")
		f.resolve(nfd, nfc, true).resolve(nfd+"/w1", nfc+"/w1", true).resolve(nfd+"/stray", nfc+"/stray", true)
		eq(t, paths(report(t, f).Manual), []string{nfd + "/stray"})
	})
	t.Run("a_folder_grouping_worktrees_is_not_dangling", func(t *testing.T) {
		f := repo(t, []wt{tree("w1", hx("a"), anc(0), at(trees+"/grp/w1"))}, repoOpts{})
		f.list(trees, trees+"/grp").list(trees+"/grp", trees+"/grp/w1", trees+"/grp/stray")
		f.dir(trees+"/grp", trees+"/grp/stray")
		eq(t, paths(report(t, f).Manual), []string{trees + "/grp/stray"})
	})
	t.Run("a_grouping_folder_with_a_glob_character_is_looked_into", func(t *testing.T) {
		f := repo(t, []wt{tree("w1", hx("a"), anc(0), at(trees+"/[g]/w1"))}, repoOpts{})
		f.list(trees, trees+"/[g]").list(trees+"/[g]", trees+"/[g]/w1", trees+"/[g]/stray")
		f.dir(trees+"/[g]", trees+"/[g]/stray")
		eq(t, paths(report(t, f).Manual), []string{trees + "/[g]/stray"})
	})
	t.Run("a_broken_link_is_reported", func(t *testing.T) {
		f := repo(t, nil, repoOpts{})
		f.list(trees, trees+"/dead")
		f.resolve(trees+"/dead", trees+"/dead")
		f.link(trees+"/dead", "/gone")
		eq(t, report(t, f).Manual, []Manual{{trees + "/dead", "a broken link to /gone"}})
	})
}

// One read each, /proc, lsof failures (worktrees_test.rb).
func TestReads(t *testing.T) {
	t.Run("one_process_read_and_one_gh_call_per_repository", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(1)), tree("b", hx("b"), anc(1))}, repoOpts{})
		report(t, f)
		eq(t, f.count("lsof"), 1)
		var ghCalls []call
		for _, c := range f.calls {
			if c.argv[0] == "gh" {
				ghCalls = append(ghCalls, c)
			}
		}
		eq(t, len(ghCalls), 1)
		eq(t, []any{ghCalls[0].argv, ghCalls[0].dir}, []any{gh, main_})
	})
	t.Run("no_gh_call_without_a_worktree_besides_main", func(t *testing.T) {
		f := repo(t, nil, repoOpts{})
		report(t, f)
		eq(t, f.count("gh"), 0)
	})
	t.Run("linux_reads_proc", func(t *testing.T) {
		f := repo(t, []wt{tree("b", hx("b"), anc(0))}, repoOpts{platform: "linux"})
		f.globs["/proc/[0-9]*"] = []string{fmt.Sprintf("/proc/%d", self), "/proc/91"}
		f.link(fmt.Sprintf("/proc/%d/cwd", self), "/elsewhere").link("/proc/91/cwd", trees+"/b (deleted)")
		e := verdictOf(t, f, "b")
		eq(t, []any{e.Verdict, e.Pids}, []any{"in-use", []int64{91}})
		eq(t, f.count("lsof"), 0)
	})
	t.Run("a_live_directory_named_deleted_keeps_its_name", func(t *testing.T) {
		f := repo(t, []wt{tree("x (deleted)", hx("a"), anc(0)), tree("x", hx("b"), anc(0))}, repoOpts{platform: "linux"})
		f.globs["/proc/[0-9]*"] = []string{fmt.Sprintf("/proc/%d", self), "/proc/92"}
		f.link(fmt.Sprintf("/proc/%d/cwd", self), "/elsewhere").link("/proc/92/cwd", trees+"/x (deleted)")
		eq(t, verdictOf(t, f, "x (deleted)").Pids, []int64{92})
		eq(t, verdictOf(t, f, "x").Pids, []int64{})
	})
	t.Run("proc_checks_the_disk_only_for_a_deleted_cwd", func(t *testing.T) {
		f := repo(t, []wt{tree("x", hx("a"), anc(0))}, repoOpts{platform: "linux"})
		f.globs["/proc/[0-9]*"] = []string{fmt.Sprintf("/proc/%d", self), "/proc/95", "/proc/96"}
		f.link(fmt.Sprintf("/proc/%d/cwd", self), "/elsewhere").link("/proc/95/cwd", "/mnt/nfs/app").link("/proc/96/cwd", trees+"/x (deleted)")
		entries(t, f)
		checked := strings.Join(f.checked, "\n")
		for _, p := range []string{"/elsewhere", "/mnt/nfs/app"} {
			for _, c := range f.checked {
				if c == p {
					t.Errorf("checked %s on disk", p)
				}
			}
		}
		if !strings.Contains(checked, trees+"/x (deleted)") {
			t.Error("the deleted cwd was not checked")
		}
	})
	t.Run("a_failed_lsof_makes_the_process_list_unreadable", func(t *testing.T) {
		f := repo(t, []wt{tree("x", hx("a"), anc(0))}, repoOpts{lsofStatus: 1, lsof: defaultLsof()})
		e := verdictOf(t, f, "x")
		eq(t, []any{e.Verdict, e.Reason}, []any{"unknown", "the process list could not be read"})
	})
	t.Run("a_lock_reason_keeps_its_leading_space", func(t *testing.T) {
		got := parsePorcelain("worktree /a\x00HEAD " + h(0) + "\x00\x00worktree /b\x00HEAD " + hx("a") + "\x00locked  two\x00\x00" +
			"worktree /c\x00HEAD " + hx("b") + "\x00locked\x00")
		eq(t, []any{got[0].Locked, got[1].Locked, got[2].Locked}, []any{state{}, state{true, ptr(" two")}, state{true, nil}})
	})
	t.Run("the_top_level_keeps_a_trailing_space", func(t *testing.T) {
		f := newFake(t)
		f.on("/code/app \n", 0, "git", "-C", "/w", "rev-parse", "--show-toplevel")
		top, err := toplevel("/w", f)
		eq(t, []any{top, err}, []any{"/code/app ", nil})
	})
}
