package machine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWhatOtherCommandsBorrow(t *testing.T) {
	// It is the classifier's matcher, over the classifier's own fixtures.
	found := 0
	for _, row := range fxRows(fxPS) {
		if IsAgentCommand(row.Command) != claude.MatchString(row.Command) {
			t.Errorf("IsAgentCommand(%q) differs from the classifier", row.Command)
		}
		if IsAgentCommand(row.Command) {
			found++
		}
	}
	if found == 0 || IsAgentCommand("vim notes.md") || IsAgentCommand("/bin/zsh -l") {
		t.Errorf("IsAgentCommand: %d in the fixtures", found)
	}
	rows := []Row{{PID: 1}, {PID: 10, PPID: 1}, {PID: 20, PPID: 10}, {PID: 30, PPID: 10}}
	if got := Ancestors(rows, 20); !reflect.DeepEqual(got, map[int]bool{20: true, 10: true}) {
		t.Errorf("Ancestors = %v", got)
	}
	if d, err := ParseDuration("2d"); err != nil || d != 2*86400 {
		t.Errorf("ParseDuration = %d %v", d, err)
	}
	if _, err := ParseDuration("soon"); err == nil {
		t.Error("ParseDuration(soon) parsed")
	}
	if Age(90000) != "1d" {
		t.Errorf("Age = %s", Age(90000))
	}

	dir := t.TempDir()
	if got := ScratchRoots(dir); len(got) != 0 {
		t.Errorf("no config: %q", got)
	}
	os.MkdirAll(filepath.Join(dir, "machine"), 0o755)
	os.WriteFile(filepath.Join(dir, "machine", "config.json"), []byte(`{"clean_scratch_roots":["/data/scratch",""]}`), 0o644)
	if got := ScratchRoots(dir); !reflect.DeepEqual(got, []string{"/data/scratch", ""}) {
		t.Errorf("ScratchRoots = %q", got)
	}
}
