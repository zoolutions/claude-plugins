package effort

import (
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// The banner the parity job pins: it is stdout, so it still names effort.rb.
const (
	banner = "Usage: effort.rb [<pr>] [options]"
	usage  = "(usage: effort.rb [<pr>] [--write] [--estimate FILE] …)"
)

// env is one run: the machine, its local time zone, and what a run reads
// once (transcripts, origins).
type env struct {
	sys         sys.System
	local       rubyish.Zone
	transcripts map[string]*Transcript
	origins     map[string]string
	ours        string
	oursKnown   bool
}

func newEnv(system sys.System) *env {
	return &env{sys: system, transcripts: map[string]*Transcript{}, origins: map[string]string{},
		local: rubyish.LocalZone(rubyish.Libc{Getenv: system.Getenv, Platform: system.Platform(), ReadFile: system.ReadFile})}
}

var prNumberRe = regexp.MustCompile(`(?i)\A(?:PR|#)?([0-9]+)\z`)

// prNumber is pr_number: "570", "#570", "PR570", however the PR was typed.
func prNumber(text string) (*big.Int, bool) {
	m := prNumberRe.FindStringSubmatch(text)
	if m == nil {
		return nil, false
	}
	n, _ := new(big.Int).SetString(m[1], 10)
	return n, true
}

var errInvalid = errors.New("invalid argument")

func (e *env) spec(utf8 bool) rubyish.Spec {
	timeArg := func(val string) error {
		if _, ok := ParseTimeArg(val, e.local); !ok {
			return &rubyish.Raise{Msg: "ArgumentError: no time information in " + fmt.Sprintf("%q", val)}
		}
		return nil
	}
	_, posix := e.sys.Getenv("POSIXLY_CORRECT")
	return rubyish.Spec{Prog: "effort.rb", Banner: banner, UTF8: utf8, Posix: posix, Opts: []rubyish.Opt{
		{Name: "pr", Arg: "N", Check: func(val string) error {
			if _, ok := prNumber(val); !ok {
				return errInvalid
			}
			return nil
		}},
		{Name: "issue", Arg: "N", Integer: true},
		{Name: "branch", Arg: "NAME"},
		{Name: "base", Arg: "NAME"},
		{Name: "repo", Arg: "OWNER/NAME"},
		{Name: "estimate", Arg: "FILE"},
		{Name: "session", Arg: "ID", Desc: "a session file's id, or a session_/cse_ id from a trailer"},
		{Name: "since", Arg: "TIME", Check: timeArg},
		{Name: "until", Arg: "TIME", Check: timeArg},
		{Name: "json", Flag: true},
		{Name: "write", Flag: true, Desc: "replace the PR body's section (needs --pr)"},
	}}
}

// options is options: the parsed command line, or the error Ruby raises
// (an OptionParser::ParseError, or an ArgumentError from a value).
func (e *env) options(args []string) (Options, error) {
	parsed, err := rubyish.Parse(args, e.spec(utf8Argv(e.sys, args)))
	if err != nil {
		return Options{}, err
	}
	if len(parsed.Rest) > 1 {
		return Options{}, &rubyish.Error{Msg: "invalid argument: " + strings.Join(parsed.Rest, " ")}
	}
	var opts Options
	str := func(name string) *string {
		if v, ok := parsed.Strings[name]; ok {
			return &v
		}
		return nil
	}
	if v := str("pr"); v != nil {
		opts.PR, _ = prNumber(*v)
	}
	opts.Issue = parsed.Integers["issue"]
	opts.Branch, opts.Base, opts.Repo, opts.Estimate = str("branch"), str("base"), str("repo"), str("estimate")
	opts.Sessions = parsed.Lists["session"]
	at := func(name string) *time.Time {
		if v := str(name); v != nil {
			t, _ := ParseTimeArg(*v, e.local)
			return &t
		}
		return nil
	}
	opts.Since, opts.Until = at("since"), at("until")
	opts.JSON, opts.Write = parsed.Flags["json"], parsed.Flags["write"]
	if opts.PR == nil && len(parsed.Rest) == 1 {
		n, ok := prNumber(parsed.Rest[0])
		if !ok {
			return Options{}, &rubyish.Error{Msg: "invalid argument: " + parsed.Rest[0]}
		}
		opts.PR = n
	}
	return opts, nil
}

// Run is main, a cli.Tool: it prints the section, the --json report, or
// writes the section into the PR's body. Every failure is exit 1, as Ruby's
// abort and its uncaught exceptions are; --help exits 0.
func Run(system sys.System, args []string, _ io.Reader, stdout, stderr io.Writer) int {
	e := newEnv(system)
	opts, err := e.options(args)
	var exit *rubyish.Exit
	var parseErr *rubyish.Error
	switch {
	case errors.As(err, &exit):
		io.WriteString(stdout, exit.Stdout)
		io.WriteString(stderr, exit.Stderr)
		return exit.Code
	case errors.As(err, &parseErr):
		fmt.Fprintf(stderr, "effort: %s %s\n", parseErr.Msg, usage)
		return 1
	case err != nil:
		fmt.Fprintf(stderr, "effort.rb: %s\n", err)
		return 1
	}
	if opts.Write && opts.PR == nil {
		fmt.Fprintln(stderr, "effort: --write needs a PR")
		return 1
	}
	if err := e.main(opts, stdout); err != nil {
		var a *abort
		if errors.As(err, &a) {
			fmt.Fprintln(stderr, a.msg)
		} else {
			fmt.Fprintf(stderr, "effort: %s\n", err)
		}
		return 1
	}
	return 0
}

func (e *env) main(opts Options, stdout io.Writer) error {
	data, err := e.Measure(opts)
	if err != nil {
		return err
	}
	if opts.JSON {
		text, err := rubyish.PrettyJSON(data)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, text)
		return err
	}
	section, err := Render(data)
	if err != nil {
		return err
	}
	if !opts.Write {
		_, err = fmt.Fprintf(stdout, "%s\n\n%s\n", Heading, section)
		return err
	}
	number := opts.PR.String()
	view := append(append([]string{"gh", "pr", "view", number}, repoArgs(opts.Repo)...), "--json", "body")
	body, err := jsonOf(e.run(nil, view...))
	if err != nil {
		return err
	}
	if body == nil {
		return &abort{"effort: cannot read PR #" + number + "'s body"}
	}
	updated := Splice(body.Value("body"), section)
	edit := append(append([]string{"gh", "pr", "edit", number}, repoArgs(opts.Repo)...), "--body-file", "-")
	if e.run(&updated, edit...) == nil {
		return &abort{"effort: gh pr edit failed"}
	}
	_, err = fmt.Fprintf(stdout, "updated the %s section of PR #%s\n", strings.TrimPrefix(Heading, "## "), number)
	return err
}

// utf8Argv is whether Ruby's ARGV would be UTF-8; it matters only for an
// argument that is not ASCII, so the locale is looked up only then (as
// budget's).
func utf8Argv(system sys.System, args []string) bool {
	for _, arg := range args {
		if !ascii([]byte(arg)) {
			exists := func(path string) bool { _, err := system.Stat(path); return err == nil }
			return rubyish.UTF8Locale(rubyish.Libc{Getenv: system.Getenv, Platform: system.Platform(), Exists: exists, ReadFile: system.ReadFile})
		}
	}
	return false
}
