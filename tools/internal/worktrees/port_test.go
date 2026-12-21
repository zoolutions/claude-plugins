package worktrees

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every case of test/worktrees_test.rb has a subtest of the same name here,
// while the Ruby test exists.
func TestEveryRubyCaseIsPorted(t *testing.T) {
	ruby, err := os.ReadFile("../../../test/worktrees_test.rb")
	if err != nil {
		t.Skip("test/worktrees_test.rb is gone")
	}
	var ours strings.Builder
	files, _ := filepath.Glob("*_test.go")
	for _, f := range files {
		b, _ := os.ReadFile(f)
		ours.Write(b)
	}
	names := regexp.MustCompile(`(?m)^\s*def test_(\w+)`).FindAllStringSubmatch(string(ruby), -1)
	if len(names) < 100 {
		t.Fatalf("found only %d Ruby cases", len(names))
	}
	for _, m := range names {
		if !strings.Contains(ours.String(), `t.Run("`+m[1]+`"`) {
			t.Errorf("no Go subtest for test_%s", m[1])
		}
	}
}
