package cleanup

import (
	"bytes"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

func okResult(out string) sys.RunResult { return sys.RunResult{Stdout: []byte(out)} }

func TestU6UsageErrors(t *testing.T) {
	for _, args := range []string{"--auto --remove 0123456789ab", "--remove 0123456789ab --auto", "--auto --size",
		"--auto --json", "--remove 0123456789ab --json", "--remove 0123456789ab --size", "--remove", "--remove --dry-run",
		"--remove 0123456789AB", "--remove 123", "--remove /code/acme/app", "--force", "--auto --force", "stray",
		"--auto 0123456789ab", "--dry-run", "--older-than 59m", "--older-than soon", "--older-than", "--root"} {
		system := sysfake.New()
		var out, errw bytes.Buffer
		if code := Run(system, strings.Fields(args), nil, &out, &errw); code != 2 || !strings.Contains(errw.String(), "usage: machine-tools worktrees") {
			t.Errorf("%q: %d %q", args, code, errw.String())
		}
		if len(system.Runs) != 0 {
			t.Errorf("%q ran %v", args, system.Runs)
		}
	}
	for _, args := range []string{"--remove 0123456789ab abcdef012345 --dry-run", "--auto --older-than=1h", "--root=/x --size --json", "--older-than 2d --auto"} {
		if _, err := parse(strings.Fields(args)); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
}
