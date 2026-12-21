package rigor

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// warnPrefix starts every message on stderr. The usage banner after a usage
// error is printed bare, as rigor.rb prints it, and keeps rigor.rb's name,
// which the parity job compares.
const warnPrefix = "flow-tools rigor: "

const banner = "usage: rigor.rb [--base <ref> | --files - | --since <sha>] [--labels a,b] [--config <path>] [--root <dir>] [--json | --summary]"

var options = []rubyish.Opt{
	{Name: "base", Arg: "REF"},
	{Name: "files", Arg: "SOURCE"},
	{Name: "since", Arg: "SHA"},
	{Name: "labels", Arg: "LIST"},
	{Name: "config", Arg: "PATH"},
	{Name: "root", Arg: "DIR"},
	{Name: "json", Flag: true},
	{Name: "summary", Flag: true},
}

// Run is rigor.rb's main, a cli.Tool: the tier on stdout, exit 0 whatever
// happens (a panic too), 2 for a usage error.
func Run(system sys.System, args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	format := "word"
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(stderr, "%s%v → %s\n", warnPrefix, r, fallbackTier)
			out, _ := render(fallback(fmt.Sprint(r), nil), format)
			puts(stdout, out)
			code = 0
		}
	}()
	_, posix := system.Getenv("POSIXLY_CORRECT")
	parsed, err := rubyish.Parse(args, rubyish.Spec{Opts: options, Prog: "rigor.rb", Banner: banner, UTF8: utf8Argv(system, args), Posix: posix})
	if parsed != nil {
		format = formatOf(parsed)
	}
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
		fmt.Fprintf(stderr, "%scannot read the arguments: %s → %s\n", warnPrefix, strings.TrimPrefix(raised.Msg, "ArgumentError: "), fallbackTier)
		out, _ := render(fallback("cannot read the arguments", nil), format)
		puts(stdout, out)
		return 0
	}
	files, hasFiles := parsed.Strings["files"]
	_, hasSince := parsed.Strings["since"]
	switch {
	case hasFiles && files != "-":
		return usageError(stderr, "invalid argument: --files takes - (paths on stdin)")
	case hasFiles && hasSince:
		return usageError(stderr, "invalid argument: --since and --files exclude each other")
	case len(parsed.Rest) > 0:
		return usageError(stderr, "needless argument: "+strings.Join(parsed.Rest, " "))
	}

	o := Options{Base: "origin/main", Labels: []string{}}
	if base, ok := parsed.Strings["base"]; ok {
		o.Base = base
	}
	if labels, ok := parsed.Strings["labels"]; ok {
		for _, label := range rubyish.SplitString(labels, ",") {
			if label = rubyish.Strip(label); label != "" {
				o.Labels = append(o.Labels, label)
			}
		}
	}
	if config, ok := parsed.Strings["config"]; ok {
		o.Config = &config
	}
	if since, ok := parsed.Strings["since"]; ok {
		o.Since = &since
	}
	var result Result
	if hasFiles {
		data, err := io.ReadAll(stdin)
		if err != nil {
			result = fallback(err.Error(), nil)
		} else {
			o.Files = []string{}
			for _, line := range rubyish.Lines(string(data)) {
				if line = rubyish.Chomp(line); line != "" {
					o.Files = append(o.Files, line)
				}
			}
		}
	}
	// rigor.rb reads stdin before it asks for the root.
	if root, ok := parsed.Strings["root"]; ok {
		o.Root = root
	} else if result.Tier == "" {
		var err error
		if o.Root, err = repoRoot(system); err != nil {
			result = fallback(err.Error(), nil)
		}
	}
	if result.Tier == "" {
		result = Classify(system, o)
	}
	out, err := render(result, format)
	if err != nil {
		result = fallback("cannot print the result: "+err.Error(), nil)
		out, _ = render(result, format)
	}
	for _, line := range result.Warnings {
		fmt.Fprintf(stderr, "%s%s\n", warnPrefix, line)
	}
	puts(stdout, out)
	return 0
}

// formatOf is the last of --json and --summary given, as their callbacks
// set it in turn.
func formatOf(p *rubyish.Parsed) string {
	format := "word"
	for _, name := range p.Order {
		if name == "json" || name == "summary" {
			format = name
		}
	}
	return format
}

func usageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "%s%s\n%s\n", warnPrefix, msg, banner)
	return 2
}

func render(r Result, format string) (string, error) {
	switch format {
	case "json":
		return JSON(r)
	case "summary":
		return Summary(r), nil
	}
	return r.Tier, nil
}

// puts is Kernel#puts on one string.
func puts(w io.Writer, s string) {
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	io.WriteString(w, s)
}

// repoRoot is the toplevel of the repository around the working
// directory, else the working directory; Dir.pwd raises when it is gone.
func repoRoot(system sys.System) (string, error) {
	res := system.Run(sys.RunOpts{Argv: []string{"git", "rev-parse", "--show-toplevel"}})
	if res.OK() {
		return rubyish.Strip(string(res.Stdout) + string(res.Stderr)), nil
	}
	return getwd(system)
}

// Getwd is Dir.pwd as getwd answers it, for a port that defaults a
// directory to the working one (snapshot's --root).
func Getwd(system sys.System) (string, error) { return getwd(system) }

// getwd is Dir.pwd: getcwd(3) fails in a removed directory, where Go's
// Getwd on macOS still answers with the old path, so a working directory
// whose path no longer names it fails too.
func getwd(system sys.System) (string, error) {
	cwd, err := system.Getwd()
	if err == nil {
		here, herr := system.Stat(".")
		there, terr := system.Stat(cwd)
		switch {
		case errors.Is(terr, fs.ErrNotExist):
			err = terr
		case herr == nil && terr == nil && here.Sys() != nil && there.Sys() != nil && !os.SameFile(here, there):
			// The path names a directory made since, not this one.
			err = fs.ErrNotExist
		}
	}
	switch {
	case errors.Is(err, fs.ErrPermission):
		return "", errors.New("Permission denied - getcwd")
	case err != nil:
		return "", errors.New("No such file or directory - getcwd")
	}
	return cwd, nil
}

// openError is the message File.read raises for err opening path: Errno's
// strerror, capitalised, "@ rb_sysopen - " and the path.
func openError(err error, path string) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		msg := pe.Err.Error()
		return errors.New(strings.ToUpper(msg[:1]) + msg[1:] + " @ rb_sysopen - " + path)
	}
	return err
}

// utf8Argv is whether Ruby's ARGV would be UTF-8; it matters only for an
// argument that is not ASCII, so the locale is looked up only then.
func utf8Argv(system sys.System, args []string) bool {
	for _, arg := range args {
		for i := 0; i < len(arg); i++ {
			if arg[i] >= 0x80 {
				exists := func(path string) bool { _, err := system.Stat(path); return err == nil }
				return rubyish.UTF8Locale(rubyish.Libc{Getenv: system.Getenv, Platform: system.Platform(), Exists: exists, ReadFile: system.ReadFile})
			}
		}
	}
	return false
}
