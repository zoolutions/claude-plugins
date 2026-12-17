package cli_test

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/cli"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

func program() cli.Program {
	return cli.Program{
		Name:    "flow-tools",
		Version: "1.2.3",
		Tools: cli.Registry{
			"zeta": func(_ sys.System, _ []string, _ io.Reader, _, _ io.Writer) int { return 0 },
			"echo": func(system sys.System, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
				in, _ := io.ReadAll(stdin)
				pid := system.Pid()
				_, _ = io.WriteString(stdout, strings.Join(args, ",")+"|"+string(in))
				_, _ = io.WriteString(stderr, "pid "+string(rune('0'+pid)))
				return 7
			},
		},
	}
}

func TestDispatch(t *testing.T) {
	cases := []struct {
		name       string
		prog       cli.Program
		args       []string
		stdin      string
		wantCode   int
		wantStdout string
		wantStderr string // substring; "" means stderr must be empty
	}{
		{name: "version", prog: program(), args: []string{"--version"}, wantStdout: "flow-tools 1.2.3\n"},
		{name: "tools sorted on one line", prog: program(), args: []string{"--tools"}, wantStdout: "echo zeta\n"},
		{name: "tools of an empty registry is an empty line", prog: cli.Program{Name: "flow-tools", Version: "dev"},
			args: []string{"--tools"}, wantStdout: "\n"},
		{name: "a tool gets its args, stdin, writers and system, and its exit code is returned",
			prog: program(), args: []string{"echo", "a", "", "b c"}, stdin: "in", wantCode: 7,
			wantStdout: "a,,b c|in", wantStderr: "pid 4"},
		{name: "no argument prints usage and exits 2", prog: program(), args: nil, wantCode: 2,
			wantStderr: "usage: flow-tools <tool>"},
		{name: "an unknown tool exits 2 with usage", prog: program(), args: []string{"nope", "x"}, wantCode: 2,
			wantStderr: `flow-tools: "nope" is not a tool of this binary`},
		{name: "unknown lists the tools", prog: program(), args: []string{"nope"}, wantCode: 2,
			wantStderr: "tools: echo zeta"},
		{name: "an empty registry says so", prog: cli.Program{Name: "machine-tools", Version: "dev"},
			args: []string{"budget"}, wantCode: 2, wantStderr: "tools: (none yet)"},
		{name: "help goes to stdout", prog: program(), args: []string{"--help"}, wantStdout: "usage: flow-tools <tool>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := sysfake.New()
			fake.PID = 4
			var stdout, stderr bytes.Buffer
			code := cli.Dispatch(tc.prog, fake, tc.args, strings.NewReader(tc.stdin), &stdout, &stderr)
			if code != tc.wantCode {
				t.Errorf("exit code = %d, want %d", code, tc.wantCode)
			}
			if tc.name == "help goes to stdout" {
				if !strings.Contains(stdout.String(), tc.wantStdout) {
					t.Errorf("stdout = %q, want it to contain %q", stdout.String(), tc.wantStdout)
				}
			} else if stdout.String() != tc.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tc.wantStdout)
			}
			if tc.wantStderr == "" && stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

func TestNamesAreSorted(t *testing.T) {
	got := strings.Join(program().Names(), " ")
	if got != "echo zeta" {
		t.Errorf("Names() = %q", got)
	}
}
