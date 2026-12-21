package rigor

import (
	"fmt"
	"net/url"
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
	for _, line := range yamlLines(text) {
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

var yaml12 = regexp.MustCompile(`^(%YAML[ \t]+)([0-9]+)\.([0-9]+)(?:[ \t\r\n\x{85}\x{2028}\x{2029}]|$)`)

// lineBreaks are the characters libyaml (and yaml.v3) end a line at; "\r\n"
// is one break.
const lineBreaks = "\r\n\u0085\u2028\u2029"

// yamlLines splits text after each line break, as libyaml counts lines.
func yamlLines(text string) []string {
	var lines []string
	start := 0
	for i, r := range text {
		if !strings.ContainsRune(lineBreaks, r) || r == '\r' && strings.HasPrefix(text[i+1:], "\n") {
			continue
		}
		end := i + utf8.RuneLen(r)
		lines = append(lines, text[start:end])
		start = end
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

// documentMarker is "---" or "..." when the line starts with one followed
// by a blank or the line's end.
func documentMarker(line string) string {
	for _, m := range []string{"---", "..."} {
		if rest, ok := strings.CutPrefix(line, m); ok && (rest == "" || strings.ContainsAny(rest[:utf8.RuneLen([]rune(rest)[0])], " \t"+lineBreaks)) {
			return m
		}
	}
	return ""
}

func isBlankOrComment(line string) bool {
	trimmed := strings.TrimLeft(line, " \t"+lineBreaks)
	return trimmed == "" || trimmed[0] == '#'
}

// tabIndented finds a line whose leading white space holds a tab. libyaml
// refuses one at a line's start in block context ("found character that
// cannot start any token"), and yaml.v3 lets some through before a comment;
// this refuses them all, also the ones libyaml takes (inside a flow
// collection or a block scalar).
func tabIndented(text string) (int, bool) {
	for n, line := range yamlLines(text) {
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
	for _, r := range text {
		if !yamlPrintable(r) {
			// libyaml's reader checks the whole input, past the first document.
			return &psychError{msg: "control characters are not allowed", syntax: true}
		}
	}
	if line, ok := tabIndented(text); ok {
		return &psychError{msg: fmt.Sprintf("line %d: found a tab in a line's indentation (flow-tools rigor)", line), syntax: true}
	}
	return nil
}

// yamlPrintable is a character libyaml's reader accepts.
func yamlPrintable(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r <= 0x7E || r == 0x85 ||
		r >= 0xA0 && r <= 0xD7FF || r >= 0xE000 && r <= 0xFFFD || r >= 0x10000 && r <= 0x10FFFF
}

// source is the text yaml.v3 parsed, indexed by its line and column marks.
type source struct {
	text      []rune
	lineStart []int // rune offset of each line, as yaml.v3 numbers lines
}

func newSource(text string) *source {
	src := &source{text: []rune(text)}
	offset := 0
	for _, line := range yamlLines(text) {
		src.lineStart = append(src.lineStart, offset)
		offset += utf8.RuneCountInString(line)
	}
	return src
}

// at is the rune offset of a node's mark, or -1.
func (s *source) at(line, column int) int {
	if line < 1 || line > len(s.lineStart) {
		return -1
	}
	if i := s.lineStart[line-1] + column - 1; i < len(s.text) {
		return i
	}
	return -1
}

func (s *source) blank(i int) bool {
	return i >= len(s.text) || s.text[i] == ' ' || s.text[i] == '\t' || strings.ContainsRune(lineBreaks, s.text[i])
}

// properties reads a node's anchor and tag as written, from its mark, and
// returns the tag ("" without one) and where the content starts: past the
// blanks, line breaks and comments that may follow a property.
func (s *source) properties(i int) (tag string, content int) {
	if i < 0 {
		return "", -1
	}
	for i < len(s.text) && (s.text[i] == '&' || s.text[i] == '!') {
		start := i
		for !s.blank(i) {
			i++
		}
		if s.text[start] == '!' {
			tag = string(s.text[start:i])
		}
		i = s.skipSpace(i)
	}
	return tag, i
}

// skipSpace skips blanks, line breaks and comments.
func (s *source) skipSpace(i int) int {
	for i < len(s.text) {
		switch {
		case s.blank(i):
			i++
		case s.text[i] == '#':
			for i < len(s.text) && !strings.ContainsRune(lineBreaks, s.text[i]) {
				i++
			}
		default:
			return i
		}
	}
	return i
}

// nonSpecific reports whether a written tag is "!", also spelled "!<!>"
// or with the "!" %-escaped inside the brackets, as libyaml decodes it.
func nonSpecific(tag string) bool {
	if tag == "!" {
		return true
	}
	inner, ok := strings.CutPrefix(tag, "!<")
	if inner, ok = strings.CutSuffix(inner, ">"); !ok {
		return false
	}
	decoded, err := url.PathUnescape(inner)
	return err == nil && decoded == "!"
}

// guardNodes refuses what yaml.v3 parsed and libyaml does not, reading the
// properties and quoted scalars from the source:
//   - a plain scalar in a flow collection with ":" before a flow indicator
//     ("[x:]", "[a:, b]"): yaml.v3 keeps the ":", libyaml raises "found
//     unexpected ':'". Such a scalar is the one that ends in ":".
//   - a tag holding a flow indicator ("![a]", "!e!a,b"): libyaml ends the
//     tag there and wants a blank after it (in a flow collection a ","
//     may follow; refused here too).
//   - a double-quoted scalar with the escape "\'", which libyaml does not know.
//
// A scalar tagged with the non-specific "!" (or "!<!>", "!<%21>") gets that tag back:
// yaml.v3 drops it, and Psych resolves the value as if unquoted.
func guardNodes(n *yaml.Node, inFlow bool, src *source) error {
	tag, content := src.properties(src.at(n.Line, n.Column))
	if n.Style&yaml.TaggedStyle != 0 && strings.ContainsAny(n.Tag, "[]{}") ||
		!strings.HasPrefix(tag, "!<") && strings.ContainsAny(tag, ",[]{}") {
		return &psychError{msg: fmt.Sprintf("line %d: did not find expected whitespace or line break", n.Line), syntax: true}
	}
	if n.Kind == yaml.ScalarNode && nonSpecific(tag) {
		n.Tag, n.Style = "!", n.Style|yaml.TaggedStyle
	}
	quoted := yaml.DoubleQuotedStyle | yaml.SingleQuotedStyle | yaml.LiteralStyle | yaml.FoldedStyle
	if n.Kind == yaml.ScalarNode && inFlow && n.Style&quoted == 0 && strings.HasSuffix(n.Value, ":") {
		return &psychError{msg: fmt.Sprintf("line %d: found unexpected ':'", n.Line), syntax: true}
	}
	if n.Kind == yaml.ScalarNode && n.Style&yaml.DoubleQuotedStyle != 0 {
		if content < 0 || content >= len(src.text) || src.text[content] != '"' {
			// The marks and the source disagree: refuse rather than guess.
			return &psychError{msg: fmt.Sprintf("line %d: cannot find this quoted scalar (flow-tools rigor)", n.Line), syntax: true}
		}
		if src.quotedEscape(content, '\'') {
			return &psychError{msg: fmt.Sprintf("line %d: found unknown escape character", n.Line), syntax: true}
		}
	}
	flow := inFlow || n.Style&yaml.FlowStyle != 0 && (n.Kind == yaml.SequenceNode || n.Kind == yaml.MappingNode)
	for _, c := range n.Content {
		if err := guardNodes(c, flow, src); err != nil {
			return err
		}
	}
	return nil
}

// quotedEscape reports whether the double-quoted scalar starting at i holds
// the escape \<esc>.
func (s *source) quotedEscape(i int, esc rune) bool {
	if i < 0 || i >= len(s.text) || s.text[i] != '"' {
		return false
	}
	for i++; i < len(s.text) && s.text[i] != '"'; i++ {
		if s.text[i] == '\\' && i+1 < len(s.text) {
			i++
			if s.text[i] == esc {
				return true
			}
		}
	}
	return false
}
