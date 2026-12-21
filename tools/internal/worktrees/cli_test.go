package worktrees

import (
	"regexp"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

// The command line (worktrees_test.rb).
func TestCommandLine(t *testing.T) {
	t.Run("human_output_has_the_table_and_the_blocks", func(t *testing.T) {
		f := repo(t, []wt{tree("st", hx("d"), br("stale"), anc(0)), tree("u", hx("a"), anc(0), status("?? x\n"))}, repoOpts{})
		code, out, _ := cliRun(f, nil, "--repo", main_, "--cwd", "/elsewhere")
		eq(t, code, 0)
		want := main_ + " (default branch: main)\n" +
			"Path                  Branch   PR  Dirty  Age  Active  Size  Processes  Verdict\n" +
			".claude/worktrees/st  stale    —   no     3d   3d      100K  —          removable: no PR; nothing ahead of origin/main\n" +
			".claude/worktrees/u   issue-u  —   yes    3d   3d      100K  —          dirty: 1 uncommitted or untracked file\n" +
			"Safe to remove (frees 100K):\n" +
			"  git -C " + main_ + " worktree remove " + trees + "/st && git -C " + main_ + " branch -D stale\n" +
			"  flow-tools snapshot prune --root " + main_ + "\n" +
			"  git -C " + main_ + " worktree prune\n"
		eq(t, out, want)
	})
	// The expected text is the script's own output on the same fixture.
	t.Run("all_output_names_the_sections", func(t *testing.T) {
		f := machineOf(t, map[string]string{"/code/acme/app": "git@github.com:acme/app.git", "/code/acme/app-2": "git@github.com:acme/app.git",
			"/code/x/app": "git@github.com:acme/app.git"})
		code, out, _ := cliRun(f, nil, "--all", "--root", root, "--cwd", "/elsewhere")
		eq(t, code, 0)
		want := "3 clones under /code.\n\nDuplicate clones:\n  acme/app: /code/acme/app, /code/x/app\n\n" +
			"Parallel clones:\n  /code/acme/app: /code/acme/app-2\n\nNot at the canonical path:\n  none\n"
		eq(t, out, want)
	})
	t.Run("a_path_that_is_not_utf8_exits_2", func(t *testing.T) {
		for _, flag := range []string{"--root", "--repo", "--cwd"} {
			args := []string{flag, "/tmp/caf\xe9"}
			if flag == "--root" {
				args = append([]string{"--all"}, args...)
			}
			code, out, errText := cliRun(newFake(t), nil, args...)
			eq(t, []any{code, out}, []any{2, ""}, flag)
			if !strings.Contains(errText, "an argument is not valid UTF-8") || !strings.Contains(errText, "Usage") {
				t.Errorf("%s: %s", flag, errText)
			}
		}
	})
	t.Run("a_usage_error_exits_2", func(t *testing.T) {
		var all string
		for _, args := range [][]string{{"--bogus"}, {"--root", "/x"}, {"stray"}, {"--repo", main_, "--all"}} {
			code, out, errText := cliRun(newFake(t), nil, args...)
			eq(t, []any{code, out}, []any{2, ""}, args)
			all += errText
		}
		for _, want := range []string{"invalid option: --bogus", "--root needs --all", "unexpected argument: stray", "--repo and --all exclude each other"} {
			if !strings.Contains(all, want) {
				t.Errorf("stderr lacks %q: %s", want, all)
			}
		}
	})
	t.Run("human_output_lists_manual_entries", func(t *testing.T) {
		f := repo(t, nil, repoOpts{})
		f.list(trees, trees+"/copy")
		f.dir(trees+"/copy", trees+"/copy/.git")
		_, out, _ := cliRun(f, nil, "--repo", main_, "--cwd", "/elsewhere")
		eq(t, out, main_+"\nManual:\n  "+trees+"/copy: a separate clone inside .claude/worktrees\n")
	})
	t.Run("human_output_escapes_control_characters_in_rows", func(t *testing.T) {
		f := repo(t, []wt{tree("new\nline", hx("a"), detached, anc(0)), tree("held", hx("b"), detached, anc(0))}, repoOpts{})
		f.on("worktree "+main_+"\x00HEAD "+h(0)+"\x00branch refs/heads/main\x00\x00worktree "+trees+"/new\nline\x00HEAD "+hx("a")+
			"\x00detached\x00\x00worktree "+trees+"/held\x00HEAD "+hx("b")+"\x00detached\x00locked two\nlines\x00", 0,
			"git", "-C", main_, "worktree", "list", "--porcelain", "-z")
		f.list(trees, trees+"/held", trees+"/new\nline", trees+"/odd\tdir")
		f.dir(trees + "/odd\tdir")
		_, out, _ := cliRun(f, nil, "--repo", main_, "--cwd", "/elsewhere")
		parts := regexp.MustCompile(`(?m)^(?:Safe to remove|Manual:)`).FindAllStringIndex(out, -1)
		table, safe, manual := out[:parts[0][0]], out[parts[0][0]:parts[1][0]], out[parts[1][0]:]
		eq(t, strings.Count(table, "\n")-1, 3, table)
		for _, want := range []string{".claude/worktrees/new\\nline", "two\\nlines"} {
			if !strings.Contains(table, want) {
				t.Errorf("table lacks %q: %s", want, table)
			}
		}
		if !strings.Contains(safe, "new'\n'line") || !strings.Contains(manual, trees+"/odd\\tdir: ") {
			t.Errorf("safe %q manual %q", safe, manual)
		}
	})
	t.Run("a_name_that_is_not_utf8_still_prints_in_text_and_json", func(t *testing.T) {
		bad := trees + "/caf\xe9"
		f := repo(t, nil, repoOpts{})
		f.list(trees, bad, trees+"/caf\u00e9")
		f.dir(bad, trees+"/caf\u00e9")
		for _, flags := range [][]string{nil, {"--json"}} {
			code, out, _ := cliRun(f, nil, append([]string{"--repo", main_, "--cwd", "/elsewhere"}, flags...)...)
			eq(t, code, 0)
			if !strings.Contains(out, "caf\ufffd") || !strings.Contains(out, "caf\u00e9") {
				t.Errorf("%v: %s", flags, out)
			}
		}
	})
	t.Run("not_a_repository_is_a_usage_error", func(t *testing.T) {
		code, out, errText := cliRun(newFake(t), nil, "--repo", "/nowhere")
		eq(t, []any{code, out}, []any{2, ""})
		if !strings.Contains(errText, "not a git repository: /nowhere") {
			t.Error(errText)
		}
	})
	t.Run("help_prints_the_option_summary", func(t *testing.T) {
		code, out, _ := cliRun(newFake(t), nil, "--help")
		eq(t, code, 0)
		eq(t, out, "Usage: worktrees.rb [options]\n        --repo PATH\n        --all\n        --root DIR\n        --cwd DIR\n        --json\n        --no-size\n")
	})
	t.Run("cli_paths_are_tagged_utf8", func(t *testing.T) {
		c := &cliPaths{system: sysfake.New()}
		eq(t, c.path("/caf\xc3\xa9"), "/caf\u00e9")
	})
	// A relative or ~ argument, from a non-ASCII directory, under a C locale.
	t.Run("relative_and_home_arguments_expand_under_a_c_locale", func(t *testing.T) {
		system := sysfake.New()
		here := "/tmp/z\u00f6o"
		system.Dirs[here] = true
		system.Cwd = here
		system.Env = map[string]string{"LC_ALL": "C", "HOME": here}
		c := &cliPaths{system: system}
		eq(t, []string{c.path("./\u00e4pp"), c.path("~/C\u00f6de"), c.path("~"), c.path("a/../b/")}, []string{here + "/\u00e4pp", here + "/C\u00f6de", here, here + "/b"})
	})
	// An empty or relative HOME raises, as File.expand_path makes it, outside
	// the rescue: exit 1, never a scan of /Code.
	t.Run("a_home_that_is_not_absolute_is_an_error", func(t *testing.T) {
		for _, home := range []string{"", "rel"} {
			code, out, errText := cliRun(newFake(t), map[string]string{"HOME": home}, "--all")
			eq(t, []any{code, out}, []any{1, ""}, home)
			if !strings.Contains(errText, "non-absolute home") {
				t.Error(errText)
			}
		}
	})
}

// What Ruby ends with a backtrace ends the port with exit 1 and nothing on
// stdout: a gh answer of an unexpected shape, an incompatible launcher.
func TestCrashes(t *testing.T) {
	for name, prs := range map[string]string{
		"a nil element":           `[null]`,
		"a number without to_i":   `[{"number": true, "state": "MERGED", "headRefName": "issue-a", "headRefOid": "x"}]`,
		"an infinite number":      `[{"number": 1e400, "state": "CLOSED", "headRefName": "issue-a", "headRefOid": "x"}]`,
		"a head that is a number": `[{"number": 1, "state": "MERGED", "headRefName": "issue-a", "headRefOid": 5}]`,
	} {
		t.Run(name, func(t *testing.T) {
			f := repo(t, []wt{tree("a", hx("a"), anc(1))}, repoOpts{})
			f.on(prs, 0, gh...)
			code, out, errText := cliRun(f, nil, "--repo", main_, "--cwd", "/elsewhere")
			eq(t, []any{code, out}, []any{1, ""}, errText)
		})
	}
	t.Run("a string element is searched as String#[] does", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(1))}, repoOpts{})
		f.on(`["headRefName state", "x"]`, 0, gh...)
		e := verdictOf(t, f, "a")
		eq(t, []any{e.Verdict, e.PR}, []any{"unpushed", (*PR)(nil)})
	})
	t.Run("odd numbers print as Ruby shows them", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(1))}, repoOpts{})
		f.on(`[{"number": [1, {"a": null}], "state": "OPEN", "headRefName": "issue-a"}]`, 0, gh...)
		eq(t, verdictOf(t, f, "a").Reason, `PR #[1, {"a" => nil}] is open`)
		f.on(`[{"number": 1e2, "state": "MERGED", "headRefName": "issue-a", "headRefOid": "`+hx("a")+`"}]`, 0, gh...)
		e := verdictOf(t, f, "a")
		eq(t, []any{e.Reason, e.PR.Number}, []any{"PR #100.0 merged; HEAD is its head", 100.0})
	})
	t.Run("a non-ASCII launcher under a C locale", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{})
		code, out, _ := cliRun(f, map[string]string{"LANG": "C", "FLOW_TOOLS_LAUNCHER": "/opt/zo\u00eb/x"}, "--repo", main_, "--cwd", "/elsewhere")
		eq(t, code, 0)
		if !strings.Contains(out, "/opt/zo\\\ufffd\\\ufffd/x snapshot prune") {
			t.Error(out)
		}
		f = repo(t, []wt{tree("a", hx("a"), anc(0), at(trees+"/caf\u00e9"))}, repoOpts{})
		f.on(z(strings.Replace(porcelain([]wt{tree("a", hx("a"), at(trees+"/caf\u00e9"))}), main_, main_, 1)), 0, "git", "-C", main_, "worktree", "list", "--porcelain", "-z")
		code, _, _ = cliRun(f, map[string]string{"LANG": "C", "FLOW_TOOLS_LAUNCHER": "/opt/zo\u00eb/x"}, "--repo", main_, "--cwd", "/elsewhere")
		eq(t, code, 0, "only the main checkout's name meets the launcher")
	})
	t.Run("a launcher that is not UTF-8 under a UTF-8 locale", func(t *testing.T) {
		f := repo(t, []wt{tree("a", hx("a"), anc(0))}, repoOpts{})
		code, out, _ := cliRun(f, map[string]string{"FLOW_TOOLS_LAUNCHER": "/opt/z\xff"}, "--repo", main_, "--cwd", "/elsewhere")
		eq(t, []any{code, out}, []any{1, ""})
	})
}
