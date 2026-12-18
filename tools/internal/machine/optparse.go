package machine

// optparse.go is the part of Ruby's OptionParser that machine.rb's two
// parsers use: long switches with and without an argument, the Float,
// Integer and Array acceptors, completion of abbreviations, short words
// completed from the long names, "--", and the built-ins (--help,
// --version, --*-completion-bash/zsh). What it does not reproduce is listed
// in the package's parity notes (doc.go).

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

type argKind int

const (
	noArg argKind = iota
	requiredArg
	optionalArg
)

type acceptor int

const (
	acceptString acceptor = iota
	acceptArray
	acceptFloat
	acceptInteger
)

// switchSpec is one `o.on("--name ARG", Type)`.
type switchSpec struct {
	name   string
	arg    string // the placeholder --help shows
	kind   argKind
	accept acceptor
}

// parseError is an OptionParser::ParseError or an ArgumentError a callback
// raised: machine.rb prints it with the usage and exits 2.
type parseError struct{ msg string }

func (e *parseError) Error() string { return e.msg }

// exitError is a built-in that prints and exits: --help (0),
// --version (1), the completion helpers (0).
type exitError struct {
	code           int
	stdout, stderr string
}

func (e *exitError) Error() string { return "exit " + strconv.Itoa(e.code) }

// optValue is a parsed argument: the string as given, or what the acceptor
// made of it.
type optValue struct {
	str   string
	list  []*string // Array: nil for an empty element
	float float64
	int   int64
}

// optParser is one OptionParser with its declared switches, in order.
type optParser struct {
	switches []switchSpec
	// set receives each switch as it is parsed; an error it returns is
	// the callback's ArgumentError.
	set func(name string, v optValue) error
}

type swRef struct {
	spec     switchSpec
	officium string // "" for a declared switch
}

var officious = []switchSpec{
	{name: "help", kind: noArg},
	{name: "*-completion-bash", kind: requiredArg},
	{name: "*-completion-zsh", kind: optionalArg},
	{name: "version", kind: optionalArg},
}

// completionRe is OptionParser::Completion.regexp: the key quoted, each run
// of word characters followed by \w*, anchored at the start only.
func completionRe(key string, icase bool) *regexp.Regexp {
	var b strings.Builder
	b.WriteString(`\A`)
	if icase {
		b.WriteString(`(?i)`)
	}
	for i := 0; i < len(key); {
		if !isWordByte(key[i]) {
			b.WriteString(regexp.QuoteMeta(key[i : i+1]))
			i++
			continue
		}
		j := i
		for j < len(key) && isWordByte(key[j]) {
			j++
		}
		b.WriteString(regexp.QuoteMeta(key[i:j]) + `\w*`)
		i = j
	}
	return regexp.MustCompile(b.String())
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// lists is the search order: the declared switches, then the built-ins.
func (p *optParser) lists() [][]swRef {
	declared := make([]swRef, len(p.switches))
	for i, s := range p.switches {
		declared[i] = swRef{spec: s}
	}
	builtin := make([]swRef, len(officious))
	for i, s := range officious {
		builtin[i] = swRef{spec: s, officium: s.name}
	}
	return [][]swRef{declared, builtin}
}

// complete is OptionParser#complete for a long name: an exact name in any
// list first, then list by list the names the completion pattern matches;
// one, or a shortest one every other starts with, wins.
func (p *optParser) complete(name string, icase bool) (swRef, error) {
	lists := p.lists()
	for _, list := range lists {
		for _, sw := range list {
			if sw.spec.name == name {
				return sw, nil
			}
		}
	}
	re := completionRe(name, icase)
	for _, list := range lists {
		var hits []swRef
		for _, sw := range list {
			if re.MatchString(sw.spec.name) {
				hits = append(hits, sw)
			}
		}
		if len(hits) == 0 {
			continue
		}
		canon := hits[0]
		for _, h := range hits[1:] {
			if len(h.spec.name) < len(canon.spec.name) {
				canon = h
			}
		}
		for _, h := range hits {
			if !strings.HasPrefix(h.spec.name, canon.spec.name) {
				return swRef{}, errAmbiguous
			}
		}
		return canon, nil
	}
	return swRef{}, errInvalid
}

var (
	errAmbiguous = errors.New("ambiguous option")
	errInvalid   = errors.New("invalid option")
)

var (
	floatRe   = regexp.MustCompile(`(?i)\A[-+]?(?:\d+(?:_\d+)*(?:\.(?:\d+(?:_\d+)*)?)?|\.\d+(?:_\d+)*)(?:E[-+]?\d+(?:_\d+)*)?\z`)
	integerRe = regexp.MustCompile(`(?i)\A[-+]?(?:0(?:[0-7]+(?:_[0-7]+)*|b[01]+(?:_[01]+)*|x[\da-f]+(?:_[\da-f]+)*)?|\d+(?:_\d+)*)\z`)
)

// convert runs an acceptor: OptionParser refuses an argument its pattern
// does not match whole, and Integer() refuses "08".
func convert(a acceptor, s string) (optValue, bool) {
	v := optValue{str: s}
	switch a {
	case acceptFloat:
		if !floatRe.MatchString(s) {
			return v, false
		}
		v.float, _ = strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
	case acceptInteger:
		if !integerRe.MatchString(s) {
			return v, false
		}
		n, ok := rubyInteger(s)
		if !ok {
			return v, false
		}
		v.int = bigClamp(n)
	case acceptArray:
		for _, part := range splitDrop(s, ",") {
			if part == "" {
				v.list = append(v.list, nil)
			} else {
				part := part
				v.list = append(v.list, &part)
			}
		}
	}
	return v, true
}

// rubyInteger is Integer(s) on what the acceptor's pattern let through.
func rubyInteger(s string) (*big.Int, bool) {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimLeft(s, "+-")
	base := 10
	switch {
	case len(s) > 1 && (s[1] == 'x' || s[1] == 'X'):
		base, s = 16, s[2:]
	case len(s) > 1 && (s[1] == 'b' || s[1] == 'B'):
		base, s = 2, s[2:]
	case len(s) > 1 && s[0] == '0':
		base, s = 8, s[1:]
	}
	n, ok := new(big.Int).SetString(strings.ReplaceAll(s, "_", ""), base)
	if !ok {
		return nil, false
	}
	if neg {
		n.Neg(n)
	}
	return n, true
}

// parse is OptionParser#parse (permute): the words that are no option, in
// order, everything after "--" included.
func (p *optParser) parse(args []string) ([]string, error) {
	var rest []string
	argv := append([]string(nil), args...)
	for len(argv) > 0 {
		arg := argv[0]
		argv = argv[1:]
		switch {
		case strings.HasPrefix(arg, "--"):
			name, val, hasVal := strings.Cut(arg[2:], "=")
			name = strings.ReplaceAll(name, "_", "-")
			if name == "" { // "--": the end of the options
				if hasVal {
					return nil, &parseError{"needless argument: " + arg}
				}
				return append(rest, argv...), nil
			}
			sw, err := p.complete(name, true)
			if err != nil {
				return nil, &parseError{err.Error() + ": " + arg}
			}
			var valp *string
			if hasVal {
				valp = &val
			}
			if err := p.take(sw, valp, &argv, arg, true); err != nil {
				return nil, err
			}
		case len(arg) >= 2 && arg[0] == '-':
			opt, short := arg[1:2], arg[2:]
			eq := strings.HasPrefix(short, "=")
			// No switch here has a short name: OptionParser completes the
			// word's first character against the long names, case-sensitively.
			sw, err := p.complete(opt, false)
			if err != nil {
				return nil, &parseError{err.Error() + ": " + arg}
			}
			if short == "" {
				if err := p.take(sw, nil, &argv, arg, true); err != nil {
					return nil, err
				}
				continue
			}
			if sw.spec.kind == noArg {
				if eq {
					return nil, &parseError{"needless argument: " + arg}
				}
				if err := p.take(sw, nil, &argv, arg, false); err != nil {
					return nil, err
				}
				// The rest of the word is the next short option.
				next := "-" + strings.TrimLeft(short, "-")
				if next != "-" {
					argv = append([]string{next}, argv...)
				}
				continue
			}
			if err := p.take(sw, &short, &argv, arg, true); err != nil {
				return nil, err
			}
		default:
			rest = append(rest, arg)
		}
	}
	return rest, nil
}

// take parses one switch's argument and hands it on.
func (p *optParser) take(sw swRef, val *string, argv *[]string, arg string, strict bool) error {
	switch sw.spec.kind {
	case noArg:
		if val != nil {
			return &parseError{"needless argument: " + arg}
		}
	case requiredArg:
		if val == nil {
			if len(*argv) == 0 {
				return &parseError{"missing argument: " + arg}
			}
			v := (*argv)[0]
			*argv = (*argv)[1:]
			val = &v
		}
	}
	if sw.officium != "" {
		return p.builtin(sw.officium, val)
	}
	if val == nil {
		return p.set(sw.spec.name, optValue{})
	}
	v, ok := convert(sw.spec.accept, *val)
	if !ok {
		return &parseError{"invalid argument: " + arg}
	}
	return p.set(sw.spec.name, v)
}

// builtin is one of OptionParser's Officious switches.
func (p *optParser) builtin(name string, val *string) error {
	switch name {
	case "help":
		return &exitError{code: 0, stdout: p.help()}
	case "version":
		if val != nil {
			// Ruby looks the package up as a constant and prints its
			// VERSION: never reproduced, so always "none found".
			return &exitError{code: 1, stderr: fmt.Sprintf("%s: no version found in package %s\n", programName, *val)}
		}
		return &exitError{code: 1, stderr: programName + ": version unknown\n"}
	case "*-completion-bash":
		return &exitError{code: 0, stdout: p.candidates(*val)}
	default: // *-completion-zsh
		zname := ""
		if val != nil {
			zname = *val
		}
		return &exitError{code: 0, stdout: p.compsys(zname)}
	}
}

// programName is OptionParser#program_name under machine.rb: the script's
// basename without ".rb".
const programName = "machine"

func (p *optParser) help() string {
	var b strings.Builder
	b.WriteString("Usage: " + programName + " [options]\n")
	for _, s := range p.switches {
		line := "        --" + s.name
		if s.arg != "" {
			line += " " + s.arg
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// candidates is what --*-completion-bash=WORD prints: the declared long
// names a "--" word (or "-" alone) completes to, one per line.
func (p *optParser) candidates(word string) string {
	switch {
	case word == "-":
		word = ""
	case strings.HasPrefix(word, "--"):
		word, _, _ = strings.Cut(word, "=")
	default:
		return ""
	}
	var re *regexp.Regexp
	if word != "" {
		re = completionRe(word, true)
	}
	var out []string
	for _, s := range p.switches {
		if re == nil || re.MatchString("--"+s.name) {
			out = append(out, "--"+s.name)
		}
	}
	if len(out) == 0 {
		return "" // Ruby's puts of an empty list prints nothing
	}
	return strings.Join(out, "\n") + "\n"
}

func (p *optParser) compsys(name string) string {
	var b strings.Builder
	b.WriteString("#compdef " + name + "\n\ntypeset -A opt_args\nlocal context state line\n\n_arguments -s -S \\\n")
	for _, s := range p.switches {
		b.WriteString(`  "--` + s.name + `[]" \` + "\n")
	}
	b.WriteString("  '*:file:_files' && return 0\n")
	return b.String()
}
