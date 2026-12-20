package effort

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// Options is what the command line asked for; nil is not given.
type Options struct {
	PR       *big.Int
	Issue    *big.Int
	Branch   *string
	Base     *string
	Repo     *string
	Estimate *string
	Sessions []string
	Since    *time.Time
	Until    *time.Time
	JSON     bool
	Write    bool
}

var (
	mergeHeadlineRe = regexp.MustCompile(`\AMerge (remote-tracking )?branch `)
	trailerRe       = regexp.MustCompile(`claude\.ai/code/session_([A-Za-z0-9]+)`)
	nwoRe           = regexp.MustCompile(`github\.com/([^/]+/[^/]+)/pull/`)
)

// abort is Ruby's abort: the message on stderr, exit 1.
type abort struct{ msg string }

func (a *abort) Error() string { return a.msg }

// Measure is measure: the report of a PR, or of a branch before it has one.
func (e *env) Measure(opts Options) (*rubyish.Hash, error) {
	var pr *rubyish.Hash
	if opts.PR != nil {
		argv := append(append([]string{"gh", "pr", "view", opts.PR.String()}, repoArgs(opts.Repo)...), "--json", PRFields)
		var err error
		if pr, err = jsonOf(e.run(nil, argv...)); err != nil {
			return nil, err
		}
		if pr == nil {
			return nil, &abort{"effort: cannot read PR #" + opts.PR.String() + " with gh"}
		}
	}
	branch, err := e.branchOf(opts, pr)
	if err != nil {
		return nil, err
	}
	if branch == "" {
		return nil, &abort{"effort: no branch to measure; pass --branch"}
	}
	base := "main"
	if opts.Base != nil {
		base = *opts.Base
	} else if b := pr.Value("baseRefName"); pr != nil && truthy(b) {
		base = toS(b)
	}
	var commits []any
	if pr != nil {
		commits = arrayOf(pr.Value("commits"))
	} else {
		commits = e.commitsFromGit(base)
	}
	var texts []string
	var first *time.Time
	for _, c := range commits {
		body, err := index(c, "messageBody", "a commit")
		if err != nil {
			return nil, err
		}
		texts = append(texts, toS(body))
		date, _ := index(c, "authoredDate", "a commit")
		if at, ok := e.parseTime(date); ok && (first == nil || at.Before(*first)) {
			first = &at
		}
	}
	if pr != nil {
		texts = append(texts, toS(pr.Value("body")))
	} else {
		texts = append(texts, "")
	}
	var trailers []string
	for _, m := range trailerRe.FindAllStringSubmatch(strings.Join(texts, "\n"), -1) {
		if !contains(trailers, m[1]) {
			trailers = append(trailers, m[1])
		}
	}
	till := opts.Until
	if till == nil && pr != nil {
		stamp := pr.Value("mergedAt")
		if !truthy(stamp) {
			stamp = pr.Value("closedAt")
		}
		if at, ok := e.parseTime(stamp); ok {
			till = &at
		}
	}
	floor := opts.Since
	if floor == nil && first != nil {
		at := first.Add(-2 * 24 * time.Hour)
		floor = &at
	}
	found, err := e.FindSessions(SessionQuery{Projects: e.projectsDir(), RepoRoot: e.repoRoot(), Branch: branch,
		BridgeIDs: trailers, Explicit: opts.Sessions, Floor: floor})
	if err != nil {
		return nil, err
	}
	picked, err := e.Pick(found, branch, Window{Since: opts.Since, Till: till})
	if err != nil {
		return nil, err
	}
	var issue any
	if opts.Issue != nil {
		issue = opts.Issue
	} else if pr != nil {
		for i, ref := range arrayOf(pr.Value("closingIssuesReferences")) {
			number, err := index(ref, "number", "a closing issue reference")
			if err != nil {
				return nil, err
			}
			if i == 0 {
				issue = number
			}
		}
	}
	estimate, source, err := e.estimateFor(opts.Estimate, pr, issue, opts.Repo)
	if err != nil {
		return nil, err
	}
	in := reportInput{branch: branch, pr: pr, picked: picked, commits: commits, estimate: estimate, source: source}
	nwo := ""
	if pr != nil {
		if m := nwoRe.FindStringSubmatch(toS(pr.Value("url"))); m != nil {
			nwo = m[1]
		}
		in.diff = [3]any{pr.Value("changedFiles"), pr.Value("additions"), pr.Value("deletions")}
	} else {
		in.diff = e.diffFromGit(base)
	}
	if nwo != "" {
		number := toS(pr.Value("number"))
		in.rounds = e.reviewRounds(nwo, number)
		in.threads = e.threadCount(nwo, number)
	}
	unbranched, err := e.Unbranched(found, branch)
	if err != nil {
		return nil, err
	}
	in.unbranched = len(unbranched)
	return e.report(in)
}

func (e *env) branchOf(opts Options, pr *rubyish.Hash) (string, error) {
	if opts.Branch != nil {
		return *opts.Branch, nil
	}
	if head := pr.Value("headRefName"); pr != nil && truthy(head) {
		s, ok := head.(string)
		if !ok {
			return "", errors.New("the PR's headRefName is not a string")
		}
		return s, nil
	}
	if out := e.run(nil, "git", "branch", "--show-current"); out != nil {
		return rubyish.Strip(*out), nil
	}
	return "", nil
}

// projectsDir is where Claude Code keeps its transcripts.
func (e *env) projectsDir() string {
	if dir, ok := e.sys.Getenv("CLAUDE_PROJECTS_DIR"); ok {
		return dir
	}
	config, ok := e.sys.Getenv("CLAUDE_CONFIG_DIR")
	if !ok {
		config = joinPath(e.home(), ".claude")
	}
	return joinPath(config, "projects")
}

// index is v[field] on an element of a list gh sent: a Hash's value, or
// a String's substring (String#[]); anything else raises in Ruby, named
// by what.
func index(v any, field, what string) (any, error) {
	if h := asHash(v); h != nil {
		return h.Value(field), nil
	}
	if s, ok := v.(string); ok {
		if strings.Contains(s, field) {
			return field, nil
		}
		return nil, nil
	}
	return nil, errors.New(what + " that is not an object")
}

type reportInput struct {
	branch     string
	pr         *rubyish.Hash
	picked     []Picked
	commits    []any
	estimate   *rubyish.Hash
	source     any
	diff       [3]any // files, additions, deletions
	rounds     any
	threads    any
	unbranched int
}

// report is report: the data the section, the comment and --json show.
func (e *env) report(in reportInput) (*rubyish.Hash, error) {
	var times []time.Time
	var rowLists [][]*Row
	for _, entry := range in.picked {
		rowLists = append(rowLists, entry.Rows)
		for _, row := range entry.Rows {
			times = append(times, row.Time)
		}
	}
	sort.SliceStable(times, func(i, j int) bool { return times[i].Before(times[j]) })
	var opened *time.Time
	if in.pr != nil {
		if at, ok := e.parseTime(in.pr.Value("createdAt")); ok {
			opened = &at
		}
	}
	actual := rubyish.NewHash()
	var active, before *float64
	if len(times) > 1 {
		h := activeSecondsFloat(rowLists, nil) / 3600.0
		active = &h
		if opened != nil {
			b := activeSecondsFloat(rowLists, opened) / 3600.0
			before = &b
		}
	}
	rounded := func(f *float64) any {
		if f == nil {
			return nil
		}
		return rubyish.Round(*f, 2)
	}
	if active != nil {
		actual.Set("size", SizeFor(*active))
	} else {
		actual.Set("size", nil)
	}
	actual.Set("active_hours", rounded(active))
	actual.Set("active_before_pr_hours", rounded(before))
	if before != nil {
		actual.Set("active_after_pr_hours", rubyish.Round(*active-*before, 2))
	} else {
		actual.Set("active_after_pr_hours", nil)
	}
	if len(times) > 1 {
		actual.Set("wall_hours", rubyish.Round(seconds(times[0], times[len(times)-1])/3600.0, 2))
	} else {
		actual.Set("wall_hours", nil)
	}
	if len(times) > 0 {
		actual.Set("started_at", iso8601(times[0]))
		actual.Set("ended_at", iso8601(times[len(times)-1]))
	} else {
		actual.Set("started_at", nil)
		actual.Set("ended_at", nil)
	}
	validations := verdicts(in.picked)
	if len(in.picked) == 0 {
		actual.Set("validation_passes", nil)
	} else {
		actual.Set("validation_passes", int64(len(validations)))
	}
	actual.Set("verdicts", tally(validations))
	actual.Set("validation_modes", tally(modes(in.picked)))
	actual.Set("review_rounds", in.rounds)
	actual.Set("threads", in.threads)
	actual.Set("files", in.diff[0])
	actual.Set("additions", in.diff[1])
	actual.Set("deletions", in.diff[2])
	merges := int64(0)
	for _, c := range in.commits {
		if headline, _ := index(c, "messageHeadline", "a commit"); mergeHeadlineRe.MatchString(toS(headline)) {
			merges++
		}
	}
	actual.Set("commits", int64(len(in.commits))-merges)
	actual.Set("merges", merges)
	actual.Set("compactions", int64(compactions(in.picked)))
	var body any
	if in.pr != nil {
		body = in.pr.Value("body")
	}
	if n := problemCount(body); n != nil {
		actual.Set("problems", int64(*n))
	} else {
		actual.Set("problems", nil)
	}

	data := rubyish.NewHash()
	data.Set("v", int64(1))
	data.Set("branch", in.branch)
	if in.pr != nil {
		data.Set("pr", in.pr.Value("number"))
	} else {
		data.Set("pr", nil)
	}
	data.Set("measured_at", iso8601(e.sys.Now()))
	if in.estimate != nil {
		est := rubyish.NewHash()
		for _, k := range in.estimate.Keys() {
			est.Set(k, in.estimate.Value(k))
		}
		est.Set("source", in.source)
		data.Set("estimate", est)
	} else {
		data.Set("estimate", nil)
	}
	data.Set("estimate_source", in.source)
	data.Set("actual", actual)
	var tokens []any
	for _, l := range TokenLines(in.picked) {
		t := rubyish.NewHash()
		t.Set("role", l.Role)
		t.Set("model", l.Model)
		t.Set("transcripts", int64(l.Transcripts()))
		t.Set("calls", l.Calls)
		t.Set("input", l.Input)
		t.Set("cache_write", l.CacheWrite)
		t.Set("cache_read", l.CacheRead)
		t.Set("output", l.Output)
		tokens = append(tokens, t)
	}
	if tokens == nil {
		tokens = []any{}
	}
	data.Set("tokens", tokens)
	coverage := rubyish.NewHash()
	sessions, subagents := int64(0), int64(0)
	for _, entry := range in.picked {
		if entry.Role == "main" {
			sessions++
		} else {
			subagents++
		}
	}
	coverage.Set("sessions", sessions)
	coverage.Set("subagents", subagents)
	coverage.Set("unbranched", int64(in.unbranched))
	data.Set("coverage", coverage)
	return data, nil
}

// tally is each_with_object(Hash.new(0)) { |v, h| h[v] += 1 }.
func tally(values []string) *rubyish.Hash {
	h := rubyish.NewHash()
	for _, v := range values {
		n, _ := h.Value(v).(int64)
		h.Set(v, n+1)
	}
	return h
}

// iso8601 is Time#utc.iso8601: whole seconds, a Z, the year at least four
// digits with its sign.
func iso8601(t time.Time) string {
	t = t.UTC()
	year := t.Year()
	sign := ""
	if year < 0 {
		sign, year = "-", -year
	}
	return fmt.Sprintf("%s%04d-%02d-%02dT%02d:%02d:%02dZ", sign, year, int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second())
}
