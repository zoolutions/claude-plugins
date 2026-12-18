package effort

import "time"

// Picked is one transcript's counted rows and the role they count for:
// "main", or the agent's type.
type Picked struct {
	Role       string
	Transcript *Transcript
	Rows       []*Row
}

// Window is pick's since and till; nil is open.
type Window struct{ Since, Till *time.Time }

// Pick is pick: per found session, its own rows in the window, then the
// agents it spawned or briefed with the branch.
func (e *env) Pick(found *Found, branch string, w Window) ([]Picked, error) {
	var picked []Picked
	for _, file := range found.Files() {
		how := found.How(file)
		session, err := e.transcript(file, branch)
		if err != nil {
			return nil, err
		}
		var subs []*Transcript
		for _, path := range e.subagentFiles(file) {
			sub, err := e.transcript(path, branch)
			if err != nil {
				return nil, err
			}
			subs = append(subs, sub)
		}
		if how == howTrailer && orchestrator(subs, branch) {
			how = howBranch
		}
		var rows []*Row
		if how == howExplicit && w.Since != nil {
			rows = within(session.Rows, w)
		} else {
			rows = within(sessionRows(session, how, branch), w)
		}
		if len(rows) > 0 {
			picked = append(picked, Picked{"main", session, rows})
		}
		spawned := map[string]bool{}
		for _, row := range rows {
			for _, id := range row.ToolIDs {
				spawned[key(id)] = true
			}
		}
		chosen, err := attribute(subs, spawned, branch)
		if err != nil {
			return nil, err
		}
		for _, sub := range chosen {
			if subRows := within(sub.Rows, w); len(subRows) > 0 {
				role, err := sub.AgentType()
				if err != nil {
					return nil, err
				}
				picked = append(picked, Picked{role, sub, subRows})
			}
		}
	}
	return picked, nil
}

// Unbranched is unbranched: transcripts of this repository that name the
// branch but record no branch on any row (a Claude Code older than
// gitBranch): not counted, reported.
func (e *env) Unbranched(found *Found, branch string) ([]string, error) {
	var out []string
	for _, file := range found.Files() {
		if found.How(file) != howBranch {
			continue
		}
		t, err := e.transcript(file, branch)
		if err != nil {
			return nil, err
		}
		mentioned, branched := false, false
		for _, row := range t.Rows {
			mentioned = mentioned || row.Mentions
			branched = branched || truthy(row.Branch)
		}
		if mentioned && !branched {
			out = append(out, file)
		}
	}
	return out, nil
}

// sessionRows is session_rows: the rows recorded on the branch; a session
// named by a trailer or --session that never ran on it counts from the
// first row that names it, an explicit one that never names it whole.
func sessionRows(session *Transcript, how, branch string) []*Row {
	var onBranch []*Row
	for _, row := range session.Rows {
		if isString(row.Branch, branch) {
			onBranch = append(onBranch, row)
		}
	}
	if len(onBranch) > 0 {
		return onBranch
	}
	if how == howBranch {
		return nil
	}
	for i, row := range session.Rows {
		if row.Mentions {
			return session.Rows[i:]
		}
	}
	if how == howExplicit {
		return session.Rows
	}
	return nil
}

// attribute is attribute: an agent belongs to the branch when its brief
// names the branch, or when a counted row, or an agent already counted,
// spawned it.
func attribute(subs []*Transcript, spawned map[string]bool, branch string) ([]*Transcript, error) {
	var chosen []*Transcript
	in := map[*Transcript]bool{}
	for {
		var added []*Transcript
		for _, sub := range subs {
			if in[sub] {
				continue
			}
			if briefed(sub, branch) {
				added = append(added, sub)
				continue
			}
			by, err := sub.spawnedBy()
			if err != nil {
				return nil, err
			}
			if spawned[key(by)] {
				added = append(added, sub)
			}
		}
		if len(added) == 0 {
			return chosen, nil
		}
		for _, sub := range added {
			for _, row := range sub.Rows {
				for _, id := range row.ToolIDs {
					spawned[key(id)] = true
				}
			}
			in[sub] = true
		}
		chosen = append(chosen, added...)
	}
}

func briefed(sub *Transcript, branch string) bool {
	brief := ""
	if sub.brief != nil {
		brief = *sub.brief
	}
	return mentions(brief, branch)
}

// orchestrator is orchestrator?: an agent briefed with the branch commits
// to it, so the work is the agent's.
func orchestrator(subs []*Transcript, branch string) bool {
	for _, sub := range subs {
		if briefed(sub, branch) && sub.commits() {
			return true
		}
	}
	return false
}

func within(rows []*Row, w Window) []*Row {
	var out []*Row
	for _, row := range rows {
		if (w.Since == nil || !row.Time.Before(*w.Since)) && (w.Till == nil || !row.Time.After(*w.Till)) {
			out = append(out, row)
		}
	}
	return out
}
