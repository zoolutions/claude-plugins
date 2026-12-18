package budget

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// prog is the name the script's usage and warnings carry; the parity job
// pins the banner, so it stays budget.rb.
const prog = "budget.rb"

const banner = "usage: budget.rb [--notes FILE] [--estimate FILE | --issue N [--repo OWNER/NAME]] [--validator N] [--review N]"

var options = []rubyish.Opt{
	{Name: "notes", Arg: "FILE"},
	{Name: "estimate", Arg: "FILE"},
	{Name: "issue", Arg: "N", Integer: true},
	{Name: "repo", Arg: "OWNER/NAME"},
	{Name: "validator", Arg: "N", Integer: true},
	{Name: "review", Arg: "N", Integer: true},
}

// Run is main, a cli.Tool: it prints the budget line and returns the exit
// code. A signal, never a stop: 0 always (an unexpected error is warned on
// stderr), 2 for a usage error; --help exits 0, --version 1, as
// OptionParser's do.
func Run(system sys.System, args []string, _ io.Reader, stdout, stderr io.Writer) int {
	_, posix := system.Getenv("POSIXLY_CORRECT")
	parsed, err := rubyish.Parse(args, rubyish.Spec{Opts: options, Prog: prog, Banner: banner, UTF8: utf8Argv(system, args), Posix: posix})
	var exit *rubyish.Exit
	var usage *rubyish.Error
	var raised *rubyish.Raise
	switch {
	case errors.As(err, &exit):
		io.WriteString(stdout, exit.Stdout)
		io.WriteString(stderr, exit.Stderr)
		return exit.Code
	case errors.As(err, &usage):
		fmt.Fprintf(stderr, "%s: %s\n", prog, usage.Msg)
		return 2
	case errors.As(err, &raised):
		fmt.Fprintf(stderr, "%s: %s (no budget line)\n", prog, raised.Msg)
		return 0
	}
	if len(parsed.Rest) > 0 {
		fmt.Fprintf(stderr, "%s: invalid argument: %s\n", prog, strings.Join(parsed.Rest, " "))
		return 2
	}
	text, ok, err := budget(system, parsed)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %s (no budget line)\n", prog, err)
		return 0
	}
	if ok {
		fmt.Fprintln(stdout, text)
	}
	return 0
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

func budget(system sys.System, p *rubyish.Parsed) (string, bool, error) {
	notesPath, given := p.Strings["notes"]
	if !given {
		notesPath = "implementation-notes.md"
	}
	notes, found, err := read(system, notesPath)
	if err != nil || !found {
		return "", false, err
	}
	fallback, haveFallback, err := read(system, p.Strings["estimate"])
	if err != nil {
		return "", false, err
	}
	issue := p.Integers["issue"]
	if !haveFallback && issue != nil && len(Estimate(notes)) == 0 {
		var repo *string
		if r, given := p.Strings["repo"]; given {
			repo = &r
		}
		fallback, _, err = IssueText(system, issue, repo)
		if err != nil {
			return "", false, err
		}
	}
	text, ok := Line(Input{Notes: notes, Estimate: fallback, Validator: p.Integers["validator"],
		Review: p.Integers["review"], Issue: issue, Now: system.Now(),
		Local: rubyish.LocalZone(rubyish.Libc{Getenv: system.Getenv, Platform: system.Platform(), ReadFile: system.ReadFile})})
	return text, ok, nil
}

// read is the file as UTF-8, invalid bytes scrubbed; found is false unless
// path is a regular file, symlinks followed (File.file?).
func read(system sys.System, path string) (text string, found bool, err error) {
	if path == "" {
		return "", false, nil
	}
	info, err := system.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", false, nil
	}
	raw, err := system.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	return rubyish.Scrub(raw), true, nil
}
