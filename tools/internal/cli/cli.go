// Package cli dispatches a binary's first argument to one of its tools.
package cli

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// Tool runs one tool: args without the tool's name, stdin for `--files -`
// and the like. It returns the process's exit code.
type Tool func(system sys.System, args []string, stdin io.Reader, stdout, stderr io.Writer) int

// Registry maps a tool's name to its Tool.
type Registry map[string]Tool

// Program is one binary: flow-tools or machine-tools.
type Program struct {
	Name    string
	Version string
	Tools   Registry
}

// Names is the registered tool names, sorted.
func (p Program) Names() []string {
	names := make([]string, 0, len(p.Tools))
	for name := range p.Tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (p Program) usage(w io.Writer) {
	tools := strings.Join(p.Names(), " ")
	if tools == "" {
		tools = "(none yet)"
	}
	fmt.Fprintf(w, "usage: %s <tool> [args...] | --version | --tools\ntools: %s\n", p.Name, tools)
}

// Dispatch runs the tool args[0] names with the rest of args. --version
// prints "<name> <version>", --tools the tool names on one line (the release
// workflow reads it), -h/--help/help the usage; each exits 0. A missing or
// unknown tool prints the usage to stderr and exits 2.
func Dispatch(p Program, system sys.System, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		p.usage(stderr)
		return 2
	}
	switch args[0] {
	case "--version":
		fmt.Fprintf(stdout, "%s %s\n", p.Name, p.Version)
		return 0
	case "--tools":
		fmt.Fprintln(stdout, strings.Join(p.Names(), " "))
		return 0
	case "-h", "--help", "help":
		p.usage(stdout)
		return 0
	}
	tool, ok := p.Tools[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "%s: %q is not a tool of this binary\n", p.Name, args[0])
		p.usage(stderr)
		return 2
	}
	return tool(system, args[1:], stdin, stdout, stderr)
}
