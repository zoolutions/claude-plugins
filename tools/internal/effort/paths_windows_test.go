package effort

import "testing"

// On Windows a --session path keeps its volume: a relative one joins the
// cwd's, an absolute one stands alone, as filepath reads them.
func TestExpandPathKeepsTheVolume(t *testing.T) {
	e := newEnv(placed{dir: `C:\work\sub`})
	for in, want := range map[string]string{`../s.jsonl`: `C:\work\s.jsonl`, `s.jsonl`: `C:\work\sub\s.jsonl`, `.`: `C:\work\sub`,
		`C:\other\s.jsonl`: `C:\other\s.jsonl`, `D:/x/../s.jsonl`: `D:\s.jsonl`} {
		if got, err := e.expandPath(in); err != nil || got != want {
			t.Errorf("expand_path(%q) = %q %v, want %q", in, got, err, want)
		}
	}
}
