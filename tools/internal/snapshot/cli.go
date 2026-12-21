package snapshot

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rigor"
	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// warnPrefix starts every message on stderr; the usage banner keeps the
// script's name.
const warnPrefix = "flow-tools snapshot: "

const banner = "usage: snapshot.rb record|check|prune [--tier <tier>] [--branch <name>] [--base <ref>] [--labels a,b] [--root <dir>]"

var options = []rubyish.Opt{
	{Name: "branch", Arg: "NAME"},
	{Name: "base", Arg: "REF"},
	{Name: "root", Arg: "DIR"},
	{Name: "tier", Arg: "TIER", Enum: rigor.Tiers},
	{Name: "labels", Arg: "LIST"},
}

// Run is snapshot.rb's main, a cli.Tool: the command is the first
// argument, its options follow. Exit 0 for any decision, 1 when record or
// prune fails (or anything the script does not rescue), 2 for a usage
// error.
func Run(system sys.System, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// Dir.pwd runs before the arguments are read.
	cwd, err := rigor.Getwd(system)
	if err != nil {
		return die(stderr, err)
	}
	var command string
	var rest []string
	if len(args) > 0 {
		command, rest = args[0], args[1:]
	}
	_, posix := system.Getenv("POSIXLY_CORRECT")
	parsed, err := rubyish.Parse(rest, rubyish.Spec{Opts: options, Prog: "snapshot.rb", Banner: banner, UTF8: highArg(rest) && utf8Locale(system), Posix: posix})
	var exit *rubyish.Exit
	var usage *rubyish.Error
	switch {
	case errors.As(err, &exit):
		io.WriteString(stdout, exit.Stdout)
		io.WriteString(stderr, exit.Stderr)
		return exit.Code
	case errors.As(err, &usage):
		return usageError(stderr, usage.Msg)
	case err != nil:
		return die(stderr, err)
	case len(parsed.Rest) > 0:
		return usageError(stderr, "invalid argument: unexpected "+strings.Join(parsed.Rest, " "))
	}

	o := Options{Root: cwd, Base: "origin/main", Labels: []string{}}
	if root, ok := parsed.Strings["root"]; ok {
		o.Root = root
	}
	if base, ok := parsed.Strings["base"]; ok {
		o.Base = base
	}
	if branch, ok := parsed.Strings["branch"]; ok {
		o.Branch = &branch
	}
	o.Tier = parsed.Strings["tier"]
	if labels, ok := parsed.Strings["labels"]; ok {
		for _, label := range rubyish.SplitString(labels, ",") {
			if label = rubyish.Strip(label); label != "" {
				o.Labels = append(o.Labels, label)
			}
		}
	}

	switch command {
	case "record":
		sha, err := Record(system, o)
		if err != nil {
			return die(stderr, err)
		}
		top, err := toplevel(system, o.Root)
		if err != nil {
			return die(stderr, err)
		}
		ref, err := refFor(system, top, o.Branch)
		if err != nil {
			return die(stderr, err)
		}
		puts(stdout, "Recorded "+prefix(sha, 7)+" as "+ref)
	case "check":
		d, err := Check(system, o)
		if err == nil && d.Mode == "full" {
			err = mixedEncodings(system, d.Reason, o)
		}
		if err != nil {
			return die(stderr, err)
		}
		puts(stdout, Render(d))
	case "prune":
		refs, err := Prune(system, o.Root)
		if err != nil {
			return die(stderr, err)
		}
		for _, ref := range refs {
			puts(stdout, "Deleted "+ref)
		}
	default:
		return usageError(stderr, "invalid argument: command must be record, check or prune")
	}
	return 0
}

// mixedEncodings is the error Ruby raises rendering a full decision whose
// reason carries an argument's bytes past ASCII under a locale that is not
// UTF-8: ARGV is then BINARY (US-ASCII on Linux), which does not join the
// "—" of the rendered line.
func mixedEncodings(system sys.System, reason string, o Options) error {
	values := []string{o.Base}
	if o.Branch != nil {
		values = append(values, *o.Branch)
	}
	for _, v := range values {
		if highBytes(v) && strings.Contains(reason, v) && !utf8Locale(system) {
			return &crash{"incompatible character encodings"}
		}
	}
	return nil
}

func highArg(args []string) bool {
	for _, arg := range args {
		if highBytes(arg) {
			return true
		}
	}
	return false
}

func usageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "%s%s\n%s\n", warnPrefix, msg, banner)
	return 2
}

// die is the end of a command that failed: a snapshot Error, or what Ruby
// would end with a backtrace. Both exit 1.
func die(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "%s%s\n", warnPrefix, err)
	return 1
}

// puts is Kernel#puts on one string.
func puts(w io.Writer, s string) {
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	io.WriteString(w, s)
}
