package rigor

import (
	"strconv"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

func globMatch(pattern, path string) (bool, error) {
	glob := pattern
	switch {
	case pattern == "**":
		glob = "**/*"
	case strings.HasSuffix(pattern, "/"):
		glob = pattern + "**/*"
	case strings.HasSuffix(pattern, "/**"):
		glob = pattern[:len(pattern)-2] + "**/*"
	}
	return rubyish.FNMatch(glob, path)
}

func ptr(s string) *string { return &s }

func reasonsFor(rs rules, changes []change, labels []string) ([]Reason, error) {
	var reasons []Reason
	for _, c := range changes {
		r, err := pathReason(rs, c)
		if err != nil {
			return nil, err
		}
		reasons = append(reasons, r)
		if c.unscanned {
			reasons = append(reasons, Reason{Tier: fallbackTier, Kind: "unscanned", Match: "over " + strconv.Itoa(maxUntrackedBytes) + " bytes, signals not searched", File: ptr(c.path)})
		}
		for _, tier := range Tiers {
			for _, sig := range rs.tiers[tier].signals {
				inScope := len(sig.scope) == 0
				for _, glob := range sig.scope {
					if inScope {
						break
					}
					ok, err := globMatch(glob, c.path)
					if err != nil {
						return nil, err
					}
					inScope = ok
				}
				if !inScope {
					continue
				}
				for _, line := range c.added {
					ok, err := sig.re.MatchString(line)
					if err != nil {
						return nil, err
					}
					if ok {
						reasons = append(reasons, Reason{Tier: tier, Kind: "signal", Match: sig.source, File: ptr(c.path)})
						break
					}
				}
			}
		}
	}
	for _, tier := range Tiers {
		seen := map[string]bool{}
		for _, label := range rs.tiers[tier].labels {
			if seen[label] || !contains(labels, label) {
				continue
			}
			seen[label] = true
			reasons = append(reasons, Reason{Tier: tier, Kind: "label", Match: label})
		}
	}
	if len(changes) == 0 {
		reasons = append(reasons, Reason{Tier: rs.def, Kind: "default", Match: "no changed files"})
	}
	return reasons, nil
}

func pathReason(rs rules, c change) (Reason, error) {
	candidates := []string{c.path}
	if c.oldPath != "" {
		candidates = append(candidates, c.oldPath)
	}
	for i := len(Tiers) - 1; i >= 0; i-- {
		tier := Tiers[i]
		for _, glob := range rs.tiers[tier].paths {
			for _, path := range candidates {
				ok, err := globMatch(glob, path)
				if err != nil {
					return Reason{}, err
				}
				if ok {
					return Reason{Tier: tier, Kind: "path", Match: glob, File: ptr(path)}, nil
				}
			}
		}
	}
	return Reason{Tier: rs.def, Kind: "default", Match: "no rule matched", File: ptr(c.path)}, nil
}

// configReasons is a change to the gate itself: the rigor file read, a
// Rigor line added or removed in that AGENTS.md, or a configuration read
// from the working tree.
func configReasons(g *guard, changes []change) []Reason {
	if g == nil {
		return nil
	}
	var reasons []Reason
	if g.moved {
		reasons = append(reasons, Reason{Tier: fallbackTier, Kind: "config", Match: "Rigor line", File: ptr(g.agents)})
	}
	if g.fallback != "" {
		reasons = append(reasons, Reason{Tier: fallbackTier, Kind: "config", Match: "read from the working tree", File: ptr(g.fallback)})
	}
	for _, c := range changes {
		candidates := []string{c.path}
		if c.oldPath != "" {
			candidates = append(candidates, c.oldPath)
		}
		for _, path := range g.paths {
			if contains(candidates, path) {
				reasons = append(reasons, Reason{Tier: fallbackTier, Kind: "config", Match: "rigor file", File: ptr(path)})
				break
			}
		}
		if !contains(candidates, g.agents) {
			continue
		}
		for _, line := range append(append([]string{}, c.added...), c.removed...) {
			if rigorEditRe.MatchString(line) {
				reasons = append(reasons, Reason{Tier: fallbackTier, Kind: "config", Match: "Rigor line", File: ptr(g.agents)})
				break
			}
		}
	}
	return uniqReasons(reasons)
}

func uniqReasons(reasons []Reason) []Reason {
	var out []Reason
	seen := map[string]bool{}
	for _, r := range reasons {
		key := r.Tier + "\x00" + r.Kind + "\x00" + r.Match + "\x00"
		if r.File != nil {
			key += "f" + *r.File
		}
		if !seen[key] {
			seen[key] = true
			out = append(out, r)
		}
	}
	return out
}
