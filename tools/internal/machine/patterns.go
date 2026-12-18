package machine

import (
	"regexp"
	"strings"
)

// Class is one kind of leftover: its minimum age and whether `reap --auto`
// kills it. Classes is machine.rb's CLASSES in its order: a process falls
// in the first class it matches.
type Class struct {
	Name   string
	MinAge int64
	Auto   bool
}

var Classes = []Class{
	{"orphan", 3600, true},
	{"stale-wait", 6 * 3600, true},
	{"runaway", 1800, true},
	{"gone-worktree", 0, false},
	{"headless-claude", 3600, false},
	{"idle-session", 2 * 86400, false},
}

func classNamed(name string) (Class, bool) {
	for _, c := range Classes {
		if c.Name == name {
			return c, true
		}
	}
	return Class{}, false
}

// One-shot tools that only read: a runaway is one of these under a claude
// session after 30 minutes. sort, find and ls are judged by their arguments.
var (
	readOnlyTools = map[string]bool{"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true, "ack": true, "du": true, "wc": true, "cat": true}
	findWrites    = map[string]bool{"-delete": true, "-exec": true, "-execdir": true, "-ok": true, "-okdir": true, "-fprint": true, "-fprint0": true, "-fprintf": true, "-fls": true}
)

// GovernPatterns are the test runs `govern` demotes unless config.json
// replaces them.
var GovernPatterns = []string{"rspec", "bin/rails test", "pytest", "jest", "vitest", "playwright", "chrome-headless-shell",
	"go test", "cargo test", "mix test"}

// RunnerPatterns decide gone-worktree: test runners, browsers, dev servers.
var RunnerPatterns = append(append([]string(nil), GovernPatterns...), "chrome", "chromium", "Chromium", "Google Chrome for Testing", "headless_shell",
	"firefox", "puma", "rails server", "rails s",
	"bin/dev", "foreman", "overmind", "vite", "webpack", "esbuild",
	"next dev")

// The regexps of machine.rb. Ruby's /x ones are written on one line here
// (/x drops their literal spaces and line breaks), \A and \z anchor as
// Ruby's do, and \s / \S are spelled out as Ruby's ASCII sets with \v.
var (
	// PID 1's children whose executable lives here are the system's or an
	// app's (matched against the executable, not its arguments).
	systemDaemon = regexp.MustCompile(`\A(?:/System/|/usr/libexec/|/usr/sbin/|/sbin/|/Library/|/Applications/|/usr/lib/systemd/|/lib/systemd/|[^ ]*/Library/)|\.app/Contents/|\.xpc/|\.framework/`)
	// An interpreter is judged by its script, wherever it is installed.
	interpreter = regexp.MustCompile(`\A(?:python[\d.]*|Python|ruby|node|perl|sh|bash|zsh|fish)\z`)
	// Started from a worktree shell, still no leftover: session managers,
	// agents and data stores (by executable name).
	keep = regexp.MustCompile(`\A(?:tmux|screen|zellij|mosh-server|ssh-agent|gpg-agent|redis-server|valkey-server|memcached|postgres|mysqld|mongod)\z`)
	// A live IDE (a macOS app is any .app bundle).
	ide = regexp.MustCompile(`\A(?:code|cursor|zed|idea|webstorm|rubymine)\z`)
	// What may stand before a runner: `bundle exec rspec`, `python -m pytest`.
	launcher  = regexp.MustCompile(`\A(?:env|time|nice|nohup|exec|bundle|be|ruby|node|python[\d.]*|Python|npx|pnpm|pnpx|yarn|npm|run|bun|bunx|deno|uv|poetry|pipenv|xvfb-run|sh|bash|zsh)\z`)
	claude    = regexp.MustCompile(`\A(?:` + nonSpace + `*/)?claude(?:` + space + `|\z)|\A.*/claude-code/[^/]+/claude(?:` + space + `|\z)|\A` + nonSpace + `*node` + nonSpace + `*` + space + `+` + nonSpace + `*claude-code/cli\.m?js`)
	wait      = regexp.MustCompile(`(?:\A|[ \t\n\v\f\r;&|(])(?:until|while|sleep)` + space)
	subreaper = regexp.MustCompile(`\A` + nonSpace + `*systemd --user`)
	// command[/eval '(.*)'/m, 1]: the first "eval '" to the last quote.
	evalBody = regexp.MustCompile(`(?s)eval '(.*)'`)
)

const (
	leadWords = 8
	normalQoS = "--machine-normal-qos"
	snapshot  = "shell-snapshots/snapshot-"
	worktree  = "/.claude/worktrees/"
)

// executableName is the command's first word's basename, without a
// trailing ":" (a login shell's "-fish:" style title).
func executableName(command string) string {
	f := fields(command)
	first := ""
	if len(f) > 0 {
		first = f[0]
	}
	return strings.TrimSuffix(basename(first), ":")
}

// head is command.split(" -", 2).first: the executable, spaces and all,
// up to its first flag.
func head(command string) string {
	h, _, _ := strings.Cut(command, " -")
	return h
}

// readOnlyTool: grep and its kin, du, wc, cat, sort without -o, find
// without -delete or -exec, ls -R.
func readOnlyTool(command string) bool {
	f := fields(command)
	if len(f) == 0 {
		return false
	}
	args := f[1:]
	switch name := basename(f[0]); {
	case readOnlyTools[name]:
		return true
	case name == "sort":
		for _, a := range args {
			if sortOutput.MatchString(a) || strings.HasPrefix(a, "--output") {
				return false
			}
		}
		return true
	case name == "find":
		for _, a := range args {
			if findWrites[a] {
				return false
			}
		}
		return true
	case name == "ls":
		for _, a := range args {
			if a == "--recursive" || lsRecursive.MatchString(a) {
				return true
			}
		}
	}
	return false
}

var (
	sortOutput  = regexp.MustCompile(`\A-[a-zA-Z]*o`)
	lsRecursive = regexp.MustCompile(`\A-[a-zA-Z]*R`)
)

// Patterns matches a pattern where the command runs it: as the executable,
// or after launchers, flags and VAR=value words, never as a word in an
// argument (`tail -f log/rspec.log`, `claude -p "fix the rspec failures"`).
type Patterns struct {
	names    []string
	patterns [][]string
}

// NewPatterns is Machine.matcher: a blank pattern matches nothing.
func NewPatterns(names []string) Patterns {
	p := Patterns{names: names}
	for _, n := range names {
		if f := fields(n); len(f) > 0 {
			p.patterns = append(p.patterns, f)
		}
	}
	return p
}

// Match is Patterns#match?.
func (p Patterns) Match(command string) bool {
	if p.bundled(command) {
		return true
	}
	words := fields(command)
	if len(words) > leadWords {
		words = words[:leadWords]
	}
	for i, w := range words {
		words[i] = strings.NewReplacer(`'`, "", `"`, "").Replace(w)
	}
	for i := range words {
		for _, pattern := range p.patterns {
			if at(words, i, pattern) {
				return true
			}
		}
		if !lead(words[i], i) {
			return false
		}
	}
	return false
}

// bundled: a macOS app's executable may have spaces in its name
// (…/MacOS/Google Chrome for Testing).
func (p Patterns) bundled(command string) bool {
	executable := strip(head(command))
	if !strings.Contains(executable, ".app/Contents/MacOS/") {
		return false
	}
	for _, name := range p.names {
		if strings.HasSuffix(executable, "/MacOS/"+name) {
			return true
		}
	}
	return false
}

func at(words []string, index int, pattern []string) bool {
	first := words[index]
	// A script in the runner's own package, after a launcher:
	// node …/node_modules/jest/bin/jest.js, …/node_modules/@playwright/test/cli.js.
	if index > 0 && len(pattern) == 1 &&
		(strings.Contains(first, "/node_modules/"+pattern[0]+"/") || strings.Contains(first, "/node_modules/@"+pattern[0]+"/test/")) {
		return true
	}
	if first != pattern[0] && !strings.HasSuffix(first, "/"+pattern[0]) {
		return false
	}
	for i, word := range pattern[1:] {
		if index+1+i >= len(words) || words[index+1+i] != word {
			return false
		}
	}
	return true
}

func lead(word string, index int) bool {
	return launcher.MatchString(basename(word)) || (index > 0 && (strings.HasPrefix(word, "-") || strings.Contains(word, "=")))
}
