// Package rigor is skills/lfg/rigor.rb in Go: how hard a change is
// validated. It reads the repository's rigor file (named by the
// `- **Rigor:**` line of AGENTS.md → ## Workflow), classifies the change
// against it and prints one word: light, standard or critical. Every
// unknown state prints critical; the exit code is 0, 2 for a usage error.
//
// Signal patterns are Ruby regexps, translated by rubyre (a pattern it
// cannot reproduce exactly is a bad signal, so critical); globs are
// File.fnmatch (rubyish.FNMatch); the rigor file is read as Psych's
// safe_load reads it (psych.go).
package rigor

import (
	"fmt"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/rubyre"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// Tiers in rising order.
var Tiers = []string{"light", "standard", "critical"}

const (
	fallbackTier      = "critical"
	maxUntrackedBytes = 1_000_000
	shown             = 2
)

// ConfigError is a rigor file or Rigor line that cannot be used. syntax
// marks a YAML syntax error, whose text is yaml.v3's, not Psych's.
type ConfigError struct {
	Msg    string
	syntax bool
}

func (e *ConfigError) Error() string { return e.Msg }

// GitError is a git command that failed.
type GitError struct{ Msg string }

func (e *GitError) Error() string { return e.Msg }

// Reason is one thing that set a tier. File is nil where rigor.rb's is.
type Reason struct {
	Tier, Kind, Match string
	File              *string
}

// Result is the classification. Default and Config are nil in a fallback.
type Result struct {
	Tier     string
	Default  *string
	Config   *string
	Reasons  []Reason
	Warnings []string
}

// Options are classify's keywords. Config and Since are nil when not
// given; Files is nil without --files.
type Options struct {
	Root   string
	Base   string
	Files  []string
	Labels []string
	Config *string
	Since  *string
}

type change struct {
	path, oldPath  string // oldPath "" when not a rename
	added, removed []string
	unscanned      bool
}

type guard struct {
	paths    []string
	agents   string
	fallback string // "" when the base's configuration was read
	moved    bool
}

type signalRule struct {
	source string
	re     *rubyre.Regexp
	scope  []string
}

type section struct {
	paths, labels []string
	signals       []signalRule
}

type rules struct {
	def   string
	tiers map[string]section
}

// panicHook runs inside Classify; tests set it to prove a panic falls back.
var panicHook func()

// Classify is FlowRigor.classify: any error, a panic included, is a
// fallback to critical.
func Classify(system sys.System, o Options) (res Result) {
	warnings := []string{}
	defer func() {
		if r := recover(); r != nil {
			res = fallback(fmt.Sprint(r), warnings)
		}
	}()
	if panicHook != nil {
		panicHook()
	}
	res, err := classify(system, o, &warnings)
	if err != nil {
		return fallback(err.Error(), warnings)
	}
	return res
}

func classify(system sys.System, o Options, warnings *[]string) (Result, error) {
	var (
		configPath string
		rs         rules
		changes    []change
		g          *guard
		err        error
	)
	if o.Files != nil {
		if configPath, rs, err = workingTreeConfig(system, o.Root, o.Config); err != nil {
			return Result{}, err
		}
		*warnings = append(*warnings, "signals not checked: planned files have no diff yet")
		for _, path := range o.Files {
			changes = append(changes, change{path: path})
		}
	} else {
		out, err := git(system, o.Root, "rev-parse", "--show-toplevel")
		if err != nil {
			return Result{}, err
		}
		top := rubyish.Strip(out)
		var ref string
		if o.Since != nil {
			ref, err = resolveCommit(system, top, *o.Since)
		} else {
			out, err = git(system, top, "merge-base", o.Base, "HEAD")
			ref = rubyish.Strip(out)
		}
		if err != nil {
			return Result{}, err
		}
		if o.Config != nil {
			configPath, rs, err = workingTreeConfig(system, o.Root, o.Config)
		} else {
			after := ""
			if o.Since != nil {
				after = "HEAD"
			}
			configPath, rs, g, err = configAt(system, o.Root, top, ref, warnings, after)
		}
		if err != nil {
			return Result{}, err
		}
		if o.Since != nil {
			changes, err = collectCommits(system, top, ref)
		} else {
			changes, err = collectChanges(system, top, ref)
		}
		if err != nil {
			return Result{}, err
		}
	}
	def := rs.def
	if o.Since != nil && len(changes) == 0 {
		reason := Reason{Tier: "light", Kind: "none", Match: "no commits of this PR since " + *o.Since}
		return Result{Tier: "light", Default: &def, Config: &configPath, Reasons: []Reason{reason}, Warnings: *warnings}, nil
	}
	labels := o.Labels
	if o.Since != nil {
		labels = nil
	}
	reasons, err := reasonsFor(rs, changes, labels)
	if err != nil {
		return Result{}, err
	}
	reasons = append(reasons, configReasons(g, changes)...)
	tier := 0
	for _, r := range reasons {
		tier = max(tier, tierIndex(r.Tier))
	}
	return Result{Tier: Tiers[tier], Default: &def, Config: &configPath, Reasons: reasons, Warnings: *warnings}, nil
}

func tierIndex(tier string) int {
	for i, t := range Tiers {
		if t == tier {
			return i
		}
	}
	return -1
}

func fallback(message string, warnings []string) Result {
	return Result{
		Tier:     fallbackTier,
		Reasons:  []Reason{{Tier: fallbackTier, Kind: "fallback", Match: message}},
		Warnings: append(append([]string{}, warnings...), message+" → "+fallbackTier),
	}
}

// Summary is FlowRigor.summary: the tier and what set it.
func Summary(r Result) string {
	var winning []Reason
	for _, reason := range r.Reasons {
		if reason.Tier == r.Tier {
			winning = append(winning, reason)
		}
	}
	var parts []string
	for i, reason := range winning {
		if i == shown {
			parts = append(parts, fmt.Sprintf("+%d more", len(winning)-shown))
			break
		}
		parts = append(parts, describe(reason))
	}
	return "Rigor: " + r.Tier + " — " + strings.Join(parts, ", ")
}

func describe(r Reason) string {
	file := ""
	if r.File != nil {
		file = *r.File
	}
	switch r.Kind {
	case "fallback":
		return "fallback: " + r.Match
	case "label":
		return "label " + r.Match
	case "default":
		if r.File != nil {
			return "default (" + file + ")"
		}
		return "default (" + r.Match + ")"
	}
	return r.Kind + " " + r.Match + " (" + file + ")"
}

// JSON is FlowRigor.to_json.
func JSON(r Result) (string, error) {
	reasons := make([]any, len(r.Reasons))
	for i, reason := range r.Reasons {
		var file any
		if reason.File != nil {
			file = *reason.File
		}
		reasons[i] = object("tier", reason.Tier, "kind", reason.Kind, "match", reason.Match, "file", file)
	}
	warnings := make([]any, len(r.Warnings))
	for i, w := range r.Warnings {
		warnings[i] = w
	}
	return rubyish.PrettyJSON(object("tier", r.Tier, "default", optional(r.Default), "config", optional(r.Config),
		"reasons", reasons, "warnings", warnings))
}

// object is a Hash of the given keys and values, in order.
func object(kv ...any) *rubyish.Hash {
	h := rubyish.NewHash()
	for i := 0; i < len(kv); i += 2 {
		h.Set(kv[i].(string), kv[i+1])
	}
	return h
}

func optional(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
