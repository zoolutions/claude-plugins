package cleanup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/zoolutions/claude-plugins/tools/internal/machine"
)

var classes = []string{"safe", "ask", "keep", "gone", "unregistered"}

func sortItems(items []*item) {
	slices.SortStableFunc(items, func(a, b *item) int {
		if d := slices.Index(classes, a.Class) - slices.Index(classes, b.Class); d != 0 {
			return d
		}
		return strings.Compare(a.Path, b.Path)
	})
}

// visible keeps a name with a newline or an escape on its own line.
func visible(text string) string {
	if strings.IndexFunc(text, func(r rune) bool { return !unicode.IsPrint(r) }) < 0 {
		return text
	}
	quoted := strconv.Quote(text)
	return strings.ReplaceAll(quoted[1:len(quoted)-1], `\"`, `"`)
}

var plainWord = regexp.MustCompile(`\A[A-Za-z0-9_./-]+\z`)

// shellQuote is text as one word of a command a person may paste.
func shellQuote(text string) string {
	if plainWord.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

func sizeText(kb *int64) string {
	switch {
	case kb == nil:
		return "-"
	case *kb >= 1<<20:
		return fmt.Sprintf("%.1fG", float64(*kb)/(1<<20))
	case *kb >= 1<<10:
		return fmt.Sprintf("%dM", *kb>>10)
	}
	return fmt.Sprintf("%dK", *kb)
}

func idleText(seconds *int64) string {
	if seconds == nil {
		return "-"
	}
	return machine.Age(*seconds)
}

func formatText(items []*item) string {
	if len(items) == 0 {
		return "no worktrees\n"
	}
	idleWidth, sizeWidth, pathWidth := 0, 0, 0
	for _, it := range items {
		idleWidth = max(idleWidth, len(idleText(it.Idle)))
		sizeWidth = max(sizeWidth, len(sizeText(it.SizeKB)))
		pathWidth = max(pathWidth, len([]rune(visible(it.Path))))
	}
	count := map[string]int{}
	var b strings.Builder
	for _, it := range items {
		count[it.Class]++
		token := it.Token
		if token == "" {
			token = "-"
		}
		lead := fmt.Sprintf("%-4s  %-12s  ", it.Class, token)
		if it.Class == "unregistered" {
			lead = fmt.Sprintf("%-20s", it.Class)
		}
		reasons, note := it.Reasons, ""
		if it.Class == "gone" && len(reasons) > 1 {
			reasons, note = reasons[:1], reasons[1]
		}
		fmt.Fprintf(&b, "%s%-*s  %-*s  %-*s%s\n", lead, idleWidth, idleText(it.Idle), sizeWidth, sizeText(it.SizeKB), pathWidth+3, visible(it.Path),
			visible(strings.Join(reasons, "; ")))
		if note != "" {
			b.WriteString("      " + note + "\n")
		}
	}
	fmt.Fprintf(&b, "%d safe · %d to ask · %d kept · %d gone · %d unregistered\n",
		count["safe"], count["ask"], count["keep"], count["gone"], count["unregistered"])
	b.WriteString("other users' sessions are not visible to this check\n")
	return b.String()
}

type jsonItem struct {
	Class   string     `json:"class"`
	Token   *string    `json:"token"`
	Reasons []string   `json:"reasons"`
	Repo    string     `json:"repo"`
	Path    string     `json:"path"`
	Branch  *string    `json:"branch"`
	Head    *string    `json:"head"`
	PR      *prInfo    `json:"pr"`
	Idle    *int64     `json:"idle_seconds"`
	SizeKB  *int64     `json:"size_kb"`
	Ignored []jsonFile `json:"ignored"`
	Setup   *string    `json:"setup"`
}

type jsonFile struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Mtime string `json:"mtime"`
}

func formatJSON(items []*item) string {
	list := []jsonItem{}
	for _, it := range items {
		j := jsonItem{Class: it.Class, Reasons: it.Reasons, Repo: it.Repo, Path: it.Path, Branch: it.Branch, Head: it.Head,
			PR: it.PR, Idle: it.Idle, SizeKB: it.SizeKB, Ignored: []jsonFile{}, Setup: it.Setup}
		if it.Token != "" {
			j.Token = &it.Token
		}
		if j.Reasons == nil {
			j.Reasons = []string{}
		}
		for _, f := range it.Ignored {
			j.Ignored = append(j.Ignored, jsonFile{f.Path, f.Size, f.Mtime.UTC().Format(time.RFC3339)})
		}
		list = append(list, j)
	}
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(list); err != nil {
		panic(err) // strings and numbers always encode
	}
	return b.String()
}
