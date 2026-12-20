package corpus

import (
	"strings"
	"testing"
)

// The stub script keys by `cksum`; Key must agree with it.
func TestKeyIsPOSIXCksum(t *testing.T) {
	for argv, want := range map[string]string{"gh pr": "1452639224"} {
		if got := Key(strings.Fields(argv)); got != want {
			t.Errorf("Key(%s) = %s, want %s", argv, got, want)
		}
	}
}
