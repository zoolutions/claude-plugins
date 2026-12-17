package rubyish

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Opt is one long option that takes a required argument, as
// `o.on("--name ARG")` or `o.on("--name ARG", Integer)` declares it.
type Opt struct {
	Name    string
	Arg     string // the placeholder --help shows: FILE, N
	Integer bool   // convert with OptionParser's Integer acceptor
}

// Parsed is what Parse found; a later occurrence of an option wins.
type Parsed struct {
	Strings  map[string]string
	Integers map[string]*big.Int
	Rest     []string // the arguments that are no option, in order
}

// Exit is OptionParser's built-in --help or --version: print and exit.
type Exit struct {
	Code           int
	Stdout, Stderr string
}

func (e *Exit) Error() string { return "exit " + strconv.Itoa(e.Code) }

// Error is an OptionParser::ParseError; Msg is its message, such as
// "invalid option: --x". Ruby's DidYouMean hint is not reproduced.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

var integerRe = regexp.MustCompile(`(?i)\A[-+]?(?:0(?:[0-7]+(?:_[0-7]+)*|b[01]+(?:_[01]+)*|x[\da-f]+(?:_[\da-f]+)*)?|\d+(?:_\d+)*)\z`)

// Integer is OptionParser's Integer acceptor: Ruby's Integer() on what its
// pattern lets through, so "010" is 8, "08" and "0o7" are refused, "0x10",
// "0b1", "1_000", "+3" and bignums are taken.
func Integer(s string) (*big.Int, bool) {
	if !integerRe.MatchString(s) {
		return nil, false
	}
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimLeft(s, "+-")
	base := 10
	switch {
	case len(s) > 2 && (s[:2] == "0x" || s[:2] == "0X"):
		base, s = 16, s[2:]
	case len(s) > 2 && (s[:2] == "0b" || s[:2] == "0B"):
		base, s = 2, s[2:]
	case len(s) > 1 && s[0] == '0':
		base, s = 8, s[1:]
	}
	v, ok := new(big.Int).SetString(strings.ReplaceAll(s, "_", ""), base)
	if !ok {
		return nil, false
	}
	if neg {
		v.Neg(v)
	}
	return v, true
}

type parser struct {
	opts   []Opt
	parsed *Parsed
}

// complete resolves a name, or a unique prefix of one, among the declared
// options; icase is a long option's case-insensitive second try.
func (p parser) complete(name string, icase bool) (Opt, string) {
	var hits []Opt
	for _, o := range p.opts {
		have, want := o.Name, name
		if icase {
			have, want = strings.ToLower(have), strings.ToLower(want)
		}
		if have == want {
			return o, ""
		}
		if strings.HasPrefix(have, want) {
			hits = append(hits, o)
		}
	}
	switch len(hits) {
	case 0:
		return Opt{}, "invalid option"
	case 1:
		return hits[0], ""
	}
	return Opt{}, "ambiguous option"
}

func (p parser) take(o Opt, val string) bool {
	if !o.Integer {
		p.parsed.Strings[o.Name] = val
		return true
	}
	v, ok := Integer(val)
	if ok {
		p.parsed.Integers[o.Name] = v
	}
	return ok
}

// Parse is OptionParser#parse! for long options that take a required
// argument: options may come anywhere, a long option may be cut to a unique
// prefix in any case (--val) and take `--x=v` or `--x v`, a short option is
// a long one's first letter and takes the rest of its word, "=" included
// (-v=3 is "=3"), else the next word; "--" ends the options. --help, -h and
// --version are built in. It returns *Exit for those, *Error for a
// ParseError; banner and the options make up the help text.
func Parse(args []string, opts []Opt, prog, banner string) (*Parsed, error) {
	p := parser{opts: opts, parsed: &Parsed{Strings: map[string]string{}, Integers: map[string]*big.Int{}}}
	help := banner + "\n"
	for _, o := range opts {
		help += "        --" + o.Name + " " + o.Arg + "\n"
	}

	for i := 0; i < len(args); {
		arg := args[i]
		i++
		switch {
		case arg == "--":
			p.parsed.Rest = append(p.parsed.Rest, args[i:]...)
			return p.parsed, nil
		case strings.HasPrefix(arg, "--"):
			name, val, eq := strings.Cut(arg[2:], "=")
			if name == "" && eq {
				return nil, &Error{"needless argument: " + arg}
			}
			o, why := p.complete(name, true)
			if why == "ambiguous option" {
				return nil, &Error{why + ": " + arg}
			}
			if why != "" { // the built-ins come after the declared options
				lower := strings.ToLower(name)
				switch {
				case name != "" && strings.HasPrefix("help", lower):
					if eq {
						return nil, &Error{"needless argument: " + arg}
					}
					return nil, &Exit{Code: 0, Stdout: help}
				case name != "" && strings.HasPrefix("version", lower):
					if eq {
						return nil, &Exit{Code: 1, Stderr: prog + ": no version found in package " + val + "\n"}
					}
					return nil, &Exit{Code: 1, Stderr: prog + ": version unknown\n"}
				}
				return nil, &Error{why + ": " + arg}
			}
			if !eq {
				if i >= len(args) {
					return nil, &Error{"missing argument: " + arg}
				}
				val = args[i]
				i++
			}
			if !p.take(o, val) {
				if eq {
					return nil, &Error{"invalid argument: " + arg}
				}
				return nil, &Error{"invalid argument: " + arg + " " + val}
			}
		case len(arg) > 1 && arg[0] == '-':
			r := []rune(arg[1:])
			ch, rest := string(r[0]), string(r[1:])
			if ch == "h" {
				return nil, &Exit{Code: 0, Stdout: help}
			}
			o, why := p.complete(ch, false)
			if why != "" {
				return nil, &Error{why + ": " + arg}
			}
			// The value is the rest of the word, else the next word; only
			// the latter is named in an error.
			val, next := rest, false
			if rest == "" {
				if i >= len(args) {
					return nil, &Error{"missing argument: " + arg}
				}
				val, next = args[i], true
				i++
			}
			if !p.take(o, val) {
				if next {
					return nil, &Error{"invalid argument: " + arg + " " + val}
				}
				return nil, &Error{"invalid argument: " + arg}
			}
		default:
			p.parsed.Rest = append(p.parsed.Rest, arg)
		}
	}
	return p.parsed, nil
}
