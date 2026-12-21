package worktrees

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rigor"
	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// warnPrefix starts every message on stderr.
const warnPrefix = "flow-tools worktrees: "

const usageText = "Usage: flow-tools worktrees [--repo <path>] [--cwd <dir>] [--json] [--no-size]\n" +
	"       flow-tools worktrees --all [--root <dir>] [--cwd <dir>] [--json] [--no-size]"

var options = []rubyish.Opt{
	{Name: "repo", Arg: "PATH"},
	{Name: "all", Flag: true},
	{Name: "root", Arg: "DIR"},
	{Name: "cwd", Arg: "DIR"},
	{Name: "json", Flag: true},
	{Name: "no-size", Flag: true},
}

// Run is worktrees.rb's CLI, a cli.Tool: exit 0 with the report, 2 for a
// usage error or a path that is no git repository, 1 for anything the
// script would end with a backtrace on.
func Run(system sys.System, args []string, _ io.Reader, stdout, stderr io.Writer) int {
	return run(system, Machine(system), args, stdout, stderr)
}

// run takes the machine twice: as sys.System for the working directory,
// the environment and the locale, and as System for the scan, which tests
// replace.
func run(system sys.System, machine System, args []string, stdout, stderr io.Writer) (code int) {
	defer func() {
		if p := recover(); p != nil {
			c, ok := p.(crash)
			if !ok {
				panic(p)
			}
			fmt.Fprintf(stderr, "%s%s\n", warnPrefix, c.msg)
			code = 1
		}
	}()
	// Arguments are tagged UTF-8 whatever the locale, so OptionParser
	// raises on one that is not. The banner is OptionParser's default, the
	// program name without its extension.
	parsed, err := rubyish.Parse(args, rubyish.Spec{Opts: options, Prog: "worktrees.rb",
		Banner: "Usage: worktrees [options]", UTF8: true})
	var exit *rubyish.Exit
	var usage *rubyish.Error
	var raised *rubyish.Raise
	switch {
	case errors.As(err, &exit):
		io.WriteString(stdout, exit.Stdout)
		io.WriteString(stderr, exit.Stderr)
		return exit.Code
	case errors.As(err, &usage):
		return usageError(stderr, usage.Msg)
	case errors.As(err, &raised):
		return usageError(stderr, "an argument is not valid UTF-8")
	case err != nil:
		return usageError(stderr, err.Error())
	case len(parsed.Rest) > 0:
		return usageError(stderr, "unexpected argument: "+strings.Join(parsed.Rest, " "))
	}
	repo, hasRepo := parsed.Strings["repo"]
	root, hasRoot := parsed.Strings["root"]
	all := parsed.Flags["all"]
	switch {
	case hasRoot && !all:
		return usageError(stderr, "--root needs --all")
	case hasRepo && all:
		return usageError(stderr, "--repo and --all exclude each other")
	}

	c := &cliPaths{system: system}
	cwdArg, ok := parsed.Strings["cwd"]
	if !ok {
		cwdArg = c.pwd()
	}
	launcher, set := system.Getenv("FLOW_TOOLS_LAUNCHER")
	if !set || launcher == "" {
		launcher = "flow-tools"
	}
	opts := Options{Cwd: c.path(cwdArg), Size: !parsed.Flags["no-size"], Launcher: launcher,
		LauncherBytes: !utf8Locale(system)}
	var scan *Scan
	if all {
		if !hasRoot {
			root = "~/Code"
		}
		scan = ScanAll(machine, c.path(root), opts)
	} else {
		var repoPath *string
		if hasRepo {
			p := c.path(repo)
			repoPath = &p
		}
		scan, err = ScanRepo(machine, repoPath, opts)
		var notRepo notARepository
		if errors.As(err, &notRepo) {
			fmt.Fprintf(stderr, "%s%s\n", warnPrefix, notRepo.Error())
			return 2
		}
	}
	scan = Printable(scan)
	text := Format(scan)
	if parsed.Flags["json"] {
		out, err := JSON(scan)
		if err != nil {
			raise(err.Error())
		}
		text = out + "\n"
	}
	io.WriteString(stdout, text)
	return 0
}

func usageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "%s%s\n%s\n", warnPrefix, msg, usageText)
	return 2
}

func utf8Locale(system sys.System) bool {
	exists := func(path string) bool { _, err := system.Stat(path); return err == nil }
	return rubyish.UTF8Locale(rubyish.Libc{Getenv: system.Getenv, Platform: system.Platform(), Exists: exists,
		ReadFile: system.ReadFile})
}

// cliPaths expands the path arguments as CLI.path does.
type cliPaths struct {
	system sys.System
	cwd    *string
}

// pwd is Dir.pwd: getcwd, composed on macOS; a removed directory raises.
func (c *cliPaths) pwd() string {
	if c.cwd == nil {
		cwd, err := rigor.Getwd(c.system)
		if err != nil {
			raise(err.Error())
		}
		if c.system.Platform() == "darwin" {
			cwd = rubyish.NormalizeOSPath(cwd)
		}
		c.cwd = &cwd
	}
	return *c.cwd
}

func (c *cliPaths) expand(path, dir string) string {
	expanded, err := rubyish.ExpandPath(path, dir, "/", c.system.Getenv)
	if err != nil {
		raise(err.Error())
	}
	return expanded
}

// path is "~" and "~/x" from HOME, an absolute or "~user" path as it is, a
// relative one from the working directory; then expanded again.
func (c *cliPaths) path(text string) string {
	var expanded string
	switch {
	case text == "~" || strings.HasPrefix(text, "~/"):
		rest := ""
		if len(text) > 2 {
			rest = text[2:]
		}
		expanded = rubyish.Join(c.expand("~", ""), rest)
	case strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~"):
		expanded = c.expand(text, "")
	default:
		expanded = c.expand(text, c.pwd())
	}
	return c.expand(expanded, "")
}
