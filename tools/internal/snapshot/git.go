package snapshot

import (
	"io/fs"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// tree is the working tree as a tree object, built in a copy of the index
// so the stat cache is reused and the real index is left alone.
func tree(system sys.System, top string) (string, error) {
	dir, err := system.MkdirTemp("", "flow-snapshot")
	if err != nil {
		return "", &crash{err.Error()}
	}
	defer system.RemoveAll(dir)
	index := rubyish.Join(dir, "index")
	out, err := git(system, top, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", err
	}
	real := strip(out)
	if info, err := system.Stat(real); err == nil && info.Mode().IsRegular() {
		data, err := system.ReadFile(real)
		if err == nil {
			err = system.WriteFile(index, data, fs.FileMode(0o644))
		}
		if err != nil {
			return "", &crash{err.Error()}
		}
	}
	env := []string{"GIT_INDEX_FILE=" + index}
	if _, err := gitEnv(system, top, env, "add", "-A"); err != nil {
		return "", err
	}
	out, err = gitEnv(system, top, env, "write-tree")
	return strip(out), err
}

// refFor is the snapshot ref of branch, the current branch when nil.
func refFor(system sys.System, top string, branch *string) (string, error) {
	var name string
	if branch != nil {
		name = *branch
	} else {
		out, err := git(system, top, "branch", "--show-current")
		if err != nil {
			return "", err
		}
		name = strip(out)
	}
	if name == "" {
		return "", &Error{"no branch (detached HEAD)"}
	}
	ref := refPrefix + name
	if _, err := git(system, top, "check-ref-format", ref); err != nil {
		return "", err
	}
	return ref, nil
}

func toplevel(system sys.System, root string) (string, error) {
	out, err := git(system, root, "rev-parse", "--show-toplevel")
	return strip(out), err
}

func ancestor(system sys.System, top, older, newer string) (bool, error) {
	res := system.Run(sys.RunOpts{Argv: []string{"git", "-C", top, "merge-base", "--is-ancestor", older, newer}})
	if res.StartErr != nil {
		return false, startError(res.StartErr)
	}
	return res.OK(), nil
}

func git(system sys.System, dir string, args ...string) (string, error) {
	return gitEnv(system, dir, nil, args...)
}

// gitEnv runs git with unquoted paths and env added to the environment; its
// output is read as UTF-8 with invalid bytes replaced. A failure is an
// Error naming the command's first two arguments and git's message.
func gitEnv(system sys.System, dir string, env []string, args ...string) (string, error) {
	argv := append([]string{"git", "-C", dir, "-c", "core.quotePath=false"}, args...)
	res := system.Run(sys.RunOpts{Argv: argv, Env: env})
	if res.StartErr != nil {
		return "", startError(res.StartErr)
	}
	if !res.OK() {
		if broken, enc := brokenIn(system, res.Stderr); broken {
			// Ruby's String#strip raises on a string broken in its encoding.
			return "", &crash{"invalid byte sequence in " + enc}
		}
		first := args
		if len(first) > 2 {
			first = first[:2]
		}
		return "", &Error{"git " + strings.Join(first, " ") + ": " + strip(string(res.Stderr))}
	}
	return rubyish.Scrub(res.Stdout), nil
}

// try is the command's stripped output, ok false when it failed.
func try(system sys.System, dir string, args ...string) (string, bool, error) {
	res := system.Run(sys.RunOpts{Argv: append([]string{"git", "-C", dir}, args...)})
	if res.StartErr != nil {
		return "", false, startError(res.StartErr)
	}
	if !res.OK() {
		return "", false, nil
	}
	return strip(string(res.Stdout)), true, nil
}

// startError is the exception Open3 raises when git cannot start.
func startError(err error) error {
	return &crash{"git: " + err.Error()}
}

// brokenIn is whether git's message is not valid in Ruby's external
// encoding: UTF-8 under a UTF-8 locale, else US-ASCII, where any byte past
// ASCII is invalid.
func brokenIn(system sys.System, b []byte) (bool, string) {
	if !highBytes(string(b)) {
		return false, ""
	}
	if utf8Locale(system) {
		return rubyish.Scrub(b) != string(b), "UTF-8"
	}
	return true, "US-ASCII"
}

func highBytes(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// utf8Locale is whether Ruby's locale encoding, that of ARGV and of git's
// messages, is UTF-8.
func utf8Locale(system sys.System) bool {
	exists := func(path string) bool { _, err := system.Stat(path); return err == nil }
	return rubyish.UTF8Locale(rubyish.Libc{Getenv: system.Getenv, Platform: system.Platform(), Exists: exists, ReadFile: system.ReadFile})
}

func nameList(raw string) []string {
	var out []string
	for _, name := range strings.Split(raw, "\x00") {
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}

// nameStatus pairs `--name-status -z` fields two by two; an odd last field
// is a status with no path (nil in Ruby, printed as nothing).
func nameStatus(raw string) []Change {
	fields := rubyish.SplitString(raw, "\x00")
	changes := []Change{}
	for i := 0; i < len(fields); i += 2 {
		c := Change{Status: fields[i]}
		if i+1 < len(fields) {
			c.Path = fields[i+1]
		}
		changes = append(changes, c)
	}
	return changes
}

func splitLines(s string) []string { return rubyish.SplitString(s, "\n") }

func strip(s string) string { return rubyish.Strip(s) }
