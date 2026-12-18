package corpus

import "testing"

// The stub script keys by `cksum`; Key must agree with it.
func TestKeyIsPOSIXCksum(t *testing.T) {
	for argv, want := range map[string]string{"gh pr": "1452639224"} {
		_ = argv
		if got := Key([]string{"gh", "pr"}); got != want {
			t.Errorf("Key = %s, want %s", got, want)
		}
	}
}
