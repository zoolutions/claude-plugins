package rigor

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// yaml.v3 ports an older libyaml than the one Psych links. These guards
// close the gap where it would load a rigor file Ruby refuses, so the tier
// never drops; each refuses at least what libyaml refuses, sometimes more
// (a documented difference). Where yaml.v3 refuses what libyaml loads, the
// prologue and the later documents are mended here; the rest is documented.

// firstDocument is the text of the first document, the only one Psych
// reads: libyaml stops at the next "---" or "..." line, so a later
// document's syntax error is never seen. A "%YAML 1.2" directive, which
// libyaml accepts and yaml.v3 does not, is read as 1.1, as Psych reads it.
func firstDocument(text string) string {
	var sb strings.Builder
	prologue, started := true, false
	for _, line := range strings.SplitAfter(text, "\n") {
		marker := documentMarker(line)
		switch {
		case prologue && marker == "---":
			prologue, started = false, true
		case prologue && marker == "...":
		case prologue && strings.HasPrefix(line, "%"):
			line = yaml12.ReplaceAllStringFunc(line, func(m string) string {
				v := yaml12.FindStringSubmatch(m)
				if major, err := strconv.Atoi(v[2]); err != nil || major != 1 || len(v[2]) > 9 || len(v[3]) > 9 {
					return m
				}
				if minor, _ := strconv.Atoi(v[3]); minor == 1 || minor == 2 {
					return v[1] + "1.1" + m[len(v[1])+len(v[2])+1+len(v[3]):]
				}
				return m
			})
		case prologue && isBlankOrComment(line):
		case prologue:
			prologue, started = false, true
		case started && marker != "":
			return sb.String()
		}
		sb.WriteString(line)
	}
	return sb.String()
}

var yaml12 = regexp.MustCompile(`^(%YAML[ \t]+)([0-9]+)\.([0-9]+)(?:[ \t\r\n]|$)`)

// documentMarker is "---" or "..." when the line starts with one followed
// by a blank or the line's end.
func documentMarker(line string) string {
	for _, m := range []string{"---", "..."} {
		if rest, ok := strings.CutPrefix(line, m); ok && (rest == "" || strings.ContainsRune(" \t\r\n", rune(rest[0]))) {
			return m
		}
	}
	return ""
}

func isBlankOrComment(line string) bool {
	trimmed := strings.TrimLeft(line, " \t\r\n")
	return trimmed == "" || trimmed[0] == '#'
}

// tabIndented finds a line whose leading white space holds a tab. libyaml
// refuses one at a line's start in block context ("found character that
// cannot start any token"), and yaml.v3 lets some through before a comment;
// this refuses them all, also the ones libyaml takes (inside a flow
// collection or a block scalar).
func tabIndented(text string) (int, bool) {
	for n, line := range strings.Split(text, "\n") {
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if strings.Contains(indent, "\t") {
			return n + 1, true
		}
	}
	return 0, false
}

// guardText refuses what libyaml refuses before yaml.v3 reads the text.
func guardText(text string) error {
	if !utf8.ValidString(text) {
		// A UTF-16 or UTF-32 file too: yaml.v3 decodes it, Psych reads UTF-8.
		return &psychError{msg: "invalid leading UTF-8 octet", syntax: true}
	}
	if line, ok := tabIndented(text); ok {
		return &psychError{msg: fmt.Sprintf("line %d: found a tab in a line's indentation (flow-tools rigor)", line), syntax: true}
	}
	return nil
}

// guardNodes refuses what yaml.v3 parsed and libyaml does not:
//   - a plain scalar in a flow collection with ":" before a flow indicator
//     ("[x:]", "[a:, b]"): yaml.v3 keeps the ":", libyaml raises "found
//     unexpected ':'". Such a scalar is the one that ends in ":".
//   - a tag holding a flow indicator ("![a]", "!t,b x"): libyaml ends the
//     tag there and wants a blank after it.
//   - a double-quoted scalar with the escape "\'", which libyaml does not know.
func guardNodes(n *yaml.Node, inFlow bool, lines []string) error {
	if n.Style&yaml.TaggedStyle != 0 {
		indicators := "[]{}"
		if strings.HasPrefix(n.Tag, "!") {
			indicators = ",[]{}"
		}
		if strings.ContainsAny(n.Tag, indicators) {
			return &psychError{msg: fmt.Sprintf("line %d: did not find expected whitespace or line break", n.Line), syntax: true}
		}
	}
	quoted := yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle | yaml.LiteralStyle | yaml.FoldedStyle
	if n.Kind == yaml.ScalarNode && inFlow && n.Style&quoted == 0 && strings.HasSuffix(n.Value, ":") {
		return &psychError{msg: fmt.Sprintf("line %d: found unexpected ':'", n.Line), syntax: true}
	}
	if n.Kind == yaml.ScalarNode && n.Style&yaml.DoubleQuotedStyle != 0 && quotedEscape(lines, n.Line, n.Column, '\'') {
		return &psychError{msg: fmt.Sprintf("line %d: found unknown escape character", n.Line), syntax: true}
	}
	flow := inFlow || n.Style&yaml.FlowStyle != 0 && (n.Kind == yaml.SequenceNode || n.Kind == yaml.MappingNode)
	for _, c := range n.Content {
		if err := guardNodes(c, flow, lines); err != nil {
			return err
		}
	}
	return nil
}

// quotedEscape reports whether the double-quoted scalar at line:column (a
// node's start, its tag or anchor first) holds the escape \<esc>.
func quotedEscape(lines []string, line, column int, esc rune) bool {
	if line < 1 || line > len(lines) {
		return false
	}
	text := []rune(strings.Join(lines[line-1:], "\n"))
	i := column - 1
	for i < len(text) && text[i] != '"' {
		i++
	}
	for i++; i < len(text) && text[i] != '"'; i++ {
		if text[i] == '\\' && i+1 < len(text) {
			i++
			if text[i] == esc {
				return true
			}
		}
	}
	return false
}
