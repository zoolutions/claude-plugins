package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func TestRegistersThePortedTools(t *testing.T) {
	if names := program().Names(); !reflect.DeepEqual(names, []string{"budget", "effort", "load", "rigor", "snapshot", "worktrees"}) {
		t.Errorf("flow-tools registers %v", names)
	}
}

func TestVersionAndTools(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--version"}, strings.NewReader(""), &stdout, &stderr); code != 0 || stdout.String() != "flow-tools dev\n" {
		t.Errorf("--version = %d %q %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"--tools"}, strings.NewReader(""), &stdout, &stderr); code != 0 || stdout.String() != "budget effort load rigor snapshot worktrees\n" {
		t.Errorf("--tools = %d %q", code, stdout.String())
	}
	stderr.Reset()
	if code := run([]string{"no-such-tool"}, strings.NewReader(""), &stdout, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "is not a tool of this binary") {
		t.Errorf("an unregistered tool = %d %q", code, stderr.String())
	}
}

func TestBudgetRunsThroughDispatch(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"budget", "--help"}, strings.NewReader(""), &stdout, &stderr); code != 0 ||
		!strings.HasPrefix(stdout.String(), "usage: budget.rb [--notes FILE]") {
		t.Errorf("budget --help = %d %q %q", code, stdout.String(), stderr.String())
	}
}
