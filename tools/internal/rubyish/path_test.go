package rubyish

import "testing"

// Expected values are Ruby 3.4's.
func TestCleanpath(t *testing.T) {
	for in, want := range map[string]string{
		"a/../../b": "../b", "a//b/": "a/b", "./a/./b": "a/b", "": ".", ".": ".", "a/..": ".",
		"/..": "/", "/a/../..": "/", "//a": "/a", "../a/..": "..", "a/b/../c": "a/c", ".github/x.yml": ".github/x.yml",
	} {
		if got, err := Cleanpath(in); got != want || err != nil {
			t.Errorf("Cleanpath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := Cleanpath("a\x00b"); err == nil || err.Error() != "pathname contains null byte" {
		t.Errorf("NUL: %v", err)
	}
}

func TestExpandPath(t *testing.T) {
	env := func(home string, set bool) func(string) (string, bool) {
		return func(string) (string, bool) { return home, set }
	}
	for _, tc := range []struct{ path, dir, want string }{
		{"//a", "", "//a"}, {"a", "//r", "//r/a"}, {"///a//b//", "", "///a/b"}, {"~//a", "", "/home/me/a"},
		{"a/..", "/", "/"}, {".", "/r/", "/r"}, {"", "/r", "/r"}, {"~", "", "/home/me"}, {"a", "r", "/cwd/r/a"},
		{"/a/b/...", "", "/a/b/..."}, {".../a", "/r", "/r/.../a"}, {"~/a/../..", "", "/home"}, {"/..", "", "/"},
		{"//..", "", "//"}, {"x", "~/y", "/home/me/y/x"}, {"a/./b/", "/r/./s/..", "/r/a/b"},
	} {
		if got, err := ExpandPath(tc.path, tc.dir, "/cwd", env("/home/me", true)); got != tc.want || err != nil {
			t.Errorf("ExpandPath(%q, %q) = %q, %v; want %q", tc.path, tc.dir, got, err, tc.want)
		}
	}
	for _, tc := range []struct {
		path, home string
		set        bool
		want       string
	}{
		{"~", "rel", true, "non-absolute home"},
		{"~/a", "", true, "non-absolute home"},
		{"~nobody-flow-test/a", "/h", true, "user nobody-flow-test doesn't exist"},
		{"a\x00b", "/h", true, "path name contains null byte"},
	} {
		if _, err := ExpandPath(tc.path, "", "/cwd", env(tc.home, tc.set)); err == nil || err.Error() != tc.want {
			t.Errorf("ExpandPath(%q) with HOME %q: %v, want %q", tc.path, tc.home, err, tc.want)
		}
	}
}

func TestJoinChompLines(t *testing.T) {
	if Join("a/", "b") != "a/b" || Join("a//", "b") != "a//b" || Join("", "b") != "/b" || Join("a", "b") != "a/b" {
		t.Error("Join")
	}
	for in, want := range map[string]string{"a\r\n": "a", "a\r": "a", "a\n\r": "a\n", "a": "a", "\n": ""} {
		if Chomp(in) != want {
			t.Errorf("Chomp(%q) = %q", in, Chomp(in))
		}
	}
	if got := Lines("a\nb"); len(got) != 2 || got[0] != "a\n" || got[1] != "b" {
		t.Errorf("Lines %q", got)
	}
	if Lines("") != nil || len(Lines("a\n")) != 1 {
		t.Error("Lines edge")
	}
}

// TestJoin: File.join on two parts, Ruby 3.4's answers.
func TestJoin(t *testing.T) {
	for _, c := range [][3]string{
		{"a", "b", "a/b"},
		{"a/", "b", "a/b"},
		{"a", "/b", "a/b"},
		{"a/", "/b", "a/b"},
		{"a//", "b", "a//b"},
		{"a", "//b", "a//b"},
		{"a//", "//b", "a//b"},
		{"a/", "//b", "a//b"},
		{"", "b", "/b"},
		{"", "/b", "/b"},
		{"/", "/b", "/b"},
		{"/", "b", "/b"},
		{"a", "", "a/"},
		{"a/", "", "a/"},
		{"", "", "/"},
	} {
		if got := Join(c[0], c[1]); got != c[2] {
			t.Errorf("Join(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
