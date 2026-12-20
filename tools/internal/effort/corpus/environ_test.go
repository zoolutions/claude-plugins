package corpus

import (
	"slices"
	"testing"
)

// A case's empty Env value unsets the variable, whatever the runner has.
func TestEnvironDropsWhatACaseUnsets(t *testing.T) {
	c := Case{Env: map[string]string{"GH_TOKEN": "", "TZ": "UTC"}}
	got := Environ([]string{"GH_TOKEN=x", "KEEP=1"}, []string{"TZ=UTC"}, Unset(c)...)
	if want := []string{"KEEP=1", "TZ=UTC"}; !slices.Equal(got, want) {
		t.Errorf("Environ = %q, want %q", got, want)
	}
}
