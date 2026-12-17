package budget

import (
	"encoding/json"
	"fmt"
	"math/big"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/effort"
	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// IssueText is issue_text: the issue's estimate as /flow:effort finds it,
// its latest comment whose table parses, else its body ("" when the body is
// no string). repo, when not nil, is passed as -R even when empty, as the
// script does. read is false when gh fails or prints no JSON. err is where
// the script raises instead (valid JSON it cannot index, such as null or an
// array): main then warns and prints no line at all.
func IssueText(system sys.System, issue *big.Int, repo *string) (text string, read bool, err error) {
	argv := []string{"gh", "issue", "view", issue.String(), "--json", "body,comments"}
	if repo != nil {
		argv = append(argv, "-R", *repo)
	}
	result := system.Run(sys.RunOpts{Argv: argv})
	if !result.OK() {
		return "", false, nil
	}
	data, perr := rubyish.ParseJSON([]byte(rubyish.Scrub(result.Stdout)))
	if perr != nil {
		return "", false, nil
	}
	issueData, isObject := data.(map[string]any)
	if !isObject {
		return indexOther(data)
	}
	comments, err := asArray(issueData["comments"])
	if err != nil {
		return "", false, err
	}
	chosen, found := "", false
	for _, c := range comments {
		body, err := bodyOf(c)
		if err != nil {
			return "", false, err
		}
		if _, ok := effort.ParseEstimate(body); ok {
			chosen, found = body, true
		}
	}
	if found {
		return chosen, true, nil
	}
	body, _ := issueData["body"].(string)
	return body, true, nil
}

// asArray is Array(value): nil is empty, an array itself, a hash its
// [key, value] pairs (each of which then fails c["body"]), anything else a
// one-element array.
func asArray(value any) ([]any, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case []any:
		return v, nil
	case map[string]any:
		if len(v) > 0 {
			return nil, fmt.Errorf("comments is an object: no implicit conversion of String into Integer")
		}
		return nil, nil
	}
	return []any{value}, nil
}

// bodyOf is c["body"].to_s for one comment. A non-string body can hold no
// table, so it is "".
func bodyOf(c any) (string, error) {
	switch v := c.(type) {
	case map[string]any:
		s, _ := v["body"].(string)
		return s, nil
	case string: // String#[] looks for the substring
		if strings.Contains(v, "body") {
			return "body", nil
		}
		return "", nil
	}
	return "", notIndexable(c)
}

// indexOther is data["comments"] and data["body"] on JSON that is no object.
func indexOther(data any) (string, bool, error) {
	if s, ok := data.(string); ok { // "…body…"["comments"] is nil, ["body"] the substring
		if strings.Contains(s, "body") {
			return "body", true, nil
		}
		return "", true, nil
	}
	return "", false, notIndexable(data)
}

// notIndexable is the error Ruby raises for value["key"]: NoMethodError on
// nil, true, false and a Float, TypeError on an Integer and an Array.
func notIndexable(value any) error {
	switch v := value.(type) {
	case json.Number:
		if strings.ContainsAny(string(v), ".eE") {
			return fmt.Errorf("NoMethodError: undefined method '[]' for an instance of Float")
		}
	case nil, bool:
		return fmt.Errorf("NoMethodError: undefined method '[]' for %v", value)
	}
	return fmt.Errorf("TypeError: no implicit conversion of String into Integer")
}
