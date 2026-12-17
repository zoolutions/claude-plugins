package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRegistersNoToolYet(t *testing.T) {
	if names := program().Names(); len(names) != 0 {
		t.Errorf("machine-tools registers %v; a tool is registered by the PR that ports it", names)
	}
}

func TestVersionAndTools(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--version"}, strings.NewReader(""), &stdout, &stderr); code != 0 || stdout.String() != "machine-tools dev\n" {
		t.Errorf("--version = %d %q %q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := run([]string{"--tools"}, strings.NewReader(""), &stdout, &stderr); code != 0 || stdout.String() != "\n" {
		t.Errorf("--tools = %d %q", code, stdout.String())
	}
	stderr.Reset()
	if code := run([]string{"budget"}, strings.NewReader(""), &stdout, &stderr); code != 2 ||
		!strings.Contains(stderr.String(), "is not a tool of this binary") {
		t.Errorf("an unregistered tool = %d %q", code, stderr.String())
	}
}
