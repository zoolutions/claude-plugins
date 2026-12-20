package rubyish

import (
	"errors"
	"os/user"
	"strings"
)

// Cleanpath is Pathname#cleanpath: "." and empty names dropped, ".."
// cancelling the name before it, nothing past the root of an absolute
// path, "." for nothing left. A NUL is Pathname.new's ArgumentError.
func Cleanpath(path string) (string, error) {
	if strings.Contains(path, "\x00") {
		return "", errors.New("pathname contains null byte")
	}
	abs := strings.HasPrefix(path, "/")
	var names []string
	for _, name := range strings.Split(path, "/") {
		switch {
		case name == "" || name == ".":
		case name == ".." && len(names) > 0 && names[len(names)-1] != "..":
			names = names[:len(names)-1]
		case name == ".." && abs:
		default:
			names = append(names, name)
		}
	}
	joined := strings.Join(names, "/")
	switch {
	case abs:
		return "/" + joined, nil
	case joined == "":
		return ".", nil
	}
	return joined, nil
}

// Join is File.join for two parts: a name that starts with "/" replaces the
// slashes dir ends with; otherwise one "/" between them unless dir already
// ends with one.
func Join(dir, name string) string {
	switch {
	case strings.HasPrefix(name, "/"):
		return strings.TrimRight(dir, "/") + name
	case strings.HasSuffix(dir, "/"):
		return dir + name
	}
	return dir + "/" + name
}

// ExpandPath is File.expand_path(path, dir) on a POSIX system: "~" and
// "~user" expanded, a relative path taken from dir (itself expanded, from
// cwd), "." and ".." resolved by name, repeated and trailing slashes
// dropped; the slashes an absolute path starts with stay as written.
func ExpandPath(path, dir, cwd string, getenv func(string) (string, bool)) (string, error) {
	if strings.Contains(path, "\x00") || strings.Contains(dir, "\x00") {
		return "", errors.New("path name contains null byte")
	}
	switch {
	case strings.HasPrefix(path, "~"):
		name, rest, _ := strings.Cut(path[1:], "/")
		home, err := homeDir(name, getenv)
		if err != nil {
			return "", err
		}
		path = home + "/" + rest
	case !strings.HasPrefix(path, "/"):
		base := cwd
		if dir != "" {
			var err error
			if base, err = ExpandPath(dir, "", cwd, getenv); err != nil {
				return "", err
			}
		}
		path = Join(base, path)
	}
	lead := len(path) - len(strings.TrimLeft(path, "/"))
	var names []string
	for _, name := range strings.Split(path[lead:], "/") {
		switch name {
		case "", ".":
		case "..":
			if len(names) > 0 {
				names = names[:len(names)-1]
			}
		default:
			names = append(names, name)
		}
	}
	return path[:lead] + strings.Join(names, "/"), nil
}

func homeDir(name string, getenv func(string) (string, bool)) (string, error) {
	if name != "" {
		u, err := user.Lookup(name)
		if err != nil {
			return "", errors.New("user " + name + " doesn't exist")
		}
		return u.HomeDir, nil
	}
	home, ok := getenv("HOME")
	if !ok {
		u, err := user.Current()
		if err != nil {
			return "", errors.New("couldn't find login name -- expanding '~'")
		}
		home = u.HomeDir
	}
	if !strings.HasPrefix(home, "/") {
		return "", errors.New("non-absolute home")
	}
	return home, nil
}

// Chomp is String#chomp: one trailing "\r\n", "\n" or "\r" removed.
func Chomp(s string) string {
	switch {
	case strings.HasSuffix(s, "\r\n"):
		return s[:len(s)-2]
	case strings.HasSuffix(s, "\n"), strings.HasSuffix(s, "\r"):
		return s[:len(s)-1]
	}
	return s
}

// Lines is String#each_line: the lines, each with its "\n".
func Lines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
