package rubyre

import (
	"os"
	"strings"
	"testing"
)

// TestReadmeListsEveryRejectedConstruct keeps plugins/flow/README.md's
// table in step with Unsupported.
func TestReadmeListsEveryRejectedConstruct(t *testing.T) {
	readme, err := os.ReadFile("../../../plugins/flow/README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range Unsupported {
		if !strings.Contains(string(readme), "| "+strings.ReplaceAll(u.Construct, "|", `\|`)+" |") {
			t.Errorf("README.md lacks a row for %q", u.Construct)
		}
	}
}
