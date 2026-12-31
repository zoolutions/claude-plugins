// Command machine-tools is the machine plugin's binary: machine.rb's
// commands (report, reap, govern, status, run, log) and worktrees
// (internal/cleanup), each run under the process name `machine <command>`.
package main

import (
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/zoolutions/claude-plugins/tools/internal/cleanup"
	"github.com/zoolutions/claude-plugins/tools/internal/cli"
	"github.com/zoolutions/claude-plugins/tools/internal/machine"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// version is set at release with -ldflags "-X main.version=<version>";
// the committed machine binaries are built without it, so their bytes
// depend only on the source.
var version = "dev"

// worktreesCommand has its own command line, so it never reaches
// machine.rb's parser.
const worktreesCommand = "worktrees"

// titlePrefix starts the argv[0] of the re-exec: `machine govern`.
const titlePrefix = "machine "

func program() cli.Program {
	tools := cli.Registry{}
	for _, name := range machine.Commands {
		name := name
		tools[name] = func(_ sys.System, args []string, _ io.Reader, out, errw io.Writer) int {
			return command(append([]string{name}, args...), out, errw)
		}
	}
	tools[worktreesCommand] = cleanup.Run
	return cli.Program{Name: "machine-tools", Version: version, Tools: tools}
}

func command(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == worktreesCommand {
		return cleanup.Run(sys.Real{}, args[1:], nil, stdout, stderr)
	}
	ctx := machine.Default()
	ctx.Out, ctx.Err = stdout, stderr
	return machine.Main(args, ctx)
}

// binaryFlag is a word the binary answers itself, as every tools binary
// does, rather than machine.rb's command line.
func binaryFlag(word string) bool {
	switch word {
	case "--version", "--tools", "-h", "--help", "help":
		return true
	}
	return false
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) > 0 && binaryFlag(args[0]) {
		return cli.Dispatch(program(), sys.Real{}, args, stdin, stdout, stderr)
	}
	return command(args, stdout, stderr)
}

// titled reads the re-exec's command line: an argv[0] of `machine <command>`
// carries the command, and the arguments follow it.
func titled(argv []string) ([]string, bool) {
	if len(argv) == 0 || !strings.HasPrefix(argv[0], titlePrefix) {
		return nil, false
	}
	return append([]string{strings.TrimPrefix(argv[0], titlePrefix)}, argv[1:]...), true
}

// retitle is the argv a command re-execs with, so ps shows `machine govern
// --dry-run` (as Process.setproctitle did in Ruby); nil when there is
// nothing to name.
func retitle(args []string) []string {
	if len(args) == 0 || binaryFlag(args[0]) {
		return nil
	}
	return append([]string{titlePrefix + args[0]}, args[1:]...)
}

func main() {
	args, ok := titled(os.Args)
	if !ok {
		args = os.Args[1:]
		// Go cannot retitle a running process: exec this binary once more
		// under the new argv[0]. The re-exec is recognised by that argv[0],
		// so it never loops; when exec fails the command runs as it is.
		if argv := retitle(args); argv != nil {
			if exe, err := os.Executable(); err == nil {
				_ = syscall.Exec(exe, argv, os.Environ())
			}
		}
	}
	os.Exit(run(args, os.Stdin, os.Stdout, os.Stderr))
}
