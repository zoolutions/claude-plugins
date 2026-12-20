package effort

import "testing"

// On Windows a relative --session joins the cwd's volume as filepath does.
func TestExpandPathKeepsTheVolume(t *testing.T) {
	e := newEnv(placed{dir: `C:\work\sub`})
	for in, want := range map[string]string{`../s.jsonl`: `C:\work\s.jsonl`, `s.jsonl`: `C:\work\sub\s.jsonl`, `.`: `C:\work\sub`} {
		if got, err := e.expandPath(in); err != nil || got != want {
			t.Errorf("expand_path(%q) = %q %v, want %q", in, got, err, want)
		}
	}
}
