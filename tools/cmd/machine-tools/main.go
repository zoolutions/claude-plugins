// Command machine-tools runs the machine plugin's tool, registered by the PR that ports machine.rb.
package main

import (
	"io"
	"os"

	"github.com/zoolutions/claude-plugins/tools/internal/cli"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// version is set at release with -ldflags "-X main.version=<version>".
var version = "dev"

func program() cli.Program {
	return cli.Program{Name: "machine-tools", Version: version, Tools: cli.Registry{}}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return cli.Dispatch(program(), sys.Real{}, args, stdin, stdout, stderr)
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
