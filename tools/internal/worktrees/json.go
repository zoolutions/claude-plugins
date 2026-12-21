package worktrees

import (
	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// Printable is the scan with every string valid UTF-8, for JSON and the
// text report: a name Linux allows may not be. Each invalid sequence
// becomes U+FFFD as String#scrub replaces it.
func Printable(scan *Scan) *Scan {
	p := func(s string) string { return rubyish.Scrub([]byte(s)) }
	ps := func(s *string) *string {
		if s == nil {
			return nil
		}
		v := p(*s)
		return &v
	}
	list := func(in []string) []string {
		out := make([]string, len(in))
		for i, s := range in {
			out[i] = p(s)
		}
		return out
	}
	out := *scan
	out.Root = p(scan.Root)
	out.Repos = make([]*Report, len(scan.Repos))
	for i, repo := range scan.Repos {
		r := *repo
		r.Repo, r.DefaultBranch, r.Commands = p(repo.Repo), ps(repo.DefaultBranch), list(repo.Commands)
		r.Worktrees = make([]*Entry, len(repo.Worktrees))
		for j, entry := range repo.Worktrees {
			e := *entry
			e.Path, e.Repo, e.Branch = p(entry.Path), p(entry.Repo), ps(entry.Branch)
			e.Verdict, e.Reason = p(entry.Verdict), p(entry.Reason)
			e.Ignored, e.Commands = list(entry.Ignored), list(entry.Commands)
			if entry.PR != nil {
				e.PR = &PR{Number: scrubValue(entry.PR.Number), State: scrubValue(entry.PR.State)}
			}
			r.Worktrees[j] = &e
		}
		r.Manual = make([]Manual, len(repo.Manual))
		for j, m := range repo.Manual {
			r.Manual[j] = Manual{p(m.Path), p(m.Reason)}
		}
		out.Repos[i] = &r
	}
	out.Duplicates = make([]Duplicate, len(scan.Duplicates))
	for i, d := range scan.Duplicates {
		out.Duplicates[i] = Duplicate{p(d.Origin), list(d.Clones)}
	}
	out.Parallel = make([]Parallel, len(scan.Parallel))
	for i, x := range scan.Parallel {
		out.Parallel[i] = Parallel{p(x.Primary), list(x.Clones)}
	}
	out.NotCanonical = make([]NotCanonical, len(scan.NotCanonical))
	for i, n := range scan.NotCanonical {
		out.NotCanonical[i] = NotCanonical{p(n.Path), p(n.Origin), p(n.Expected)}
	}
	return &out
}

func scrubValue(v any) any {
	switch t := v.(type) {
	case string:
		return rubyish.Scrub([]byte(t))
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = scrubValue(e)
		}
		return out
	case *rubyish.Hash:
		h := rubyish.NewHash()
		for _, k := range t.Keys() {
			h.Set(k, scrubValue(t.Value(k)))
		}
		return h
	}
	return v
}

// JSON is the scan as JSON.pretty_generate writes the script's Hash, in its
// key order.
func JSON(scan *Scan) (string, error) {
	return rubyish.PrettyJSON(scanValue(scan))
}

func strs(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

func opt[T any](v *T) any {
	if v == nil {
		return nil
	}
	return *v
}

func hash(pairs ...any) *rubyish.Hash {
	h := rubyish.NewHash()
	for i := 0; i < len(pairs); i += 2 {
		h.Set(pairs[i].(string), pairs[i+1])
	}
	return h
}

func scanValue(scan *Scan) *rubyish.Hash {
	repos := make([]any, len(scan.Repos))
	for i, repo := range scan.Repos {
		repos[i] = repoValue(repo)
	}
	if !scan.All {
		return hash("repos", repos)
	}
	dups := make([]any, len(scan.Duplicates))
	for i, d := range scan.Duplicates {
		dups[i] = hash("origin", d.Origin, "clones", strs(d.Clones))
	}
	par := make([]any, len(scan.Parallel))
	for i, p := range scan.Parallel {
		par[i] = hash("primary", p.Primary, "clones", strs(p.Clones))
	}
	nc := make([]any, len(scan.NotCanonical))
	for i, n := range scan.NotCanonical {
		nc[i] = hash("path", n.Path, "origin", n.Origin, "expected", n.Expected)
	}
	return hash("root", scan.Root, "clones", scan.Clones, "repos", repos, "duplicates", dups,
		"parallel", par, "not_canonical", nc)
}

func repoValue(repo *Report) *rubyish.Hash {
	trees := make([]any, len(repo.Worktrees))
	for i, e := range repo.Worktrees {
		var pr any
		if e.PR != nil {
			pr = hash("number", e.PR.Number, "state", e.PR.State)
		}
		pids := make([]any, len(e.Pids))
		for j, pid := range e.Pids {
			pids[j] = pid
		}
		trees[i] = hash("path", e.Path, "repo", e.Repo, "branch", opt(e.Branch), "pr", pr, "dirty", opt(e.Dirty),
			"age_days", opt(e.AgeDays), "last_activity", opt(e.LastActivity), "idle_seconds", opt(e.IdleSeconds),
			"size_kb", opt(e.SizeKB), "ignored", strs(e.Ignored), "pids", pids, "verdict", e.Verdict,
			"reason", e.Reason, "commands", strs(e.Commands))
	}
	manual := make([]any, len(repo.Manual))
	for i, m := range repo.Manual {
		manual[i] = hash("path", m.Path, "reason", m.Reason)
	}
	var freed any
	if repo.Freed != nil {
		freed = hash("total", repo.Freed.Total, "unknown", repo.Freed.Unknown)
	}
	return hash("repo", repo.Repo, "default_branch", opt(repo.DefaultBranch), "worktrees", trees,
		"manual", manual, "commands", strs(repo.Commands), "freed_kb", freed)
}
