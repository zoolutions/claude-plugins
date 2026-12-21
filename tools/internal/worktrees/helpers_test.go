package worktrees

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

// Golden answers from Ruby 3.4 (Shellwords.escape, visible, unescape).
func TestHelpersMatchRuby(t *testing.T) {
	for in, want := range map[string]string{"": "''", "a b": `a\ b`, "é": `\é`, "a\nb": "a'\n'b",
		"x!$`\"'\\y": "x\\!\\$\\`\\\"\\'\\\\y", "A-z_0.9,:+/@": "A-z_0.9,:+/@", "tab\there": "tab\\\there", "😀": `\😀`} {
		eq(t, quote(in), want, in)
	}
	eq(t, escape("zo\u00eb", true), "zo\\\xc3\\\xab")
	for in, want := range map[string]string{"a\x00b": `a\u0000b`, "\x7f": `\u007F`, "\u0085\u009f": `\u0085\u009F`,
		"\x1b\a\b\f\v\r\n\t": `\e\a\b\f\v\r\n\t`, "\u2028ok": "\u2028ok", "\x01": `\u0001`} {
		eq(t, visible(in), want, in)
	}
	for in, want := range map[string]string{`a\\x41`: `a\x41`, `\x41\x4`: `A\x4`, `\xc3\xa9`: "é", `\xff`: "\ufffd",
		`\q\n\`: "\\q\n\\", `\\\t`: "\\\t"} {
		eq(t, unescape(in), want, in)
	}
	eq(t, []int64{toI(" 12x"), toI("-1"), toI("1_000"), toI("1__2"), toI("\v7"), toI("_1")}, []int64{12, -1, 1000, 1, 7, 0})
	eq(t, []string{basename("/a/b/"), basename("/"), dirname("/a/b"), dirname("/a"), dirname("a")}, []string{"b", "/", "/a", "/", "."})
	eq(t, []bool{caseEqual("App", "aPP"), caseEqual("É", "é"), caseEqual("caf\xe9", "CAF\xe9")}, []bool{true, false, true})
	eq(t, []bool{startsWithNone("None"), startsWithNone("none."), startsWithNone("nonexistent"), startsWithNone("noneé"), startsWithNone("none—")},
		[]bool{true, true, false, false, true})
	eq(t, changedPath(`?? "caf\303\251 \"q\".txt"`+"\n"), "café \"q\".txt")
	eq(t, changedPath("R  old -> new\n"), "new")
	eq(t, changedPath("??\n"), "")
}

func TestPorcelainForms(t *testing.T) {
	plain := "worktree /m\nHEAD " + h(0) + "\nbranch refs/heads/main\n\nworktree /w\nHEAD " + hx("a") + "\ndetached\nprunable gitdir gone\n\nworktree\nHEAD x\n\n"
	got := parsePorcelain(plain)
	eq(t, len(got), 2)
	eq(t, []any{*got[1].Path, got[1].Branch, got[1].Prunable}, []any{"/w", (*string)(nil), state{true, ptr("gitdir gone")}})
	eq(t, len(parsePorcelain(z(plain))), 2)
	eq(t, len(parsePorcelain("")), 0)
}

// The machine as the binary sees it.
func TestMachine(t *testing.T) {
	real := Machine(sys.Real{})
	t.Run("realpath_of_a_name_with_a_nul_byte_returns_it_unchanged", func(t *testing.T) {
		eq(t, real.Realpath("/nowhere/a\x00b"), "/nowhere/a\x00b")
		eq(t, real.Realpath(""), "")
		eq(t, real.Realpath("/nowhere/missing"), "/nowhere/missing")
	})
	// No glob pattern is built from a path: a name with glob characters lists
	// literally, and a dot name is skipped, as Dir.glob("*") skips it.
	t.Run("glob_characters_in_a_path_are_escaped", func(t *testing.T) {
		dir, _ := filepath.EvalSymlinks(t.TempDir())
		parent := filepath.Join(dir, "[ab]")
		for _, d := range []string{"kid", ".hidden", "{x,y}*?"} {
			os.MkdirAll(filepath.Join(parent, d), 0o755)
		}
		eq(t, real.Children(parent), []string{parent + "/kid", parent + "/{x,y}*?"})
		eq(t, len(real.Children(filepath.Join(dir, "missing"))), 0)
	})
	// Names keep their bytes through Children, Readlink and Realpath.
	t.Run("glob_escape_keeps_a_name_that_is_not_utf8", func(t *testing.T) {
		fake := sysfake.New()
		bad := "/home/caf\xe9[x]"
		fake.Dirs[bad+"/kid\xff"] = true
		fake.Links["/l\xfe"] = bad
		m := Machine(fake)
		eq(t, m.Children(bad), []string{bad + "/kid\xff"})
		target, _ := m.Readlink("/l\xfe")
		eq(t, []string{target, m.Realpath("/l\xfe")}, []string{bad, bad})
	})
	t.Run("the_system_tags_filesystem_names_utf8", func(t *testing.T) {
		dir, _ := filepath.EvalSymlinks(t.TempDir())
		os.Mkdir(filepath.Join(dir, "caf\u00e9"), 0o755)
		found := real.Children(dir)
		eq(t, found, []string{dir + "/caf\u00e9"})
		eq(t, real.Realpath(found[0]), dir+"/caf\u00e9")
	})
	t.Run("the_real_du_times_out_and_reports_a_size", func(t *testing.T) {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "f"), []byte(strings.Repeat("x", 5000)), 0o644)
		if r := real.Run([]string{"du", "-sk", dir}, RunOpts{Timeout: 10 * time.Second}); r.Status != 0 || toI(r.Out) < 4 {
			t.Errorf("du = %+v", r)
		}
		eq(t, real.Run([]string{"sleep", "5"}, RunOpts{Timeout: 200 * time.Millisecond}).Status, 124)
		eq(t, real.Run([]string{"no-such-command-here"}, RunOpts{Timeout: time.Second}), Result{"", 127})
		eq(t, real.Run([]string{"true"}, RunOpts{Dir: "/no/such/dir"}), Result{"", 127})
		eq(t, real.Run([]string{"sh", "-c", "printf 'a\\377b'; kill -9 $$"}, RunOpts{}), Result{"a\ufffdb", 1})
		eq(t, real.Run([]string{"sh", "-c", "cat; echo $X"}, RunOpts{Stdin: []byte("in "), Env: []string{"X=1"}}), Result{"in 1\n", 0})
	})
	t.Run("the_ignored_comparison_skips_reading_files_of_different_sizes", func(t *testing.T) {
		dir := t.TempDir()
		a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
		os.WriteFile(a, []byte("short"), 0o644)
		os.WriteFile(b, []byte("longer text"), 0o644)
		eq(t, real.SameFile(a, b), false)
		os.WriteFile(b, []byte("short"), 0o644)
		eq(t, real.SameFile(a, b), true)
		eq(t, real.SameFile(a, dir), false)
		eq(t, real.SameFile(a, filepath.Join(dir, "missing")), false)
	})
	t.Run("files_under_walks_as_find_does", func(t *testing.T) {
		dir, _ := filepath.EvalSymlinks(t.TempDir())
		for _, f := range []string{"b/z", "b/a", "a", ".d/x", "c"} {
			os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
			os.WriteFile(filepath.Join(dir, f), nil, 0o644)
		}
		os.Symlink(filepath.Join(dir, "a"), filepath.Join(dir, "link"))
		os.Symlink(filepath.Join(dir, "b"), filepath.Join(dir, "dirlink"))
		all := real.FilesUnder(dir, 10)
		eq(t, all, []string{dir + "/.d/x", dir + "/a", dir + "/b/a", dir + "/b/z", dir + "/c"})
		eq(t, real.FilesUnder(dir, 2), all[:3])
		eq(t, len(real.FilesUnder(filepath.Join(dir, "missing"), 2)), 0)
		eq(t, len(real.FilesUnder(filepath.Join(dir, "dirlink"), 2)), 0)
	})
	t.Run("files_and_times", func(t *testing.T) {
		dir := t.TempDir()
		file := filepath.Join(dir, "f")
		os.WriteFile(file, []byte("a\xffb"), 0o644)
		stamp := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
		os.Chtimes(file, stamp, stamp)
		text, ok := real.Read(file)
		eq(t, []any{text, ok, real.IsFile(file), real.IsDir(file), real.IsDir(dir), real.IsFile(dir)}, []any{"a\ufffdb", true, true, false, true, false})
		mt, ok := real.Mtime(file)
		eq(t, []any{mt.Equal(stamp), ok}, []any{true, true})
		_, ok = real.Read(dir)
		eq(t, ok, false)
		os.Symlink("gone", filepath.Join(dir, "l"))
		target, ok := real.Readlink(filepath.Join(dir, "l"))
		eq(t, []any{target, ok, real.IsSymlink(filepath.Join(dir, "l")), real.IsSymlink(file)}, []any{"gone", true, true, false})
		_, ok = real.Readlink(file)
		eq(t, ok, false)
	})
}

// --- the same against real repositories -----------------------------------

// quiet is the real machine with gh unavailable and lsof answering only
// this process.
type quiet struct{ System }

func (q quiet) Run(argv []string, opts RunOpts) Result {
	switch argv[0] {
	case "gh":
		return Result{"", 1}
	case "lsof":
		return Result{"p" + itoa(q.Pid()) + "\nfcwd\nn/\n", 0}
	}
	return q.System.Run(argv, opts)
}

func (q quiet) Platform() string { return "macos" }

func itoa(n int) string { return itoa10(n) }

func itoa10(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func write(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// mergedRepo is origin and a clone with a worktree for its one branch, as
// after a pull request merged: how is "squash", "rebase" or "".
func mergedRepo(t *testing.T, how string) (string, string) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	origin, app := filepath.Join(dir, "origin.git"), filepath.Join(dir, "app")
	git(t, dir, "init", "-q", "--bare", "-b", "main", origin)
	git(t, dir, "clone", "-q", origin, app)
	git(t, app, "checkout", "-q", "-b", "main")
	var base strings.Builder
	for i := 1; i <= 20; i++ {
		base.WriteString("line " + itoa10(i) + "\n")
	}
	write(t, filepath.Join(app, "base.txt"), base.String())
	write(t, filepath.Join(app, ".gitignore"), ".env\nnode_modules/\n")
	git(t, app, "add", ".")
	git(t, app, "commit", "-q", "-m", "base")
	git(t, app, "push", "-q", "-u", "origin", "main")
	wt := filepath.Join(app, ".claude", "worktrees", "feature")
	git(t, app, "worktree", "add", "-q", "-b", "feature", wt, "main")
	write(t, filepath.Join(wt, "one.txt"), "one\n")
	git(t, wt, "add", ".")
	git(t, wt, "commit", "-q", "-m", "one")
	write(t, filepath.Join(wt, "two.txt"), "two\n")
	git(t, wt, "add", ".")
	git(t, wt, "commit", "-q", "-m", "two")
	if how != "" {
		write(t, filepath.Join(app, "other.txt"), "other\n")
		git(t, app, "add", ".")
		git(t, app, "commit", "-q", "-m", "other")
	}
	switch how {
	case "squash":
		git(t, app, "merge", "-q", "--squash", "feature")
		git(t, app, "commit", "-q", "-m", "squashed")
	case "rebase":
		git(t, app, "cherry-pick", "feature~1", "feature")
	}
	if how != "" {
		write(t, filepath.Join(app, "base.txt"), "changed later\n")
		git(t, app, "commit", "-q", "-am", "later")
		git(t, app, "push", "-q", "origin", "main")
	}
	git(t, app, "fetch", "-q", "origin")
	old := time.Now().Add(-2 * dayDur)
	os.Chtimes(filepath.Join(wt, ".git"), old, old)
	return app, wt
}

func realEntry(t *testing.T, app string) *Entry {
	t.Helper()
	scan, err := ScanRepo(quiet{Machine(sys.Real{})}, &app, Options{Cwd: "/", Size: true, Launcher: "flow-tools"})
	if err != nil {
		t.Fatal(err)
	}
	return scan.Repos[0].Worktrees[0]
}

func TestRealRepositories(t *testing.T) {
	t.Run("real_git_squash_merge_is_found_by_patch_id", func(t *testing.T) {
		app, _ := mergedRepo(t, "squash")
		e := realEntry(t, app)
		eq(t, []any{e.Verdict, e.Reason}, []any{"removable", "no PR; merged by squash: its changes are on origin/main"})
		if e.SizeKB == nil || *e.SizeKB <= 0 {
			t.Errorf("size %v", e.SizeKB)
		}
	})
	t.Run("real_git_rebase_merge_is_found_by_cherry", func(t *testing.T) {
		app, _ := mergedRepo(t, "rebase")
		e := realEntry(t, app)
		eq(t, []any{e.Verdict, e.Reason}, []any{"removable", "no PR; merged by rebase: its changes are on origin/main"})
	})
	t.Run("real_git_unmerged_branch_is_not_removable", func(t *testing.T) {
		app, _ := mergedRepo(t, "")
		eq(t, realEntry(t, app).Verdict, "unknown")
	})
	t.Run("real_git_ignored_env_keeps_a_merged_worktree_until_it_matches_the_primary", func(t *testing.T) {
		app, wt := mergedRepo(t, "squash")
		write(t, filepath.Join(wt, "node_modules", "x"), "junk")
		write(t, filepath.Join(wt, ".env"), "SECRET=1\n")
		e := realEntry(t, app)
		eq(t, []any{e.Verdict, e.Ignored}, []any{"ignored-files", []string{".env"}})
		write(t, filepath.Join(app, ".env"), "SECRET=1\n")
		eq(t, realEntry(t, app).Verdict, "removable")
		write(t, filepath.Join(app, ".env"), "SECRET=2\n")
		eq(t, realEntry(t, app).Verdict, "ignored-files")
	})
	t.Run("real_activity_reads_an_untracked_file_but_not_an_ignored_tree", func(t *testing.T) {
		app, wt := mergedRepo(t, "")
		write(t, filepath.Join(wt, "node_modules", "x"), "junk")
		old := time.Now().Add(-10 * dayDur)
		for _, f := range []string{"one.txt", "two.txt"} {
			os.Chtimes(filepath.Join(wt, f), old, old)
		}
		if idle := *realEntry(t, app).IdleSeconds; idle > 3*day {
			t.Errorf("idle %d", idle)
		}
		write(t, filepath.Join(wt, "scratch.txt"), "x")
		if idle := *realEntry(t, app).IdleSeconds; idle >= 60 {
			t.Errorf("idle %d", idle)
		}
	})
	t.Run("real_activity_reads_files_in_an_untracked_directory_and_a_non_ascii_name", func(t *testing.T) {
		app, wt := mergedRepo(t, "")
		old := time.Now().Add(-10 * dayDur)
		stamp := old.UTC().Format(time.RFC3339)
		cmd := exec.Command("git", "-C", wt, "commit", "-q", "--amend", "--no-edit", "--date", stamp)
		cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE="+stamp, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		write(t, filepath.Join(wt, "newdir", "a.txt"), "x")
		write(t, filepath.Join(wt, "\u00e4.txt"), "x")
		for _, f := range []string{filepath.Join(app, ".git", "worktrees", "feature", "index"), filepath.Join(wt, "one.txt"), filepath.Join(wt, "two.txt"),
			filepath.Join(wt, "newdir", "a.txt"), filepath.Join(wt, "newdir"), filepath.Join(wt, "\u00e4.txt")} {
			os.Chtimes(f, old, old)
		}
		if idle := *realEntry(t, app).IdleSeconds; idle <= 5*day {
			t.Errorf("idle %d", idle)
		}
		os.Chtimes(filepath.Join(wt, "newdir", "a.txt"), time.Now(), time.Now())
		os.Chtimes(filepath.Join(wt, "newdir"), old, old)
		if idle := *realEntry(t, app).IdleSeconds; idle >= 60 {
			t.Errorf("idle %d", idle)
		}
		os.Chtimes(filepath.Join(wt, "newdir", "a.txt"), old, old)
		os.Chtimes(filepath.Join(wt, "\u00e4.txt"), time.Now(), time.Now())
		if idle := *realEntry(t, app).IdleSeconds; idle >= 60 {
			t.Errorf("idle %d", idle)
		}
	})
}
