package worktrees

import (
	"regexp"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// state is a three-state field of the porcelain listing: absent, bare
// ("locked"), or with a reason ("locked <reason>").
type state struct {
	Set    bool
	Reason *string
}

// Tree is one record of `git worktree list --porcelain`. A nil pointer is
// a field the record lacks.
type Tree struct {
	Path     *string
	Head     *string
	Branch   *string
	Bare     bool
	Locked   state
	Prunable state
}

// parsePorcelain reads the listing: records end in a blank line, and with
// -z every line ends in NUL instead. Only the first space splits a field
// from its value, and a record without a path is dropped.
func parsePorcelain(text string) []Tree {
	sep := "\n"
	if strings.Contains(text, "\x00") {
		sep = "\x00"
	}
	var trees []Tree
	for _, block := range rubyish.SplitString(text, sep+sep) {
		var tree Tree
		for _, line := range rubyish.SplitString(block, sep) {
			key, value, found := strings.Cut(line, " ")
			var v *string
			if found {
				v = &value
			}
			switch key {
			case "worktree":
				tree.Path = v
			case "HEAD":
				tree.Head = v
			case "branch":
				branch := strings.TrimPrefix(deref(v), "refs/heads/")
				tree.Branch = &branch
			case "bare":
				tree.Bare = true
			case "locked":
				tree.Locked = state{true, v}
			case "prunable":
				tree.Prunable = state{true, v}
			}
		}
		if tree.Path != nil {
			trees = append(trees, tree)
		}
	}
	return trees
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// inside is whether path is dir or below it.
func inside(path, dir string) bool {
	if !strings.HasSuffix(dir, "/") {
		return path == dir || strings.HasPrefix(path, dir+"/")
	}
	return path == dir || strings.HasPrefix(path, dir)
}

// quote is Shellwords.escape on a UTF-8 string: a backslash before every
// character but [A-Za-z0-9_\-.,:+/@\n], a newline as '\n' in quotes, an
// empty string as ”.
func quote(text string) string {
	return escape(text, false)
}

// escape is Shellwords.escape; bytewise escapes each byte (a BINARY
// string) rather than each character.
func escape(text string, bytewise bool) string {
	if text == "" {
		return "''"
	}
	var sb strings.Builder
	write := func(s string) {
		c := s[0]
		switch {
		case c == '\n':
			sb.WriteString("'\n'")
		case len(s) == 1 && (c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
			strings.IndexByte("_-.,:+/@", c) >= 0):
			sb.WriteByte(c)
		default:
			sb.WriteByte('\\')
			sb.WriteString(s)
		}
	}
	if bytewise {
		for i := 0; i < len(text); i++ {
			write(text[i : i+1])
		}
		return sb.String()
	}
	for _, r := range text {
		write(string(r))
	}
	return sb.String()
}

var (
	github      = regexp.MustCompile(`\A(?:https?://(?:[^@/]+@)?github\.com/|git@github\.com:|ssh://git@github\.com/)`)
	trailingSep = regexp.MustCompile(`/+\z`)
	dotGit      = regexp.MustCompile(`\.git\z`)
	githubName  = regexp.MustCompile(`\A[^/:@ \t\r\n\f\v]+/[^/:@ \t\r\n\f\v]+\z`)
)

// normalizeOrigin is owner/repo for a GitHub remote in any of its forms;
// another host's URL lowercased and without ".git". nil for nothing.
func normalizeOrigin(url string) *string {
	text := rubyish.Downcase(rubyish.Strip(url))
	if text == "" {
		return nil
	}
	text = subFirst(github, text, "")
	text = subFirst(trailingSep, text, "")
	text = subFirst(dotGit, text, "")
	return &text
}

// subFirst is String#sub with a plain replacement.
func subFirst(re *regexp.Regexp, s, with string) string {
	loc := re.FindStringIndex(s)
	if loc == nil {
		return s
	}
	return s[:loc[0]] + with + s[loc[1]:]
}

func isGitHub(origin *string) bool {
	return origin != nil && githubName.MatchString(*origin)
}
