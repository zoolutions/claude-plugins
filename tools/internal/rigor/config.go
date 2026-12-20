package rigor

import (
	"errors"
	"io/fs"
	"math/big"
	"regexp"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/rubyre"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// rigorLineRe is RIGOR_LINE; \s is Ruby's ASCII \s, \v included.
var (
	rigorLineRe = regexp.MustCompile("^[ \t\n\v\f\r]*[-*][ \t\n\v\f\r]+\\*\\*Rigor:\\*\\*[ \t\n\v\f\r]*`?([^`\t\n\v\f\r ]+)`?")
	rigorEditRe = regexp.MustCompile(`\*\*Rigor:\*\*`)
)

func configPathFromAgents(system sys.System, root string) (string, bool, error) {
	agents := rubyish.Join(root, "AGENTS.md")
	if !isFile(system, agents) {
		return "", false, nil
	}
	data, err := system.ReadFile(agents)
	if err != nil {
		return "", false, err
	}
	line, ok := rigorLine(rubyish.Scrub(data))
	return line, ok, nil
}

// isFile is File.file?: a regular file, symlinks followed.
func isFile(system sys.System, path string) bool {
	info, err := system.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func rigorLine(text string) (string, bool) {
	inWorkflow := false
	for _, line := range rubyish.Lines(text) {
		if strings.HasPrefix(line, "## ") {
			inWorkflow = isWorkflow(rubyish.Strip(line))
			continue
		}
		if !inWorkflow {
			continue
		}
		if m := rigorLineRe.FindStringSubmatch(line); m != nil {
			return m[1], true
		}
	}
	return "", false
}

// isWorkflow is casecmp?("## Workflow"), Unicode case folding: K (U+212A)
// folds to k, and ﬂ to fl, the one ligature "workflow" holds.
func isWorkflow(s string) bool {
	return strings.EqualFold(strings.ReplaceAll(s, "ﬂ", "fl"), "## workflow")
}

func workingTreeConfig(system sys.System, root string, config *string) (string, rules, error) {
	var path string
	if config != nil {
		path = *config
	} else {
		line, ok, err := configPathFromAgents(system, root)
		if err != nil {
			return "", rules{}, err
		}
		if !ok {
			return "", rules{}, &ConfigError{Msg: "no Rigor line in AGENTS.md → ## Workflow"}
		}
		path = line
	}
	// File.expand_path reads the working directory only for a path that is
	// relative all the way up.
	cwd := ""
	if relative := func(p string) bool { return !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "~") }; relative(path) && (root == "" || relative(root)) {
		var err error
		if cwd, err = system.Getwd(); err != nil {
			return "", rules{}, err
		}
	}
	full, err := rubyish.ExpandPath(path, root, cwd, system.Getenv)
	if err != nil {
		return "", rules{}, err
	}
	rs, err := loadConfig(system, full)
	return path, rs, err
}

// configAt reads the configuration at ref; see rigor.rb's config_at.
func configAt(system sys.System, root, top, ref string, warnings *[]string, after string) (string, rules, *guard, error) {
	out, err := git(system, root, "rev-parse", "--show-prefix")
	if err != nil {
		return "", rules{}, nil, err
	}
	prefix := rubyish.Strip(out)
	agents, err := repoPath(prefix, "AGENTS.md")
	if err != nil {
		return "", rules{}, nil, err
	}
	short := ref
	if len(short) > 12 {
		short = short[:12]
	}
	text, found, err := blob(system, top, ref, agents)
	if err != nil {
		return "", rules{}, nil, err
	}
	line, ok := "", false
	if found {
		line, ok = rigorLine(text)
	}
	if ok {
		rel, err := repoPath(prefix, line)
		if err != nil {
			return "", rules{}, nil, err
		}
		text, found, err := blob(system, top, ref, rel)
		if err != nil {
			return "", rules{}, nil, err
		}
		if found {
			afterLine, afterOK, err := lineAfter(system, root, top, agents, after)
			if err != nil {
				return "", rules{}, nil, err
			}
			moved := !afterOK
			if afterOK {
				a, err := rubyish.Cleanpath(afterLine)
				if err != nil {
					return "", rules{}, nil, err
				}
				b, err := rubyish.Cleanpath(line)
				if err != nil {
					return "", rules{}, nil, err
				}
				moved = a != b
			}
			rs, err := parseConfig(text, line+" at "+short)
			if err != nil {
				return "", rules{}, nil, err
			}
			return line, rs, &guard{paths: []string{rel}, agents: agents, moved: moved}, nil
		}
		*warnings = append(*warnings, line+" is missing at "+short+": reading the working tree's configuration → "+fallbackTier)
	} else {
		*warnings = append(*warnings, "no Rigor line in AGENTS.md at "+short+": reading the working tree's configuration → "+fallbackTier)
	}
	path, rs, err := workingTreeConfig(system, root, nil)
	if err != nil {
		return "", rules{}, nil, err
	}
	fb, err := repoPath(prefix, path)
	if err != nil {
		return "", rules{}, nil, err
	}
	return path, rs, &guard{paths: []string{fb}, agents: agents, fallback: fb}, nil
}

func lineAfter(system sys.System, root, top, agents, after string) (string, bool, error) {
	if after == "" {
		return configPathFromAgents(system, root)
	}
	text, found, err := blob(system, top, after, agents)
	if err != nil || !found {
		return "", false, err
	}
	line, ok := rigorLine(text)
	return line, ok, nil
}

// repoPath is a Rigor path as git names it, toplevel-relative.
func repoPath(prefix, path string) (string, error) {
	outside := &ConfigError{Msg: path + ": outside the repository"}
	if strings.HasPrefix(path, "/") {
		return "", outside
	}
	joined, err := rubyish.Cleanpath(prefix + path)
	if err != nil {
		return "", err
	}
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return "", outside
	}
	return joined, nil
}

// blob is the text of path at ref; found is false when there is no file.
func blob(system sys.System, top, ref, path string) (string, bool, error) {
	spec := ref + ":" + path
	if res := system.Run(sys.RunOpts{Argv: []string{"git", "-C", top, "cat-file", "-e", spec}}); !res.OK() {
		return "", false, nil
	}
	kind, err := git(system, top, "cat-file", "-t", spec)
	if err != nil || rubyish.Strip(kind) != "blob" {
		return "", false, err
	}
	text, err := git(system, top, "cat-file", "blob", spec)
	return text, err == nil, err
}

func loadConfig(system sys.System, path string) (rules, error) {
	if !isFile(system, path) {
		return rules{}, &ConfigError{Msg: path + ": no such file"}
	}
	data, err := system.ReadFile(path)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			msg := pe.Err.Error() // Errno's message: strerror, capitalised
			return rules{}, errors.New(strings.ToUpper(msg[:1]) + msg[1:] + " @ rb_sysopen - " + path)
		}
		return rules{}, err
	}
	return parseConfig(string(data), path)
}

func parseConfig(text, path string) (rules, error) {
	rs, err := parseData(text, path)
	var pe *psychError
	if errors.As(err, &pe) {
		return rules{}, &ConfigError{Msg: path + ": " + pe.msg, syntax: pe.syntax}
	}
	return rs, err
}

func parseData(text, path string) (rules, error) {
	raw, err := safeLoad(text)
	if err != nil {
		return rules{}, err
	}
	data, ok := raw.(*hash)
	if !ok {
		return rules{}, &ConfigError{Msg: path + ": not a mapping"}
	}
	version, _ := data.get("version")
	if !isOne(version) {
		return rules{}, &ConfigError{Msg: path + ": version " + inspect(version) + ", want 1"}
	}
	def, _ := data.get("default")
	defName, isString := def.(string)
	if !isString || tierIndex(defName) < 0 {
		return rules{}, &ConfigError{Msg: path + ": default " + inspect(def) + " is not one of " + strings.Join(Tiers, ", ")}
	}
	if unknown := unknownKeys(data, append([]string{"version", "default"}, Tiers...)); len(unknown) > 0 {
		return rules{}, &ConfigError{Msg: path + ": unknown keys " + join(unknown)}
	}
	rs := rules{def: defName, tiers: map[string]section{}}
	for _, tier := range Tiers {
		v, _ := data.get(tier)
		sec, err := parseSection(v, tier, path)
		if err != nil {
			return rules{}, err
		}
		rs.tiers[tier] = sec
	}
	return rs, nil
}

// isOne is `== 1`: Integer 1 or Float 1.0.
func isOne(v value) bool {
	switch v := v.(type) {
	case *big.Int:
		return v.IsInt64() && v.Int64() == 1
	case float64:
		return v == 1
	}
	return false
}

func unknownKeys(h *hash, known []string) []value {
	var unknown []value
	for _, k := range h.keys {
		s, ok := k.(string)
		if !ok || !contains(known, s) {
			unknown = append(unknown, k)
		}
	}
	return unknown
}

func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

func parseSection(raw value, tier, path string) (section, error) {
	if raw == nil || raw == false {
		raw = newHash()
	}
	h, ok := raw.(*hash)
	if !ok {
		return section{}, &ConfigError{Msg: path + ": " + tier + " is not a mapping"}
	}
	if unknown := unknownKeys(h, []string{"paths", "signals", "labels"}); len(unknown) > 0 {
		return section{}, &ConfigError{Msg: path + ": " + tier + " has unknown keys " + join(unknown)}
	}
	paths, _ := h.get("paths")
	labels, _ := h.get("labels")
	var sec section
	var err error
	if sec.paths, err = stringList(paths, tier+".paths", path); err != nil {
		return section{}, err
	}
	if sec.labels, err = stringList(labels, tier+".labels", path); err != nil {
		return section{}, err
	}
	signals, _ := h.get("signals")
	for _, entry := range rubyArray(signals) {
		rule, err := parseSignal(entry, tier, path)
		if err != nil {
			return section{}, err
		}
		sec.signals = append(sec.signals, rule)
	}
	return sec, nil
}

// rubyArray is Kernel#Array: nil is [], a Hash its pairs.
func rubyArray(v value) []value {
	switch v := v.(type) {
	case nil:
		return nil
	case []any:
		return v
	case *hash:
		pairs := make([]value, len(v.keys))
		for i, k := range v.keys {
			pairs[i] = []any{k, v.vals[i]}
		}
		return pairs
	}
	return []value{v}
}

func stringList(raw value, name, path string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	bad := &ConfigError{Msg: path + ": " + name + " must be a list of non-empty strings"}
	list, ok := raw.([]any)
	if !ok {
		return nil, bad
	}
	out := make([]string, len(list))
	for i, item := range list {
		s, ok := item.(string)
		if !ok || s == "" {
			return nil, bad
		}
		out[i] = s
	}
	return out, nil
}

func parseSignal(entry value, tier, path string) (signalRule, error) {
	var pattern value
	var scope []string
	switch e := entry.(type) {
	case string:
		pattern = e
	case *hash:
		if unknown := unknownKeys(e, []string{"pattern", "paths"}); len(unknown) > 0 {
			return signalRule{}, &ConfigError{Msg: path + ": " + tier + ".signals entry has unknown keys " + join(unknown)}
		}
		pattern, _ = e.get("pattern")
		paths, _ := e.get("paths")
		var err error
		if scope, err = stringList(paths, tier+".signals paths", path); err != nil {
			return signalRule{}, err
		}
	}
	source, ok := pattern.(string)
	if !ok || source == "" {
		return signalRule{}, &ConfigError{Msg: path + ": " + tier + ".signals entries are a regexp string or {pattern:, paths:}"}
	}
	re, err := rubyre.Compile(source)
	if err != nil {
		return signalRule{}, &ConfigError{Msg: path + ": bad signal " + inspect(source) + ": " + err.Error()}
	}
	return signalRule{source: source, re: re, scope: scope}, nil
}
