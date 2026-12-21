package worktrees

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

var columns = []string{"Path", "Branch", "PR", "Dirty", "Age", "Active", "Size", "Processes", "Verdict"}

// Format is the text report. The scan must be printable (scrubbed).
func Format(scan *Scan) string {
	var sections []string
	if scan.All {
		sections = append(sections, fmt.Sprintf("%d clones under %s.", scan.Clones, scan.Root))
	}
	for _, repo := range scan.Repos {
		sections = append(sections, formatRepo(repo))
	}
	if scan.All {
		var lines []string
		for _, d := range scan.Duplicates {
			lines = append(lines, d.Origin+": "+strings.Join(d.Clones, ", "))
		}
		sections = append(sections, block("Duplicate clones:", lines))
		lines = nil
		for _, p := range scan.Parallel {
			lines = append(lines, p.Primary+": "+strings.Join(p.Clones, ", "))
		}
		sections = append(sections, block("Parallel clones:", lines))
		lines = nil
		for _, n := range scan.NotCanonical {
			lines = append(lines, n.Path+" ("+n.Origin+"): expected "+n.Expected)
		}
		sections = append(sections, block("Not at the canonical path:", lines))
	}
	return strings.Join(sections, "\n\n") + "\n"
}

func formatRepo(repo *Report) string {
	head := repo.Repo
	if repo.DefaultBranch != nil {
		head += " (default branch: " + *repo.DefaultBranch + ")"
	}
	if len(repo.Worktrees) == 0 && len(repo.Manual) == 0 {
		return head + "\nNo worktrees besides the main checkout."
	}
	parts := []string{head}
	if len(repo.Worktrees) > 0 {
		rows := make([][]string, len(repo.Worktrees))
		for i, e := range repo.Worktrees {
			rows[i] = row(repo, e)
		}
		parts = append(parts, table(rows))
	}
	var safe []string
	for _, e := range repo.Worktrees {
		safe = append(safe, e.Commands...)
	}
	safe = append(safe, repo.Commands...)
	var kept []string
	for i, line := range safe {
		if strings.HasPrefix(line, "#") && indexOf(safe, line) < i {
			continue
		}
		kept = append(kept, line)
	}
	if len(kept) > 0 {
		parts = append(parts, block("Safe to remove"+freeing(repo.Freed)+":", kept))
	}
	if len(repo.Manual) > 0 {
		lines := make([]string, len(repo.Manual))
		for i, m := range repo.Manual {
			lines[i] = visible(m.Path + ": " + m.Reason)
		}
		parts = append(parts, block("Manual:", lines))
	}
	return strings.Join(parts, "\n")
}

func indexOf(list []string, s string) int {
	for i, item := range list {
		if item == s {
			return i
		}
	}
	return -1
}

func row(repo *Report, e *Entry) []string {
	path := e.Path
	if strings.HasPrefix(path, repo.Repo+"/") {
		path = path[len(repo.Repo)+1:]
	}
	pr := "—"
	if e.PR != nil {
		pr = "#" + toS(e.PR.Number) + " " + rubyish.Downcase(toS(e.PR.State))
	}
	dirty := "?"
	if e.Dirty != nil {
		dirty = map[bool]string{true: "yes", false: "no"}[*e.Dirty]
	}
	age := "?"
	if e.AgeDays != nil {
		age = fmt.Sprintf("%dd", *e.AgeDays)
	}
	pids := "—"
	if len(e.Pids) > 0 {
		parts := make([]string, len(e.Pids))
		for i, pid := range e.Pids {
			parts[i] = fmt.Sprint(pid)
		}
		pids = strings.Join(parts, ",")
	}
	active := "?"
	if e.IdleSeconds != nil {
		active = idle(*e.IdleSeconds)
	}
	size := "—"
	switch {
	case e.SizeKB != nil:
		size = sizeText(*e.SizeKB)
	case repo.Freed != nil && e.IdleSeconds != nil:
		size = "?"
	}
	branch := "(detached)"
	if e.Branch != nil {
		branch = *e.Branch
	}
	cells := []string{path, branch, pr, dirty, age, active, size, pids, e.Verdict + ": " + e.Reason}
	for i, cell := range cells {
		cells[i] = visible(cell)
	}
	return cells
}

// idle is "3d", "5h", "12m": the age of the newest sign of work.
func idle(seconds int64) string {
	switch {
	case seconds >= day:
		return fmt.Sprintf("%dd", seconds/day)
	case seconds >= 3600:
		return fmt.Sprintf("%dh", seconds/3600)
	}
	return fmt.Sprintf("%dm", seconds/60)
}

func sizeText(kb int64) string {
	switch {
	case kb < 1024:
		return fmt.Sprintf("%dK", kb)
	case kb < 1024*1024:
		n, _ := rubyish.RoundToInteger(float64(kb) / 1024.0)
		return n + "M"
	}
	return rubyish.FormatFixed(float64(kb)/1024.0/1024, 1) + "G"
}

// freeing is " (frees 1.2G)" after Safe to remove; "at least" when a size
// is unknown.
func freeing(f *Freed) string {
	if f == nil || (f.Total <= 0 && f.Unknown <= 0) {
		return ""
	}
	if f.Unknown > 0 {
		return fmt.Sprintf(" (frees at least %s, %d unmeasured)", sizeText(f.Total), f.Unknown)
	}
	return " (frees " + sizeText(f.Total) + ")"
}

// visible shows a control character in a name or lock reason escaped, as
// String#inspect would, so a row stays one line. Commands keep theirs: the
// quoting already pastes it right.
func visible(text string) string {
	var sb strings.Builder
	for _, r := range text {
		if r < 0x20 || r >= 0x7f && r <= 0x9f {
			quoted := rubyish.Inspect(string(r), rubyish.UTF8)
			sb.WriteString(quoted[1 : len(quoted)-1])
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

func table(rows [][]string) string {
	widths := make([]int, len(columns))
	for i, col := range columns {
		widths[i] = utf8.RuneCountInString(col)
		for _, r := range rows {
			if n := utf8.RuneCountInString(r[i]); n > widths[i] {
				widths[i] = n
			}
		}
	}
	lines := make([]string, 0, len(rows)+1)
	for _, cells := range append([][]string{columns}, rows...) {
		padded := make([]string, len(cells))
		for i, cell := range cells {
			if i == len(cells)-1 {
				padded[i] = cell
				continue
			}
			padded[i] = cell + strings.Repeat(" ", max(0, widths[i]-utf8.RuneCountInString(cell)))
		}
		lines = append(lines, strings.Join(padded, "  "))
	}
	return strings.Join(lines, "\n")
}

func block(title string, lines []string) string {
	out := []string{title}
	if len(lines) == 0 {
		out = append(out, "  none")
	}
	for _, line := range lines {
		out = append(out, "  "+line)
	}
	return strings.Join(out, "\n")
}
