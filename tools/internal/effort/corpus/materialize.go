// Package corpus is the command-line corpus effort's parity job and its
// golden replay share: synthetic transcript trees, the git and gh answers a
// stub gives, and the arguments, run in a fresh root per case. Nothing in
// it comes from a real transcript, name or path. Only tests import it.
//
// A case's text may hold @ROOT@ (the case's root directory) and @SLUG@
// (Claude Code's directory name for @ROOT@/repo); Materialize fills them
// in, and Mask puts them back in what a run printed.
package corpus

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// File is one file of a case's tree, and its mtime (zero: Epoch).
type File struct {
	Text  string
	MTime time.Time
}

// Stub is one answer of the stub git or gh: the argv it answers (the
// program's name first), what it prints and its exit code.
type Stub struct {
	Argv []string
	Out  string
	Code int
}

// Case is one run: the tree under its root, the stubs, the environment
// and the arguments after `effort`.
type Case struct {
	Name  string
	Files map[string]File // relative to the root
	Dirs  []string        // directories to make, relative to the root
	Stubs []Stub
	Env   map[string]string // beside CLAUDE_PROJECTS_DIR, HOME, TZ=UTC, LANG; "" unsets one
	Args  []string
	Dir   string // the working directory, relative to the root; "" is repo
}

// Epoch is the mtime a file gets by default: the transcript stamps are in
// October 2026, and a trailer scan's floor is checked against it.
var Epoch = time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)

// Slug is Claude Code's directory name for a checkout path.
func Slug(path string) string {
	var sb strings.Builder
	for _, r := range path {
		if r < 0x80 && (r >= '0' && r <= '9' || r|0x20 >= 'a' && r|0x20 <= 'z') {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('-')
		}
	}
	return sb.String()
}

// Fill replaces the placeholders for root.
func Fill(root, text string) string {
	text = strings.ReplaceAll(text, "@SLUG@", Slug(root+"/repo"))
	return strings.ReplaceAll(text, "@ROOT@", root)
}

// Mask puts the placeholders back, and hides the run's own clock.
func Mask(root, text string) string {
	text = strings.ReplaceAll(text, Slug(root+"/repo"), "@SLUG@")
	text = strings.ReplaceAll(text, root, "@ROOT@")
	for _, prefix := range []string{`"measured_at":"`, `"measured_at": "`} {
		for from := 0; ; {
			i := strings.Index(text[from:], prefix)
			if i < 0 {
				break
			}
			start := from + i + len(prefix)
			end := strings.IndexByte(text[start:], '"')
			if end < 0 {
				break
			}
			text = text[:start] + "@NOW@" + text[start+end:]
			from = start
		}
	}
	return text
}

// StubScript is the stub git and gh: it logs its argv and stdin to
// $STUB_LOG, then answers from $STUB_DIR/<key>.out and <key>.code, where
// the key is the POSIX cksum of its name and arguments, one per line
// (Key); an argv it does not know exits 1.
const StubScript = `#!/bin/sh
name=$(basename "$0")
{
  printf '$ %s' "$name"
  for arg in "$@"; do printf ' [%s]' "$arg"; done
  printf '\n<<<'
  cat
  printf '>>>\n'
} >> "$STUB_LOG"
key=$(printf '%s\n' "$name" "$@" | cksum | cut -d ' ' -f 1)
[ -e "$STUB_DIR/$key.code" ] || exit 1
cat "$STUB_DIR/$key.out"
exit "$(cat "$STUB_DIR/$key.code")"
`

var cksumTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// Key is the stub's key for an argv (the program's name first): the POSIX
// cksum of the arguments, each followed by a newline.
func Key(argv []string) string {
	data := []byte(strings.Join(argv, "\n") + "\n")
	var crc uint32
	for _, b := range data {
		crc = crc<<8 ^ cksumTable[byte(crc>>24)^b]
	}
	for n := len(data); n > 0; n >>= 8 {
		crc = crc<<8 ^ cksumTable[byte(crc>>24)^byte(n)]
	}
	return strconv.FormatUint(uint64(^crc), 10)
}

// Materialize writes the case under root: its tree, the stubs in
// root/_bin and their answers in root/_stubs. It returns the environment
// a run adds and its working directory.
func Materialize(root string, c Case) (env []string, dir string, err error) {
	for _, d := range append([]string{"repo", "home", "_bin"}, c.Dirs...) {
		if err := os.MkdirAll(filepath.Join(root, Fill(root, d)), 0o755); err != nil {
			return nil, "", err
		}
	}
	names := make([]string, 0, len(c.Files))
	for name := range c.Files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		f := c.Files[name]
		path := filepath.Join(root, Fill(root, name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, "", err
		}
		if err := os.WriteFile(path, []byte(Fill(root, f.Text)), 0o644); err != nil {
			return nil, "", err
		}
		mtime := f.MTime
		if mtime.IsZero() {
			mtime = Epoch
		}
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			return nil, "", err
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "_stubs"), 0o755); err != nil {
		return nil, "", err
	}
	for _, s := range c.Stubs {
		args := make([]string, len(s.Argv))
		for j, a := range s.Argv {
			args[j] = Fill(root, a)
		}
		base := filepath.Join(root, "_stubs", Key(args))
		for ext, text := range map[string]string{".out": Fill(root, s.Out), ".code": strconv.Itoa(s.Code) + "\n"} {
			if err := os.WriteFile(base+ext, []byte(text), 0o644); err != nil {
				return nil, "", err
			}
		}
	}
	for _, name := range []string{"git", "gh"} {
		if err := os.WriteFile(filepath.Join(root, "_bin", name), []byte(StubScript), 0o755); err != nil {
			return nil, "", err
		}
	}
	vars := map[string]string{"CLAUDE_PROJECTS_DIR": filepath.Join(root, "projects"), "HOME": filepath.Join(root, "home"),
		"STUB_DIR": filepath.Join(root, "_stubs"), "STUB_LOG": filepath.Join(root, "stub.log"), "TZ": "UTC",
		"LANG": "en_US.UTF-8", "LC_ALL": "en_US.UTF-8", "CLAUDE_CONFIG_DIR": ""}
	for k, v := range c.Env {
		vars[k] = v
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if vars[k] != "" {
			env = append(env, k+"="+Fill(root, vars[k]))
		}
	}
	dir = c.Dir
	if dir == "" {
		dir = "repo"
	}
	return env, filepath.Join(root, Fill(root, dir)), nil
}

// Unset is the variables the case unsets (an empty Env value).
func Unset(c Case) []string {
	var out []string
	for k, v := range c.Env {
		if v == "" {
			out = append(out, k)
		}
	}
	return out
}

// Environ is base (the caller's environment) without the variables a run
// sets, unsets or must not inherit, then env.
func Environ(base, env []string, unset ...string) []string {
	drop := map[string]bool{"CLAUDE_CONFIG_DIR": true, "CLAUDE_PROJECTS_DIR": true, "POSIXLY_CORRECT": true,
		"RUBYOPT": true, "TZ": true, "LANG": true, "LC_ALL": true, "LC_CTYPE": true, "HOME": true}
	for _, k := range unset {
		drop[k] = true
	}
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		drop[k] = true
	}
	var out []string
	for _, kv := range base {
		if k, _, _ := strings.Cut(kv, "="); !drop[k] {
			out = append(out, kv)
		}
	}
	return append(out, env...)
}

// Args is the case's arguments for root.
func Args(root string, c Case) []string {
	out := make([]string, len(c.Args))
	for i, a := range c.Args {
		out[i] = Fill(root, a)
	}
	return out
}
