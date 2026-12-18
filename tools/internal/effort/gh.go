package effort

import (
	"errors"
	"regexp"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// PRFields is PR_FIELDS, what `gh pr view --json` is asked for.
const PRFields = "number,url,state,createdAt,mergedAt,closedAt,headRefName,baseRefName,additions,deletions," +
	"changedFiles,commits,closingIssuesReferences,body"

const threadsQuery = "query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) " +
	"{ pullRequest(number: $number) { reviewThreads { totalCount } } } }"

// run is run: the command's stdout, scrubbed, when it exits 0; nil when it
// fails or cannot start. stderr goes nowhere.
func (e *env) run(stdin *string, argv ...string) *string {
	opts := sys.RunOpts{Argv: argv}
	if stdin != nil {
		opts.Stdin = []byte(*stdin)
	}
	res := e.sys.Run(opts)
	if !res.OK() {
		return nil
	}
	out := rubyish.Scrub(res.Stdout)
	return &out
}

var errNotObject = errors.New("gh printed JSON that is not an object")

// jsonOf is json_of: the parsed text, nil without text or when it is not
// JSON. A value that is no object (Ruby indexes it anyway, and mostly
// raises) is an error.
func jsonOf(text *string) (*rubyish.Hash, error) {
	if text == nil {
		return nil, nil
	}
	v, err := rubyish.ParseJSONHash([]byte(*text))
	if err != nil || v == nil {
		return nil, nil
	}
	h := asHash(v)
	if h == nil {
		return nil, errNotObject
	}
	return h, nil
}

func repoArgs(repo *string) []string {
	if repo == nil {
		return nil
	}
	return []string{"--repo", *repo}
}

// repoRoot is repo_root: the main checkout's directory (a worktree's
// common git dir is its parent's .git), else the top level.
func (e *env) repoRoot() string {
	common := ""
	if out := e.run(nil, "git", "rev-parse", "--path-format=absolute", "--git-common-dir"); out != nil {
		common = rubyish.Strip(*out)
	}
	if basename(common, "") == ".git" {
		return dirname(common)
	}
	if out := e.run(nil, "git", "rev-parse", "--show-toplevel"); out != nil {
		return rubyish.Strip(*out)
	}
	return ""
}

// commitsFromGit is commits_from_git: the branch's commits as gh names
// their fields, from `git log` over origin/<base>..HEAD.
func (e *env) commitsFromGit(base string) []any {
	log := e.run(nil, "git", "log", "--format=%s%x1f%b%x1f%aI%x1e", "origin/"+base+"..HEAD")
	if log == nil {
		return nil
	}
	var commits []any
	for _, entry := range rubyish.SplitString(*log, "\x1e") {
		entry = rubyish.Strip(entry)
		if entry == "" {
			continue
		}
		fields := rubyish.SplitString(entry, "\x1f")
		at := func(i int) any {
			if i < len(fields) {
				return fields[i]
			}
			return nil
		}
		c := rubyish.NewHash()
		c.Set("messageHeadline", at(0))
		c.Set("messageBody", toS(at(1)))
		c.Set("authoredDate", at(2))
		commits = append(commits, c)
	}
	return commits
}

var (
	filesChangedRe = regexp.MustCompile(`(\d+) files? changed`)
	insertionsRe   = regexp.MustCompile(`(\d+) insertions?`)
	deletionsRe    = regexp.MustCompile(`(\d+) deletions?`)
)

// diffFromGit is diff_from_git: files, additions and deletions from
// `git diff --shortstat`.
func (e *env) diffFromGit(base string) [3]any {
	stat := ""
	if out := e.run(nil, "git", "diff", "--shortstat", "origin/"+base+"...HEAD"); out != nil {
		stat = *out
	}
	count := func(re *regexp.Regexp) any {
		if m := re.FindStringSubmatch(stat); m != nil {
			return toI(m[1])
		}
		return int64(0)
	}
	return [3]any{count(filesChangedRe), count(insertionsRe), count(deletionsRe)}
}

// reviewRounds is review_rounds: the distinct commits reviews were left on.
func (e *env) reviewRounds(nwo, number string) any {
	heads := e.run(nil, "gh", "api", "--paginate", "repos/"+nwo+"/pulls/"+number+"/reviews", "--jq", ".[].commit_id")
	if heads == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, h := range rubyish.SplitString(*heads, " ") {
		seen[h] = true
	}
	return int64(len(seen))
}

var digitsRe = regexp.MustCompile(`\A[0-9]+\z`)

// threadCount is thread_count: the PR's review threads, nil when gh
// answers anything but a number.
func (e *env) threadCount(nwo, number string) any {
	owner, name, _ := strings.Cut(nwo, "/")
	out := e.run(nil, "gh", "api", "graphql", "-f", "query="+threadsQuery, "-f", "owner="+owner, "-f", "name="+name,
		"-F", "number="+number, "--jq", ".data.repository.pullRequest.reviewThreads.totalCount")
	if out == nil || !digitsRe.MatchString(rubyish.Strip(*out)) {
		return nil
	}
	return toI(*out)
}

// estimateFor is estimate_for: the estimate and where it came from:
// --estimate, the one the PR's body carries from when the section was first
// written, else the issue's (the latest comment with an Estimate table,
// else the plan in its body).
func (e *env) estimateFor(file *string, pr *rubyish.Hash, issue any, repo *string) (*rubyish.Hash, any, error) {
	if file != nil {
		if _, err := e.sys.Stat(*file); err == nil {
			raw, err := e.sys.ReadFile(*file)
			if err != nil {
				return nil, nil, errors.New("cannot read the estimate (" + *file + ")")
			}
			if est, ok := ParseEstimate(string(raw)); ok {
				name := basename(*file, "")
				source := "plan `" + name + "`"
				if name == "implementation-notes.md" {
					source = "made before the first edit (`" + name + "`)"
				}
				return estimateHash(est), source, nil
			}
		}
	}
	var body any
	if pr != nil {
		body = pr.Value("body")
	}
	carried, err := readData(body)
	if err != nil {
		return nil, nil, err
	}
	if c := carried.Value("estimate"); truthy(c) {
		h := asHash(c)
		if h == nil {
			return nil, nil, errors.New("the PR body's data comment has an estimate that is not an object")
		}
		est := rubyish.NewHash()
		for _, k := range h.Keys() {
			if k != "source" {
				est.Set(k, h.Value(k))
			}
		}
		return est, h.Value("source"), nil
	}
	if !truthy(issue) {
		return nil, nil, nil
	}
	number := toS(issue)
	argv := append(append([]string{"gh", "issue", "view", number}, repoArgs(repo)...), "--json", "body,comments")
	data, err := jsonOf(e.run(nil, argv...))
	if err != nil {
		return nil, nil, err
	}
	var last *Estimate
	for _, c := range arrayOf(data.Value("comments")) {
		h := asHash(c)
		if h == nil {
			return nil, nil, errors.New("an issue comment that is not an object")
		}
		if est, ok := ParseEstimate(toS(h.Value("body"))); ok {
			last = &est
		}
	}
	if last != nil {
		return estimateHash(*last), "#" + number + " (comment)", nil
	}
	if est, ok := ParseEstimate(toS(data.Value("body"))); ok {
		return estimateHash(est), "plan #" + number, nil
	}
	return nil, "none in #" + number, nil
}

// estimateHash is parse_estimate's Hash: its keys in the order first set,
// the size a string, every range [low, high].
func estimateHash(est Estimate) *rubyish.Hash {
	h := rubyish.NewHash()
	for _, k := range est.Order {
		if k == Size {
			h.Set(k, est.Size)
			continue
		}
		r := est.Ranges[k]
		h.Set(k, []any{r.Low, r.High})
	}
	return h
}
