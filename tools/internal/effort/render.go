package effort

import (
	"fmt"
	"sort"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// Render is render: the section between its markers, with the data comment.
func Render(data *rubyish.Hash) (string, error) {
	est := asHash(data.Value("estimate"))
	act := asHash(data.Value("actual"))
	var verdictParts []string
	for _, v := range asHash(act.Value("verdicts")).Keys() {
		verdictParts = append(verdictParts, toS(asHash(act.Value("verdicts")).Value(v))+" "+v)
	}
	verdictList := strings.Join(verdictParts, " · ")
	var modeParts []string
	modesHash := asHash(act.Value("validation_modes"))
	for _, m := range modesHash.Keys() {
		modeParts = append(modeParts, toS(modesHash.Value(m))+" "+m)
	}
	if modeList := strings.Join(modeParts, " · "); modeList != "" {
		verdictList += "; " + modeList
	}
	passes := "not measured"
	if v := act.Value("validation_passes"); v != nil {
		passes = toS(v)
	}
	if verdictList != "" {
		passes += " (" + verdictList + ")"
	}
	files := "not measured"
	if truthy(act.Value("files")) {
		files = toS(act.Value("files")) + " (+" + toS(act.Value("additions")) + " / −" + toS(act.Value("deletions")) + ")"
	}
	or := func(v any, alt string) string {
		if truthy(v) {
			return toS(v)
		}
		return alt
	}
	var errs []error
	check := func(s string, err error) string {
		if err != nil {
			errs = append(errs, err)
		}
		return s
	}
	rounds := "not measured"
	if truthy(act.Value("review_rounds")) {
		rounds = toS(act.Value("review_rounds"))
	}
	rows := [][]string{
		{"Size", or(est.Value("size"), "—"), or(act.Value("size"), "not measured"),
			check(SizeDeviation(est.Value("size"), act.Value("size")))},
		{"Active time", check(RangeText(est.Value("active_hours"), " h")), hoursText(act.Value("active_hours")),
			check(Deviation(est.Value("active_hours"), act.Value("active_hours")))},
		{"Validation passes", check(RangeText(est.Value("validation_passes"), "")), passes,
			check(Deviation(est.Value("validation_passes"), act.Value("validation_passes")))},
		{"Review rounds", check(RangeText(est.Value("review_rounds"), "")), rounds,
			check(Deviation(est.Value("review_rounds"), act.Value("review_rounds")))},
		{"Files", check(RangeText(est.Value("files"), "")), files, check(Deviation(est.Value("files"), act.Value("files")))},
	}
	if len(errs) > 0 {
		return "", errs[0]
	}
	out := []string{StartMark, "| | Estimate | Actual | Deviation |", "|---|---|---|---|"}
	for _, r := range rows {
		out = append(out, "| "+strings.Join(r, " | ")+" |")
	}
	tokens, err := tokenTable(data.Value("tokens"))
	if err != nil {
		return "", err
	}
	comment, err := dataComment(data)
	if err != nil {
		return "", err
	}
	out = append(out, "", "Estimate: "+or(data.Value("estimate_source"), "none")+".", "", timeText(act), "", tokens, "",
		footer(data), comment, EndMark)
	return strings.Join(out, "\n"), nil
}

// hoursText is hours_text of a report value: "not measured" for nil.
func hoursText(v any) string {
	n, ok := asNumber(v)
	if !ok {
		return "not measured"
	}
	return HoursText(n.f)
}

// timeText is time_text: wall clock, active time and its split at the PR.
func timeText(act *rubyish.Hash) string {
	if act.Value("wall_hours") == nil {
		return "Time: not measured (no transcript on this machine covers this work)."
	}
	clip := func(v any) string {
		return firstChars(strings.Replace(toS(v), "T", " ", 1), 16)
	}
	start, stop := clip(act.Value("started_at")), clip(act.Value("ended_at"))
	if firstChars(stop, 10) == firstChars(start, 10) {
		stop = fromChar(stop, 11)
	}
	split := ""
	if act.Value("active_before_pr_hours") != nil {
		split = ", " + hoursText(act.Value("active_before_pr_hours")) + " of it before the PR opened and " +
			hoursText(act.Value("active_after_pr_hours")) + " after"
	}
	return "Wall clock " + hoursText(act.Value("wall_hours")) + " (" + start + " → " + stop + " UTC); active " +
		hoursText(act.Value("active_hours")) + split + ". Active leaves out waiting on CI or a review bot and any gap over " +
		fmt.Sprint(int(IdleGap.Minutes())) + " min."
}

// fromChar is s[n..-1]: from the nth character on ("" past the end).
func fromChar(s string, n int) string {
	i := 0
	for at := range s {
		if i == n {
			return s[at:]
		}
		i++
	}
	return ""
}

func plural(count any, word string) string {
	suffix := "s"
	if n, ok := asNumber(count); ok && n.f == 1 {
		suffix = ""
	}
	return toS(count) + " " + word + suffix
}

// tokenTable is token_table: a row per role and model, main first, its
// agents next, the advisor last, and the total.
func tokenTable(v any) (string, error) {
	lines, _ := v.([]any)
	if len(lines) == 0 {
		return "Tokens: not measured.", nil
	}
	type keyed struct {
		rank  int
		role  string
		model any
		t     *rubyish.Hash
	}
	rows := make([]keyed, len(lines))
	for i, l := range lines {
		t := asHash(l)
		role := toS(t.Value("role"))
		rank := 1
		switch {
		case role == "main":
			rank = 0
		case role == "advisor:main":
			rank = 2
		case strings.HasPrefix(role, "advisor:"):
			rank = 3
		}
		rows[i] = keyed{rank, role, t.Value("model"), t}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if a.role != b.role {
			return a.role < b.role
		}
		return toS(a.model) < toS(b.model)
	})
	out := []string{"| Tokens | Calls | Input | of it cache reads | Output |", "|---|---|---|---|---|"}
	var calls, input, cacheRead, output int64
	for _, r := range rows {
		t := r.t
		var who string
		switch {
		case r.role == "main":
			who = "Main session"
			if toI(t.Value("transcripts")) > 1 {
				who = "Main session × " + toS(t.Value("transcripts"))
			}
		case strings.HasPrefix(r.role, "advisor:"):
			caller := strings.Replace(r.role, "advisor:", "", 1)
			if caller == "main" {
				who = "Advisor, for the main session"
			} else {
				who = "Advisor, for `" + caller + "`"
			}
		default:
			who = "`" + r.role + "` × " + toS(t.Value("transcripts"))
		}
		out = append(out, "| "+who+" · `"+toS(r.model)+"` | "+toS(t.Value("calls"))+" | "+TokensText(toI(t.Value("input")))+
			" | "+TokensText(toI(t.Value("cache_read")))+" | "+TokensText(toI(t.Value("output")))+" |")
		calls += toI(t.Value("calls"))
		input += toI(t.Value("input"))
		cacheRead += toI(t.Value("cache_read"))
		output += toI(t.Value("output"))
	}
	out = append(out, fmt.Sprintf("| **Total** | %d | %s | %s | %s |", calls, TokensText(input), TokensText(cacheRead), TokensText(output)))
	return strings.Join(out, "\n"), nil
}

// footer is footer: commits, threads, compactions, problems and what the
// numbers were measured from.
func footer(data *rubyish.Hash) string {
	act := asHash(data.Value("actual"))
	cov := asHash(data.Value("coverage"))
	first := plural(act.Value("commits"), "commit")
	if toI(act.Value("merges")) > 0 {
		first += " (+ " + plural(act.Value("merges"), "merge") + " of the base)"
	}
	facts := []string{first}
	if truthy(act.Value("threads")) {
		facts = append(facts, plural(act.Value("threads"), "review thread"))
	}
	if toI(act.Value("compactions")) > 0 {
		facts = append(facts, plural(act.Value("compactions"), "context compaction"))
	}
	if truthy(act.Value("problems")) {
		facts = append(facts, plural(act.Value("problems"), "harness problem"))
	}
	facts = append(facts, "measured from "+plural(cov.Value("sessions"), "session")+" and "+
		plural(cov.Value("subagents"), "agent transcript")+" on this machine; work elsewhere is not in these numbers")
	if toI(cov.Value("unbranched")) > 0 {
		facts = append(facts, plural(cov.Value("unbranched"), "transcript")+" name the branch but record no branch on their rows "+
			"(an older Claude Code): not counted; `--session <id> --since <time>` counts one")
	}
	return strings.Join(facts, " · ") + "."
}
