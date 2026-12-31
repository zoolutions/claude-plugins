package cleanup

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

const head = "1111111111111111111111111111111111111111"

// safeFacts is a worktree that meets every condition of `safe`.
func safeFacts() facts {
	branch := "fix-a"
	idle := int64(3 * 86400)
	return facts{Shared: "removable", ProcessesRead: true, Branch: &branch, Head: head, Default: "main", PRsOK: true,
		PRs:  []pullRequest{{Number: 12, State: "MERGED", Head: head, Base: "main"}},
		Idle: &idle, Floor: 86400, AutoFolder: true}
}

func classOf(change func(*facts)) (string, string) {
	f := safeFacts()
	change(&f)
	class, reasons := classify(f)
	return class, strings.Join(reasons, "; ")
}

func wants(t *testing.T, name, class, reason string, change func(*facts)) {
	t.Helper()
	got, why := classOf(change)
	if got != class || !strings.Contains(why, reason) {
		t.Errorf("%s: %s (%s), want %s with %q", name, got, why, class, reason)
	}
}

func TestSafeMeetsEveryCondition(t *testing.T) {
	wants(t, "base", "safe", "PR #12 merged into main; HEAD is its head", func(*facts) {})
}

func TestC1KeptVerdictsStayKept(t *testing.T) {
	for _, v := range []string{"current", "in-use", "locked", "fresh", "dirty", "unknown"} {
		wants(t, v, "keep", "why "+v, func(f *facts) { f.Shared, f.SharedReason = v, "why "+v })
	}
	wants(t, "unreadable processes", "keep", "process list", func(f *facts) {
		f.Shared, f.ProcessesRead = "unpushed", false
	})
	wants(t, "a check", "keep", "holds a nested repository", func(f *facts) {
		f.Shared, f.Keep = "ignored-files", []string{"holds a nested repository"}
	})
}

func TestC2PrunableIsGoneWithoutAToken(t *testing.T) {
	wants(t, "prunable", "gone", "record holds branch fix-a", func(f *facts) { f.Shared = "prunable" })
	wants(t, "note", "gone", "git worktree repair", func(f *facts) { f.Shared = "prunable" })
	wants(t, "detached", "gone", "record holds detached HEAD 1111111", func(f *facts) { f.Shared, f.Branch = "prunable", nil })
}

func TestC3OnlyAMergedPRAtHeadIsSafe(t *testing.T) {
	pr := func(state, sha, base string) func(*facts) {
		return func(f *facts) { f.PRs = []pullRequest{{Number: 12, State: state, Head: sha, Base: base}} }
	}
	other := strings.Repeat("2", 40)
	wants(t, "closed", "ask", "PR #12 was closed without merging", pr("CLOSED", head, "main"))
	wants(t, "open", "ask", "PR #12 is open", pr("OPEN", head, "main"))
	wants(t, "other head", "ask", "HEAD is not its head", pr("MERGED", other, "main"))
	wants(t, "other base", "ask", "merged into release, not main", pr("MERGED", head, "release"))
	// The shared verdict is removable for a patch-id or ancestor match too.
	wants(t, "patch-id or ancestor", "ask", "no merged PR", func(f *facts) { f.PRs = nil })
	wants(t, "detached", "ask", "detached HEAD", func(f *facts) { f.Branch = nil })
	wants(t, "gh failed", "ask", "gh could not list", func(f *facts) { f.PRsOK = false })
	wants(t, "no default", "ask", "default branch is unknown", func(f *facts) { f.Default = "" })
	wants(t, "unpushed", "ask", "no PR, and HEAD is not on origin/main", func(f *facts) {
		f.Shared, f.SharedReason, f.PRs = "unpushed", "no PR, and HEAD is not on origin/main", nil
	})
	wants(t, "open-pr is said once", "ask", "PR #12 is open", pr("OPEN", head, "main"))
	_, why := classOf(func(f *facts) {
		f.Shared, f.SharedReason = "open-pr", "PR #12 is open"
		f.PRs[0].State = "OPEN"
	})
	if strings.Count(why, "is open") != 1 {
		t.Errorf("open-pr: %s", why)
	}
}

func TestC4IdleAndSessions(t *testing.T) {
	short := int64(23 * 3600)
	wants(t, "23h", "ask", "idle less than 1d", func(f *facts) { f.Idle = &short })
	wants(t, "unknown idle", "ask", "idle time unknown", func(f *facts) { f.Idle = nil })
	wants(t, "session", "ask", "an agent session is open in the clone", func(f *facts) { f.Session = sessionOpen })
	wants(t, "unknown session", "ask", "could not be told", func(f *facts) { f.Session = sessionUnknown })

	system := sysfake.New()
	system.PID, system.OS = 30, "linux"
	system.Script(okResult("1 0 1 0 01:00 ?? /sbin/init\n20 1 20 501 01:00 ?? agent\n30 20 20 501 01:00 ?? machine-tools\n"+
		"40 1 40 501 01:00 ?? agent\n41 1 41 0 01:00 ?? agent\n"), "ps", "-e", "-ww", "-o", "pid=,ppid=,pgid=,uid=,etime=,tty=,command=")
	system.Links["/proc/40/cwd"] = "/code/acme/app/lib"
	isAgent := func(c string) bool { return c == "agent" }
	p := readProcesses(system, 501, isAgent)
	if !p.readable || p.session("/code/acme/app", system.Realpath) != sessionOpen {
		t.Errorf("a session in the clone: %+v", p)
	}
	// 20 is the tool's ancestor, 41 another user's.
	if len(p.agents) != 1 {
		t.Errorf("agents = %q", p.agents)
	}
	if p.session("/code/acme/other", system.Realpath) != noSession {
		t.Error("a session elsewhere counts")
	}
	system.Links = map[string]string{}
	if p = readProcesses(system, 501, isAgent); p.session("/code/acme/app", system.Realpath) != sessionUnknown {
		t.Error("an agent with no cwd is no proof")
	}
}

func TestC4ACommandLineNamingThePathKeeps(t *testing.T) {
	path := "/code/acme/app/.claude/worktrees/fix-a"
	for command, want := range map[string]bool{
		"tail -f " + path + "/log/x.log": true, "sh -c 'cd " + path + "'": true, "vim --cwd=" + path: true,
		"ls " + path + ".machine-removing": true, "ls " + path + "-b": false, "ls " + path + "b": false, "ls /code": false,
	} {
		p := processes{commands: []string{command}}
		if got := p.names(path); got != want {
			t.Errorf("names(%q) = %v", command, got)
		}
	}
}

func TestC5TheAllowlist(t *testing.T) {
	for _, name := range []string{"node_modules/a/b.js", "web/node_modules/x", "vendor/bundle/ruby/x.rb", "DerivedData/x",
		"ios/DerivedData/x", "coverage/index.html", ".next/x", "tmp/cache/a", "log/development.log", "x.log", ".DS_Store", "a/.DS_Store"} {
		if !allowlisted(name, nil) {
			t.Errorf("%s is not allowlisted", name)
		}
	}
	for _, name := range []string{"tmp/dev.sqlite3", "build/x.keystore", ".env", "node_modules", "coverage", "vendor/gems/x",
		"tmp/cache.db", "log/dump.sql", "dist/app.js", ".bundle/config"} {
		if allowlisted(name, nil) {
			t.Errorf("%s is allowlisted", name)
		}
	}
	for _, name := range []string{"tmp/dev.sqlite3", "build/x.keystore"} {
		wants(t, name, "ask", "ignored files: "+name, func(f *facts) { f.Ignored = []ignoredFile{{Path: name}} })
	}
	wants(t, "the primary's copy", "safe", "", func(f *facts) { f.Ignored = []ignoredFile{{Path: ".env", Same: true}} })
}

func TestC6AnUnpushedEntryListsItsIgnoredFiles(t *testing.T) {
	wants(t, "unpushed", "ask", "ignored files: .env", func(f *facts) {
		f.Shared, f.SharedReason, f.Ignored = "unpushed", "HEAD is not on origin/main", []ignoredFile{{Path: ".env"}}
	})
	wants(t, "many", "ask", "ignored files: a, b, c, d, e and 2 more", func(f *facts) {
		for _, n := range strings.Fields("a b c d e f g") {
			f.Ignored = append(f.Ignored, ignoredFile{Path: n})
		}
	})
}

func TestC7AutomaticFolders(t *testing.T) {
	system := sysfake.New()
	home, root := "/home/u", "/home/u/Code"
	system.Env = map[string]string{"HOME": home, "XDG_CACHE_HOME": "", "TMPDIR": "relative/tmp", "XDG_CONFIG_HOME": "/cfg"}
	system.Dirs["/data/scratch"] = true
	system.Files["/cfg/machine/config.json"] = []byte("{}")
	config := []string{"", "scratch", "$SCRATCH/x", "/", home, "/home", root, "/data/scratch/", "~/x"}
	got := automaticFolders(system, root, config)
	want := []string{"/tmp", "/private/tmp", "/data/scratch"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("folders = %q, want %q", got, want)
	}
	delete(system.Env, "XDG_CACHE_HOME")
	delete(system.Env, "TMPDIR")
	got = automaticFolders(system, root, nil)
	if !underAny("/home/u/.cache/scratch/1/fix-c", got) || underAny("/home/u/Code/acme/app-spike", got) ||
		underAny("/home/u/.cache", got) {
		t.Errorf("folders = %q", got)
	}
	system.Env = map[string]string{}
	if got := automaticFolders(system, root, []string{"/data/scratch"}); len(got) != 0 {
		t.Errorf("without HOME: %q", got)
	}
	wants(t, "a sibling folder", "ask", "outside the automatic folders", func(f *facts) { f.AutoFolder = false })
}

func TestC8InitAndSetup(t *testing.T) {
	for _, c := range []struct {
		platform, pid1 string
		hidden         bool
	}{{"linux", "/sbin/init", false}, {"linux", "/usr/lib/systemd/systemd --system", false}, {"linux", "bwrap --unshare-pid", true},
		{"linux", "", true}, {"darwin", "", false}} {
		if got := hiddenSessions(c.platform, c.pid1); got != c.hidden {
			t.Errorf("%s %q: %v", c.platform, c.pid1, got)
		}
	}
	wants(t, "pid 1", "ask", "PID 1 is not init", func(f *facts) { f.HiddenSessions = true })
	wants(t, "setup", "ask", "Worktree setup undo", func(f *facts) { f.Setup = true })
}

func TestT1TheToken(t *testing.T) {
	mtime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	files := []ignoredFile{{Path: ".env", Size: 3, Mtime: mtime}}
	base := func() string { return tokenOf("/a", head, "b", "ask", []string{"x", "y"}, files) }
	first := base()
	if !tokenPattern.MatchString(first) || base() != first {
		t.Fatalf("token %q", first)
	}
	if tokenOf("/a", head, "b", "ask", []string{"y", "x"}, files) != first {
		t.Error("the order of reasons changes the token")
	}
	for name, other := range map[string]string{
		"path":   tokenOf("/b", head, "b", "ask", []string{"x", "y"}, files),
		"head":   tokenOf("/a", strings.Repeat("2", 40), "b", "ask", []string{"x", "y"}, files),
		"branch": tokenOf("/a", head, "c", "ask", []string{"x", "y"}, files),
		"class":  tokenOf("/a", head, "b", "safe", []string{"x", "y"}, files),
		"reason": tokenOf("/a", head, "b", "ask", []string{"x"}, files),
		"new":    tokenOf("/a", head, "b", "ask", []string{"x", "y"}, append(files, ignoredFile{Path: "k"})),
		"size":   tokenOf("/a", head, "b", "ask", []string{"x", "y"}, []ignoredFile{{Path: ".env", Size: 4, Mtime: mtime}}),
		"mtime":  tokenOf("/a", head, "b", "ask", []string{"x", "y"}, []ignoredFile{{Path: ".env", Size: 3, Mtime: mtime.Add(time.Nanosecond)}}),
	} {
		if other == first {
			t.Errorf("%s does not change the token", name)
		}
	}
}
