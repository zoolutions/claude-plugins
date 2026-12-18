package effort

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// Tokens is FlowEffort.tokens: one usage's four counts.
type Tokens struct{ Input, CacheWrite, CacheRead, Output int64 }

// AdvisorUse is one advisor iteration of a usage: its model (to_s) and
// counts.
type AdvisorUse struct {
	Model  string
	Tokens Tokens
}

// Row is one transcript line with a timestamp. Branch, UsageID, Model and
// ToolIDs are the values as parsed, compared as Ruby compares them.
type Row struct {
	Time      time.Time
	Branch    any
	Mentions  bool
	UsageID   any
	Model     any
	Usage     *Tokens // nil when the line has no usage
	Advisor   []AdvisorUse
	ToolIDs   []any
	Compact   bool
	Assistant bool
	Waits     bool
	Commits   bool
	Text      *string // the first 400 characters of an assistant line's text; nil on other lines
}

// Transcript is one transcript file: a session, or a subagent with its
// .meta.json beside it.
type Transcript struct {
	Path  string
	Rows  []*Row
	meta  any // a subagent's .meta.json as parsed, {} without it or when it is no JSON; nil for a session
	brief *string
}

func (t *Transcript) subagent() bool { return strings.Contains(t.Path, "/subagents/") }

// AgentType is the meta's agentType, "subagent" when it has none.
func (t *Transcript) AgentType() (string, error) {
	v, err := metaField(t.meta, "agentType")
	if err != nil || v == nil {
		return "subagent", err
	}
	if v == false {
		return "", errMeta // type.empty? on false
	}
	if s := toS(v); s != "" {
		return s, nil
	}
	return "subagent", nil
}

func (t *Transcript) spawnedBy() (any, error) { return metaField(t.meta, "toolUseId") }

var errMeta = errors.New("an agent's .meta.json is JSON Ruby cannot index")

// metaField is `meta && meta[field]` as Ruby evaluates it on whatever the
// .meta.json held: a Hash's value, a String's substring (String#[]), nil
// and false themselves; any other value raises.
func metaField(meta any, field string) (any, error) {
	switch m := meta.(type) {
	case nil:
		return nil, nil
	case bool:
		if !m {
			return false, nil
		}
	case *rubyish.Hash:
		return m.Value(field), nil
	case string:
		if strings.Contains(m, field) {
			return field, nil
		}
		return nil, nil
	}
	return nil, errMeta
}

func (t *Transcript) commits() bool {
	for _, r := range t.Rows {
		if r.Commits {
			return true
		}
	}
	return false
}

// transcript reads a file once per run (Ruby reads it again each time; the
// rows are the same).
func (e *env) transcript(path, branch string) (*Transcript, error) {
	if t, ok := e.transcripts[path]; ok {
		return t, nil
	}
	t := &Transcript{Path: path}
	if t.subagent() {
		meta, err := e.readMeta(path)
		if err != nil {
			return nil, err
		}
		t.meta = meta
	}
	raw, err := e.sys.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read the transcript (%s)", path)
	}
	for len(raw) > 0 {
		n := bytes.IndexByte(raw, '\n') + 1
		if n == 0 {
			n = len(raw)
		}
		e.ingest(t, rubyish.Scrub(raw[:n]), branch)
		raw = raw[n:]
	}
	e.transcripts[path] = t
	return t, nil
}

func (e *env) readMeta(path string) (any, error) {
	file := strings.TrimSuffix(path, ".jsonl")
	if file != path {
		file += ".meta.json"
	}
	if _, err := e.sys.Stat(file); err != nil {
		return rubyish.NewHash(), nil
	}
	raw, err := e.sys.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("cannot read the agent's meta (%s)", file)
	}
	v, err := rubyish.ParseJSONHash([]byte(rubyish.Scrub(raw)))
	if err != nil {
		return rubyish.NewHash(), nil
	}
	return v, nil
}

func (e *env) ingest(t *Transcript, line, branch string) {
	v, err := rubyish.ParseJSONHash([]byte(line))
	if err != nil {
		return
	}
	data := asHash(v)
	if data == nil {
		return
	}
	message := asHash(data.Value("message"))
	if message == nil {
		message = rubyish.NewHash()
	}
	if text := textOf(message.Value("content")); text != "" && t.brief == nil && isString(data.Value("type"), "user") {
		t.brief = &text
	}
	at, ok := e.parseTime(data.Value("timestamp"))
	if !ok {
		return
	}
	assistant := isString(data.Value("type"), "assistant")
	var usage *rubyish.Hash
	if assistant {
		usage = asHash(message.Value("usage"))
	}
	calls := toolCalls(message)
	row := &Row{Time: at, Branch: data.Value("gitBranch"), Mentions: mentions(line, branch),
		Model: message.Value("model"), Compact: data.Value("isCompactSummary") == true, Assistant: assistant}
	if id := message.Value("id"); truthy(id) {
		row.UsageID = id
	} else {
		row.UsageID = data.Value("uuid")
	}
	if usage != nil {
		tokens := tokensOf(usage)
		row.Usage = &tokens
		row.Advisor = advisorOf(usage)
	}
	for _, call := range calls {
		if id := call.Value("id"); id != nil {
			row.ToolIDs = append(row.ToolIDs, id)
		}
		row.Waits = row.Waits || waits(call)
		row.Commits = row.Commits || bash(call, commitCommandRe)
	}
	if assistant {
		text := firstChars(textOf(message.Value("content")), 400)
		row.Text = &text
	}
	t.Rows = append(t.Rows, row)
}

// parseTime is parse_time: Time.iso8601 of a string, else nothing.
func (e *env) parseTime(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	return ParseISO8601(s, e.local)
}

func tokensOf(usage *rubyish.Hash) Tokens {
	return Tokens{Input: toI(usage.Value("input_tokens")), CacheWrite: toI(usage.Value("cache_creation_input_tokens")),
		CacheRead: toI(usage.Value("cache_read_input_tokens")), Output: toI(usage.Value("output_tokens"))}
}

// advisorOf is advisor: the usage's advisor_message iterations. The
// top-level usage sums the "message" iterations alone, so an advisor
// consultation adds to it rather than repeating part of it.
func advisorOf(usage *rubyish.Hash) []AdvisorUse {
	var out []AdvisorUse
	for _, it := range arrayOf(usage.Value("iterations")) {
		h := asHash(it)
		if h == nil || !isString(h.Value("type"), "advisor_message") {
			continue
		}
		out = append(out, AdvisorUse{Model: toS(h.Value("model")), Tokens: tokensOf(h)})
	}
	return out
}

func toolCalls(message *rubyish.Hash) []*rubyish.Hash {
	var calls []*rubyish.Hash
	for _, block := range arrayOf(message.Value("content")) {
		if h := asHash(block); h != nil && isString(h.Value("type"), "tool_use") {
			calls = append(calls, h)
		}
	}
	return calls
}

// textOf is text_of: a string content itself, else its text blocks joined
// by newlines.
func textOf(content any) string {
	if s, ok := content.(string); ok {
		return s
	}
	var texts []any
	for _, block := range arrayOf(content) {
		if h := asHash(block); h != nil && isString(h.Value("type"), "text") {
			texts = append(texts, h.Value("text"))
		}
	}
	return joinText(texts)
}

func waits(call *rubyish.Hash) bool {
	return isString(call.Value("name"), "ScheduleWakeup") || bash(call, waitCommandRe)
}

func bash(call *rubyish.Hash, re patternMatcher) bool {
	input := asHash(call.Value("input"))
	return isString(call.Value("name"), "Bash") && re(toS(input.Value("command")))
}

type patternMatcher func(string) bool

var (
	waitCommandRe   patternMatcher = func(s string) bool { return matchRuby(waitCommand, s) }
	commitCommandRe patternMatcher = func(s string) bool { return matchRuby(commitCommand, s) }
)

// firstChars is text[0, n]: the first n characters.
func firstChars(s string, n int) string {
	i := 0
	for at := range s {
		if i == n {
			return s[:at]
		}
		i++
	}
	return s
}
