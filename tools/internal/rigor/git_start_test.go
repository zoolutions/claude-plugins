package rigor

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestStartErrorNamesTheErrno(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{exec.ErrNotFound, "No such file or directory - git"},
		{syscall.ENOENT, "No such file or directory - git"},
		{syscall.EACCES, "Permission denied - git"},
	}
	for _, c := range cases {
		if got := startError(c.err).Error(); got != c.want {
			t.Errorf("startError(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
