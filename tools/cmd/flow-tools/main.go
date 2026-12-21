// Command flow-tools runs the flow plugin's tools (effort, budget, load, rigor, snapshot, worktrees), each registered by the PR that ports it.
package main

import (
	"io"
	"os"

	"github.com/zoolutions/claude-plugins/tools/internal/budget"
	"github.com/zoolutions/claude-plugins/tools/internal/cli"
	"github.com/zoolutions/claude-plugins/tools/internal/effort"
	"github.com/zoolutions/claude-plugins/tools/internal/load"
	"github.com/zoolutions/claude-plugins/tools/internal/rigor"
	"github.com/zoolutions/claude-plugins/tools/internal/snapshot"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/worktrees"
)

// version is set at release with -ldflags "-X main.version=<version>".
var version = "dev"

func program() cli.Program {
	return cli.Program{Name: "flow-tools", Version: version, Tools: cli.Registry{
		"budget":    budget.Run,
		"effort":    effort.Run,
		"load":      load.Run,
		"rigor":     rigor.Run,
		"snapshot":  snapshot.Run,
		"worktrees": worktrees.Run,
	}}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return cli.Dispatch(program(), sys.Real{}, args, stdin, stdout, stderr)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
