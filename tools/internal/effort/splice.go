package effort

import (
	"regexp"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// The PR body's section: its heading, the markers around it and the data
// comment inside.
const (
	Heading    = "## Effort & cost"
	StartMark  = "<!-- flow:effort:start -->"
	EndMark    = "<!-- flow:effort:end -->"
	dataPrefix = "<!-- flow:effort "
)

// insertBefore is INSERT_BEFORE: where a new section goes, first pattern
// that matches anywhere wins; otherwise at the end.
var insertBefore = []*regexp.Regexp{
	regexp.MustCompile(`(?m)^## Deviations & judgment calls`),
	regexp.MustCompile(`(?m)^https://claude\.ai/code/session_`),
	regexp.MustCompile(`(?m)^<!-- This is an auto-generated`),
}

var (
	markedRe      = regexp.MustCompile(`(?s)` + regexp.QuoteMeta(StartMark) + `.*?` + regexp.QuoteMeta(EndMark))
	nextSectionRe = regexp.MustCompile(`(?m)^## `)
	dataRe        = regexp.MustCompile(`(?s)` + regexp.QuoteMeta(dataPrefix) + `(\{.*?\}) -->`)
	trailingWs    = rubyish.StripChars
)

// dataComment is data_comment: the report as one JSON line in an HTML
// comment, every ">" escaped so the comment cannot close early.
func dataComment(data *rubyish.Hash) (string, error) {
	text, err := rubyish.GenerateJSON(data)
	if err != nil {
		return "", err
	}
	return dataPrefix + strings.ReplaceAll(text, ">", `\u003e`) + " -->", nil
}

// readData is read_data: the report a body's data comment carries, nil
// when it has none or it is no JSON.
func readData(text any) (*rubyish.Hash, error) {
	m := dataRe.FindStringSubmatch(toS(text))
	if m == nil {
		return nil, nil
	}
	v, err := rubyish.ParseJSONHash([]byte(m[1]))
	if err != nil {
		return nil, nil
	}
	return asHash(v), nil
}

// Splice is splice: the body with the section in it, replaced between the
// markers when they are there (prose around it stays), else inserted under
// its heading.
func Splice(body any, section string) string {
	text := toS(body)
	if loc := markedRe.FindStringIndex(text); loc != nil {
		return text[:loc[0]] + section + text[loc[1]:]
	}
	// The end marker was lost (a hand edit): replace up to the next section.
	if start := strings.Index(text, StartMark); start >= 0 {
		rest := text[start:]
		stop := -1
		for _, re := range append([]*regexp.Regexp{nextSectionRe}, insertBefore...) {
			if loc := re.FindStringIndex(rest); loc != nil && (stop < 0 || loc[0] < stop) {
				stop = loc[0]
			}
		}
		if stop >= 0 {
			return text[:start] + section + "\n\n" + rest[stop:]
		}
		return text[:start] + section + "\n"
	}
	block := Heading + "\n\n" + section
	for _, re := range insertBefore {
		if loc := re.FindStringIndex(text); loc != nil {
			return text[:loc[0]] + block + "\n\n" + text[loc[0]:]
		}
	}
	return strings.TrimRight(text, trailingWs) + "\n\n" + block + "\n"
}
