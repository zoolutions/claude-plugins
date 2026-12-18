package rigor

import (
	"errors"
	"io"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyre"
)

// psychError is a Psych::Exception: rigor wraps its message in a
// ConfigError. syntax marks a parse error, whose text is libyaml's as
// yaml.v3 words it, not Psych's (a documented difference).
type psychError struct {
	msg    string
	syntax bool
}

func (e *psychError) Error() string { return e.msg }

const aliasesNotEnabled = "Alias parsing was not enabled. To enable it, pass `aliases: true` to `Psych::load` or `Psych::safe_load`."

func disallowed(class string) error {
	return &psychError{msg: "Tried to load unspecified class: " + class}
}

// rubyError is an exception that is no Psych::Exception (Float("abc")'s
// ArgumentError): rigor does not wrap it, so its message is the fallback's.
type rubyError struct{ msg string }

func (e *rubyError) Error() string { return e.msg }

// unsupportedTag is a tag Psych loads into a Ruby object this port does not
// model (!!binary, !omap, !ruby/encoding): a ConfigError, so critical.
func unsupportedTag(tag string) error {
	return &psychError{msg: "unsupported YAML tag " + tag + " (flow-tools rigor)"}
}

// safeLoad is YAML.safe_load(text, permitted_classes: [], aliases: false)
// with Psych 5.2 (Ruby 3.4's): the first document, no aliases, no Ruby
// classes beyond the core ones, scalars resolved by Psych's ScalarScanner.
func safeLoad(text string) (value, error) {
	if err := guardText(text); err != nil {
		return nil, err
	}
	// Psych counts a leading BOM as a column: "\uFEFFa: 1\nb: 2" is {"a" => 1}.
	if rest, ok := strings.CutPrefix(text, "\uFEFF"); ok {
		text = " " + rest
	}
	text = firstDocument(text)
	var doc yaml.Node
	err := yaml.NewDecoder(strings.NewReader(text)).Decode(&doc)
	switch {
	case errors.Is(err, io.EOF):
		return nil, nil
	case err != nil:
		if strings.Contains(err.Error(), "unknown anchor") {
			return nil, &psychError{msg: aliasesNotEnabled}
		}
		return nil, &psychError{msg: strings.TrimPrefix(err.Error(), "yaml: "), syntax: true}
	}
	if len(doc.Content) == 0 {
		return nil, nil
	}
	if err := guardNodes(doc.Content[0], false, strings.Split(text, "\n")); err != nil {
		return nil, err
	}
	return visit(doc.Content[0])
}

func explicitTag(n *yaml.Node) string {
	if n.Style&yaml.TaggedStyle == 0 {
		return ""
	}
	return longTag(n.Tag)
}

// longTag spells a yaml.v3 tag as libyaml hands it to Psych.
func longTag(tag string) string {
	if rest, ok := strings.CutPrefix(tag, "!!"); ok {
		return "tag:yaml.org,2002:" + rest
	}
	return tag
}

var (
	rubyStrTag = regexp.MustCompile(`^!(?:str|ruby/string)(?::(.*))?$`)
	rubySymTag = regexp.MustCompile(`^!ruby/sym(bol)?:?(.*)?$`)
	rubyObjTag = regexp.MustCompile(`^!ruby/`)
	// A mapping tagged !ruby/object:Foo (or struct, exception) names the class
	// Psych would load: DisallowedClass under safe_load.
	rubyClassTag = regexp.MustCompile(`^!ruby/(object|struct|exception):?(.*)$`)
	rubySeqTag   = regexp.MustCompile(`^!(?:seq|ruby/array):(.*)$`)
	rubyMapTag   = regexp.MustCompile(`^!map:(.*)$|^!ruby/hash:(.*)$`)
)

func visit(n *yaml.Node) (value, error) {
	switch n.Kind {
	case yaml.AliasNode:
		return nil, &psychError{msg: aliasesNotEnabled}
	case yaml.ScalarNode:
		return scalar(n)
	case yaml.SequenceNode:
		switch tag := explicitTag(n); {
		case tag == "!omap" || tag == "tag:yaml.org,2002:omap":
			return nil, unsupportedTag(tag)
		case rubySeqTag.MatchString(tag):
			return nil, disallowed(rubySeqTag.FindStringSubmatch(tag)[1])
		}
		list := []any{}
		for _, c := range n.Content {
			v, err := visit(c)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return list, nil
	case yaml.MappingNode:
		switch tag := explicitTag(n); {
		case tag == "!set" || tag == "tag:yaml.org,2002:set":
			return nil, disallowed("Psych::Set")
		case rubyMapTag.MatchString(tag):
			m := rubyMapTag.FindStringSubmatch(tag)
			return nil, disallowed(m[1] + m[2])
		case rubyClassTag.MatchString(tag):
			m := rubyClassTag.FindStringSubmatch(tag)
			if m[2] == "" {
				m[2] = map[string]string{"object": "Object", "exception": "Exception", "struct": "Struct"}[m[1]]
			}
			return nil, disallowed(m[2])
		case rubyStrTag.MatchString(tag) || tag == "tag:yaml.org,2002:str":
			return strMapping(n, tag)
		case tag == "!omap" || tag == "tag:yaml.org,2002:omap" || rubyObjTag.MatchString(tag):
			return nil, unsupportedTag(tag)
		}
		return reviveHash(n)
	}
	return nil, &psychError{msg: "unexpected YAML node", syntax: true}
}

// strMapping is a mapping tagged !!str: Psych makes the "str" key's value
// the string and sets each other key as an instance variable on it. With
// no other key that is the value (nil without "str"); with others it is a
// FrozenError on nil or an integer, or a string with instance variables,
// which this port does not model.
func strMapping(n *yaml.Node, tag string) (value, error) {
	if m := rubyStrTag.FindStringSubmatch(tag); m != nil && m[1] != "" {
		return nil, disallowed(m[1])
	}
	var str value
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, err := visit(n.Content[i])
		if err != nil {
			return nil, err
		}
		val, err := visit(n.Content[i+1])
		if err != nil {
			return nil, err
		}
		if key != "str" {
			return nil, unsupportedTag(tag + " mapping with keys besides str")
		}
		str = val
	}
	return str, nil
}

// reviveHash is Psych's revive_hash: keys and values in order, "<<" merges
// a mapping (or each of a list of mappings) unless the key is tagged !!str.
func reviveHash(n *yaml.Node) (value, error) {
	h := newHash()
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		key, err := visit(k)
		if err != nil {
			return nil, err
		}
		val, err := visit(v)
		if err != nil {
			return nil, err
		}
		if s, ok := key.(string); ok && s == "<<" && explicitTag(k) != "tag:yaml.org,2002:str" {
			switch v.Kind {
			case yaml.MappingNode:
				if m, ok := val.(*hash); ok {
					h.merge(m)
					continue
				}
			case yaml.SequenceNode:
				merged, ok := newHash(), true
				list, _ := val.([]any)
				for j := len(list) - 1; j >= 0 && ok; j-- {
					m, isHash := list[j].(*hash)
					if ok = isHash; ok {
						merged.merge(m)
					}
				}
				if ok {
					h.merge(merged)
					continue
				}
			}
		}
		h.set(key, val)
	}
	return h, nil
}

// scalar is Psych's deserialize: an untagged quoted or block scalar is a
// string, an untagged plain one is tokenized, a tagged one (quoted or not)
// is resolved by its tag.
func scalar(n *yaml.Node) (value, error) {
	tag := explicitTag(n)
	switch {
	case tag == "" && n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return n.Value, nil
	case tag == "":
		return tokenize(n.Value)
	case tag == "!binary" || tag == "tag:yaml.org,2002:binary" || tag == "!ruby/encoding":
		return nil, unsupportedTag(tag)
	case rubyStrTag.MatchString(tag) || tag == "tag:yaml.org,2002:str":
		if m := rubyStrTag.FindStringSubmatch(tag); m != nil && m[1] != "" {
			return nil, disallowed(m[1])
		}
		return n.Value, nil
	case tag == "!ruby/object:BigDecimal":
		return nil, disallowed("BigDecimal")
	case tag == "!ruby/object:DateTime":
		return nil, disallowed("DateTime")
	case tag == "!ruby/object:Complex":
		return nil, disallowed("Complex")
	case tag == "!ruby/object:Rational":
		return nil, disallowed("Rational")
	case tag == "!ruby/class" || tag == "!ruby/module":
		if n.Value == "" {
			return nil, nil
		}
		return nil, disallowed(n.Value)
	case tag == "tag:yaml.org,2002:float" || tag == "!float":
		v, err := tokenize(n.Value)
		if err != nil {
			return nil, err
		}
		return toFloat(v)
	case tag == "!ruby/regexp":
		return nil, disallowed("Regexp")
	case tag == "!ruby/range":
		return nil, disallowed("Range")
	case rubySymTag.MatchString(tag):
		return nil, disallowed("Symbol")
	}
	return tokenize(n.Value)
}

// toFloat is Kernel#Float on what tokenize returned.
func toFloat(v value) (value, error) {
	switch v := v.(type) {
	case float64:
		return v, nil
	case *big.Int:
		f, _ := new(big.Float).SetInt(v).Float64()
		return f, nil
	case string:
		if f, ok := rubyFloat(v); ok {
			return f, nil
		}
		return nil, &rubyError{"invalid value for Float(): " + inspectString(v)}
	case nil:
		return nil, &rubyError{"can't convert nil into Float"}
	case bool:
		return nil, &rubyError{"can't convert " + strconv.FormatBool(v) + " into Float"}
	}
	return nil, &rubyError{"can't convert into Float"}
}

// The ScalarScanner's patterns. ^ and $ are line anchors in Ruby; \s is
// ASCII and has \v; [[:alpha:]] is Unicode (rubyre's table, by hand below).
var (
	ssFloat    = regexp.MustCompile(`(?m)^(?:[-+]?([0-9][0-9_,]*)?\.[0-9]*([eE][-+][0-9]+)?)$`)
	ssIntLeg   = regexp.MustCompile(`(?m)^(?:[-+]?0b[_,]*[0-1][0-1_,]*|[-+]?0[_,]*[0-7][0-7_,]*|[-+]?(?:0|[1-9](?:[0-9]|,[0-9]|_[0-9])*)|[-+]?0x[_,]*[0-9a-fA-F][0-9a-fA-F_,]*)$`)
	ssTime     = regexp.MustCompile(`(?m)^-?[0-9]{4}-[0-9]{1,2}-[0-9]{1,2}(?:[Tt]|[ \t\n\v\f\r]+)[0-9]{1,2}:[0-9][0-9]:[0-9][0-9](?:\.[0-9]*)?(?:[ \t\n\v\f\r]*(?:Z|[-+][0-9]{1,2}:?(?:[0-9][0-9])?))?$`)
	ssDate     = regexp.MustCompile(`(?m)^[0-9]{4}-(?:1[012]|0[0-9]|[0-9])-(?:[12][0-9]|3[01]|0[0-9]|[0-9])$`)
	ssPosInf   = regexp.MustCompile(`(?mi)^\+?\.inf$`)
	ssNegInf   = regexp.MustCompile(`(?mi)^-\.inf$`)
	ssNaN      = regexp.MustCompile(`(?mi)^\.nan$`)
	ssSymbol   = regexp.MustCompile(`(?m)^:.`)
	ssSexInt   = regexp.MustCompile(`(?m)^[-+]?[0-9][0-9_]*(:[0-5]?[0-9]){1,2}$`)
	ssSexFlt   = regexp.MustCompile(`(?m)^[-+]?[0-9][0-9_]*(:[0-5]?[0-9]){1,2}\.[0-9_]*$`)
	ssNull     = regexp.MustCompile(`(?mi)^null$`)
	ssTrue     = regexp.MustCompile(`(?mi)^(yes|true|on)$`)
	ssFalse    = regexp.MustCompile(`(?mi)^(no|false|off)$`)
	ssLoneDot  = regexp.MustCompile(`\A[-+]?\.(?:\n?\z)`)
	ssFloatDot = regexp.MustCompile(`\.([Ee]|$)`)
)

// tokenize is Psych::ScalarScanner#tokenize with strict_integer: false.
func tokenize(s string) (value, error) {
	if s == "" {
		return nil, nil
	}
	if stringish(s) || strings.Contains(s, "\n") {
		if utf8.RuneCountInString(s) > 5 {
			return s, nil
		}
		switch {
		case lineStartsOutside(s):
			return s, nil
		case s == "~" || ssNull.MatchString(s):
			return nil, nil
		case ssTrue.MatchString(s):
			return true, nil
		case ssFalse.MatchString(s):
			return false, nil
		}
		return s, nil
	}
	switch {
	case ssTime.MatchString(s):
		return nil, disallowed("Time")
	case ssDate.MatchString(s):
		return nil, disallowed("Date")
	case ssPosInf.MatchString(s):
		return math.Inf(1), nil
	case ssNegInf.MatchString(s):
		return math.Inf(-1), nil
	case ssNaN.MatchString(s):
		return math.NaN(), nil
	case ssSymbol.MatchString(s):
		return nil, disallowed("Symbol")
	case ssSexInt.MatchString(s):
		total := new(big.Int)
		parts := strings.Split(s, ":")
		for e, part := range parts {
			n := rubyToI(part)
			n.Mul(n, new(big.Int).Exp(big.NewInt(60), big.NewInt(int64(abs(e-2))), nil))
			total.Add(total, n)
		}
		return total, nil
	case ssSexFlt.MatchString(s):
		total := 0.0
		for e, part := range strings.Split(s, ":") {
			total += rubyToF(part) * math.Pow(60, float64(abs(e-2)))
		}
		return total, nil
	case ssFloat.MatchString(s):
		if ssLoneDot.MatchString(s) {
			return s, nil
		}
		clean := ssFloatDot.ReplaceAllString(strings.NewReplacer(",", "", "_", "").Replace(s), "$1")
		if f, ok := rubyFloat(clean); ok {
			return f, nil
		}
		return nil, &rubyError{"invalid value for Float(): " + inspectString(clean)}
	case ssIntLeg.MatchString(s):
		return rubyInteger(strings.NewReplacer(",", "", "_", "").Replace(s))
	}
	return s, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// stringish is %r{^[^\d.:-]?[[:alpha:]_\s!@#$%\^&*(){}<>|/\\~;=]+} matching
// at the start of some line.
func stringish(s string) bool {
	for _, line := range strings.SplitAfter(s, "\n") {
		if stringishLine(line) {
			return true
		}
	}
	return false
}

func stringishLine(line string) bool {
	in := func(r rune) bool {
		return strings.ContainsRune("_ \t\n\v\f\r!@#$%^&*(){}<>|/\\~;=", r) || rubyre.IsAlpha(r)
	}
	r, n := utf8.DecodeRuneInString(line)
	if n == 0 {
		return false
	}
	if in(r) {
		return true
	}
	// The optional first character: anything but a digit, '.', ':' or '-'.
	if r >= '0' && r <= '9' || r == '.' || r == ':' || r == '-' {
		return false
	}
	r2, n2 := utf8.DecodeRuneInString(line[n:])
	return n2 > 0 && in(r2)
}

// lineStartsOutside is /^[^ytonf~]/i: some line starts with another character.
func lineStartsOutside(s string) bool {
	for i, line := range strings.SplitAfter(s, "\n") {
		if line == "" && i > 0 {
			continue
		}
		r, n := utf8.DecodeRuneInString(line)
		if n == 0 {
			continue
		}
		if !strings.ContainsRune("ytonfYTONF~", r) {
			return true
		}
	}
	return false
}

// rubyInteger is Integer() on what INTEGER_LEGACY let through.
func rubyInteger(s string) (value, error) {
	neg := strings.HasPrefix(s, "-")
	body := strings.TrimLeft(s, "+-")
	base := 10
	switch {
	case strings.HasPrefix(body, "0b"):
		base, body = 2, body[2:]
	case strings.HasPrefix(body, "0x"):
		base, body = 16, body[2:]
	case len(body) > 1 && body[0] == '0':
		base, body = 8, body[1:]
	}
	v, ok := new(big.Int).SetString(body, base)
	if !ok {
		return nil, &rubyError{"invalid value for Integer(): " + inspectString(s)}
	}
	if neg {
		v.Neg(v)
	}
	return v, nil
}

// rubyToI is String#to_i: an optional sign and the leading digits, single
// underscores between them.
func rubyToI(s string) *big.Int {
	sign, digits := numberPrefix(s)
	v, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		v = new(big.Int)
	}
	if sign == "-" {
		v.Neg(v)
	}
	return v
}

// rubyToF is String#to_f on the parts the sexagesimal pattern lets
// through: a sign, digits and a fraction, single underscores between digits.
func rubyToF(s string) float64 {
	sign, digits := numberPrefix(s)
	rest := s[len(sign):]
	for n := 0; n < len(digits); rest = rest[1:] {
		if rest[0] != '_' {
			n++
		}
	}
	text := digits
	if strings.HasPrefix(rest, ".") {
		if _, frac := numberPrefix(rest[1:]); frac != "" && rest[1] >= '0' && rest[1] <= '9' {
			text += "." + frac
		}
	}
	if text == "" {
		return 0
	}
	f, _ := strconv.ParseFloat(sign+text, 64)
	return f
}

// numberPrefix is the sign and the leading digits of s, single underscores
// between digits dropped.
func numberPrefix(s string) (sign, digits string) {
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		sign, s = s[:1], s[1:]
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			b.WriteByte(c)
			continue
		}
		if c == '_' && b.Len() > 0 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' {
			continue
		}
		break
	}
	return sign, b.String()
}

// rubyFloat is Kernel#Float(string) for what the FLOAT pattern let
// through: an optional sign, digits, an optional fraction, an optional
// exponent; at least one digit.
func rubyFloat(s string) (float64, bool) {
	if !floatSyntax.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, false
	}
	return f, true
}

var floatSyntax = regexp.MustCompile(`^[-+]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][-+]?[0-9]+)?$`)
