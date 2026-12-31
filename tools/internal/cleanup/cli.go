package cleanup

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/machine"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

const usageText = `usage: machine-tools worktrees [--root DIR] [--older-than AGE] [--size] [--json]
       machine-tools worktrees --auto [--root DIR] [--older-than AGE] [--dry-run]
       machine-tools worktrees --remove TOKEN... [--root DIR] [--older-than AGE] [--dry-run]
`

const (
	warnPrefix = "machine: worktrees: "
	defaultAge = 86400
	minimumAge = 3600
)

type options struct {
	auto, remove, dryRun, json, size, help bool
	root                                   string
	olderThan                              int64
	tokens                                 []string
}

func parse(args []string) (*options, error) {
	o := &options{root: "~/Code", olderThan: defaultAge}
	var words []string
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		if !strings.HasPrefix(name, "-") {
			words = append(words, args[i])
			continue
		}
		flags := map[string]*bool{"--auto": &o.auto, "--remove": &o.remove, "--dry-run": &o.dryRun, "--json": &o.json,
			"--size": &o.size, "--help": &o.help, "-h": &o.help}
		if flag, ok := flags[name]; ok && !joined {
			*flag = true
			continue
		}
		if name != "--root" && name != "--older-than" {
			return nil, fmt.Errorf("unknown flag: %s", args[i])
		}
		if !joined {
			if i++; i == len(args) {
				return nil, fmt.Errorf("%s needs a value", name)
			}
			value = args[i]
		}
		if value == "" {
			return nil, fmt.Errorf("%s needs a value", name)
		}
		if name == "--root" {
			o.root = value
			continue
		}
		age, err := machine.ParseDuration(value)
		if err != nil {
			return nil, err
		}
		if age < minimumAge {
			return nil, errors.New("--older-than is at least 1h")
		}
		o.olderThan = age
	}
	switch {
	case o.help:
		return o, nil
	case o.auto && o.remove:
		return nil, errors.New("--auto and --remove exclude each other")
	case (o.auto || o.remove) && (o.size || o.json):
		return nil, errors.New("--size and --json are for the report")
	case o.dryRun && !o.auto && !o.remove:
		return nil, errors.New("--dry-run needs --auto or --remove")
	case o.remove && len(words) == 0:
		return nil, errors.New("--remove needs a token")
	case !o.remove && len(words) > 0:
		return nil, fmt.Errorf("unexpected argument: %s", words[0])
	}
	for _, word := range words {
		if !tokenPattern.MatchString(word) {
			return nil, fmt.Errorf("not a token: %s", word)
		}
		if !slices.Contains(o.tokens, word) {
			o.tokens = append(o.tokens, word)
		}
	}
	return o, nil
}

// Run is `machine-tools worktrees`, a cli.Tool: 0 ok, 1 when anything was
// refused, failed or could not be checked, 2 for a usage error.
func Run(system sys.System, args []string, _ io.Reader, stdout, stderr io.Writer) int {
	return newEnv(system, stdout, stderr).run(args)
}

func (e *env) run(args []string) (code int) {
	defer func() {
		// The shared scan ends a run by panicking where the script crashed.
		if p := recover(); p != nil {
			fmt.Fprintf(e.errw, "%s%v\n", warnPrefix, p)
			code = 1
		}
	}()
	opts, err := parse(args)
	if err != nil {
		fmt.Fprintf(e.errw, "%s%s\n%s", warnPrefix, err, usageText)
		return 2
	}
	if opts.help {
		io.WriteString(e.out, usageText)
		return 0
	}
	if opts.root, err = e.expand(opts.root); err != nil {
		fmt.Fprintf(e.errw, "%s%s\n", warnPrefix, err)
		return 1
	}
	// A root nothing can be read from is not one with no worktrees.
	if _, err := e.system.ReadDir(opts.root); err != nil {
		fmt.Fprintf(e.errw, "%scannot read --root %q\n", warnPrefix, opts.root)
		return 1
	}
	acting := opts.auto || opts.remove
	if acting {
		// git obeys these over -C: the checks would read another repository.
		for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE"} {
			if _, set := e.system.Getenv(key); set {
				fmt.Fprintf(e.errw, "%s%s is set; unset it\n", warnPrefix, key)
				return 1
			}
		}
	}
	// A dry run writes nothing, the lock file included.
	if acting && !opts.dryRun {
		release, err := e.lock()
		if err != nil {
			fmt.Fprintf(e.errw, "%s%s\n", warnPrefix, err)
			return 1
		}
		defer release()
	}
	found, c := e.collect(opts)
	ok := !found.unchecked
	notes := e.errw
	switch {
	case acting:
		ok = c.act(found.items) && ok
		ok = ok && len(c.g.timeouts()) == 0
	case opts.json:
		io.WriteString(e.out, formatJSON(found.items))
	default:
		io.WriteString(e.out, formatText(found.items))
		notes = e.out
	}
	for _, note := range found.notes {
		fmt.Fprintln(notes, note)
	}
	if !ok {
		return 1
	}
	return 0
}

// expand is --root made absolute, "~" from HOME.
func (e *env) expand(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home := e.getenv("HOME")
		if !filepath.IsAbs(home) {
			return "", errors.New("HOME is not set; give --root")
		}
		path = home + path[1:]
	}
	if !filepath.IsAbs(path) {
		cwd, err := e.system.Getwd()
		if err != nil {
			return "", err
		}
		path = cwd + "/" + path
	}
	return filepath.Clean(path), nil
}
