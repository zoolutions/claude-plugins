package rubyish

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Opt is one long option, as `o.on("--name ARG")`, `o.on("--name ARG",
// Integer)` or, for a Flag, `o.on("--name")` declares it.
type Opt struct {
	Name    string
	Arg     string // the placeholder --help shows: FILE, N
	Integer bool   // convert with OptionParser's Integer acceptor
	Flag    bool   // takes no argument (OptionParser's NoArgument)
	Desc    string // the description --help shows beside it
	// Enum is an Array acceptor (`o.on("--tier TIER", %w[light ...])`): the
	// value is completed against it, case-sensitively, as option names are
	// completed, and stored completed; no match is an invalid argument,
	// more than one an ambiguous argument.
	Enum []string
	// Check is the option's block, run on the value in argv order: an
	// error there stops the parse as a ParseError (InvalidArgument), or
	// as itself when it is a *Raise.
	Check func(val string) error
}

// Spec is an OptionParser: its options, program name and banner.
type Spec struct {
	Opts   []Opt
	Prog   string // program_name, in --version's and the completions' output
	Banner string
	// UTF8 is a UTF-8 locale: Ruby's ARGV is then UTF-8, and an argument
	// that is not raises ArgumentError when OptionParser matches it.
	UTF8 bool
	// Posix is POSIXLY_CORRECT set (to anything): parse! then stops at the
	// first argument that is no option and leaves it and the rest alone.
	Posix bool
}

// Parsed is what Parse found; a later occurrence of an option wins in
// Strings and Integers, Lists keeps every value of a string option.
type Parsed struct {
	Strings  map[string]string
	Integers map[string]*big.Int
	Lists    map[string][]string
	Flags    map[string]bool
	Order    []string // the options taken, in order, as their callbacks run
	Rest     []string // the arguments that are no option, in order
}

// Exit is one of OptionParser's built-ins: print and exit.
type Exit struct {
	Code           int
	Stdout, Stderr string
}

func (e *Exit) Error() string { return "exit " + strconv.Itoa(e.Code) }

// Error is an OptionParser::ParseError; Msg is its message, such as
// "invalid option: --x". Ruby's DidYouMean hint is not reproduced.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

// Raise is a StandardError other than a ParseError escaping parse!: an
// argument that is not UTF-8 under a UTF-8 locale.
type Raise struct{ Msg string }

func (e *Raise) Error() string { return e.Msg }

var errInvalidUTF8 = &Raise{"ArgumentError: invalid byte sequence in UTF-8"}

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

// The built-in options ("Officious"), after the declared ones.
type kind int

const (
	declared kind = iota
	help          // no argument
	version       // optional argument
	bash          // --*-completion-bash=WORD, required argument
	zsh           // --*-completion-zsh[=NAME], optional argument
)

type switchDef struct {
	name string
	kind kind
	opt  Opt
}

var officious = []switchDef{{"help", help, Opt{}}, {"*-completion-bash", bash, Opt{}}, {"*-completion-zsh", zsh, Opt{}}, {"version", version, Opt{}}}

// completionPattern is OptionParser::Completion.regexp(key, icase): the key
// quoted, each run of ASCII word characters that ends at a (Unicode) word
// boundary followed by \w*, anchored at the start. So "val" matches
// "validator" and "*-c-b" matches "*-completion-bash".
//
// Unicode folding (ſ is s, ß is ss) needs a UTF-8 locale: under C, Ruby's
// ARGV is US-ASCII and a non-ASCII byte matches only itself.
func completionPattern(key string, icase, unicode bool) *regexp.Regexp {
	var sb strings.Builder
	sb.WriteString(`\A`)
	if icase {
		sb.WriteString(`(?i)`)
	}
	runes := []rune(key)
	for i := 0; i < len(runes); {
		if !isASCIIWord(runes[i]) {
			fold, multi := multiFold[runes[i]]
			switch {
			case !unicode:
				sb.WriteString(`(?-i:` + regexp.QuoteMeta(string(runes[i])) + `)`)
			case multi && icase:
				sb.WriteString(fold)
			default:
				sb.WriteString(regexp.QuoteMeta(string(runes[i])))
			}
			i++
			continue
		}
		j := i
		for j < len(runes) && isASCIIWord(runes[j]) {
			j++
		}
		sb.WriteString(regexp.QuoteMeta(string(runes[i:j])))
		if j == len(runes) || !IsWord(runes[j]) {
			sb.WriteString(`\w*`)
		}
		i = j
	}
	return regexp.MustCompile(sb.String())
}

// multiFold is Onigmo's full case folding where Go's regexp has only the
// simple one: a character that folds to two or three ASCII letters, so
// that "--iß" completes to --issue and "--eﬆ" to --estimate.
var multiFold = map[rune]string{
	'ß': `(?:ss|ß|ẞ)`, 'ẞ': `(?:ss|ß|ẞ)`, 'ﬅ': `(?:st|ﬅ|ﬆ)`, 'ﬆ': `(?:st|ﬅ|ﬆ)`,
	'ﬀ': `(?:ff|ﬀ)`, 'ﬁ': `(?:fi|ﬁ)`, 'ﬂ': `(?:fl|ﬂ)`, 'ﬃ': `(?:ffi|ﬃ)`, 'ﬄ': `(?:ffl|ﬄ)`,
}

func isASCIIWord(r rune) bool { return r < 0x80 && IsWord(r) }

type parser struct {
	Spec
	parsed *Parsed
	lists  [2][]switchDef // the declared options, then the built-ins
}

// complete is OptionParser#complete for a long name: an exact name first,
// then, list by list, the names the completion pattern matches; one match,
// or one that is a prefix of all the others, wins; more is ambiguous.
func (p *parser) complete(name string, icase bool) (switchDef, string) {
	for _, list := range p.lists {
		for _, sw := range list {
			if sw.name == name {
				return sw, ""
			}
		}
	}
	pattern := completionPattern(name, icase, p.UTF8)
	for _, list := range p.lists {
		var hits []switchDef
		for _, sw := range list {
			if pattern.MatchString(sw.name) {
				hits = append(hits, sw)
			}
		}
		if len(hits) == 0 {
			continue
		}
		canon := hits[0]
		for _, hit := range hits[1:] {
			if len(hit.name) < len(canon.name) {
				canon = hit
			}
		}
		for _, hit := range hits {
			if !strings.HasPrefix(hit.name, canon.name) {
				return switchDef{}, "ambiguous option"
			}
		}
		return canon, ""
	}
	return switchDef{}, "invalid option"
}

// take runs the option's acceptor and block on val. It returns the
// ParseError's kind when val is refused ("invalid argument", "ambiguous
// argument"), "" when it is taken.
func (p *parser) take(o Opt, val string) (string, error) {
	if o.Enum != nil {
		completed, why := p.completeEnum(o.Enum, val)
		if why != "" {
			return why, nil
		}
		val = completed
	}
	p.parsed.Order = append(p.parsed.Order, o.Name)
	if o.Check != nil {
		if err := o.Check(val); err != nil {
			var raised *Raise
			if errors.As(err, &raised) {
				return "", err
			}
			return "invalid argument", nil
		}
	}
	if o.Flag {
		p.parsed.Flags[o.Name] = true
		return "", nil
	}
	if !o.Integer {
		p.parsed.Strings[o.Name] = val
		p.parsed.Lists[o.Name] = append(p.parsed.Lists[o.Name], val)
		return "", nil
	}
	v, ok := Integer(val)
	if !ok {
		return "invalid argument", nil
	}
	p.parsed.Integers[o.Name] = v
	return "", nil
}

// completeEnum is OptionParser::CompletingHash#match: an exact value first,
// then the values the completion pattern matches (case-sensitive); one, or
// one that is a prefix of all the others, wins.
func (p *parser) completeEnum(values []string, val string) (string, string) {
	for _, v := range values {
		if v == val {
			return v, ""
		}
	}
	pattern := completionPattern(val, false, p.UTF8)
	var hits []string
	for _, v := range values {
		if pattern.MatchString(v) {
			hits = append(hits, v)
		}
	}
	if len(hits) == 0 {
		return "", "invalid argument"
	}
	canon := hits[0]
	for _, hit := range hits[1:] {
		if len(hit) < len(canon) {
			canon = hit
		}
	}
	for _, hit := range hits {
		if !strings.HasPrefix(hit, canon) {
			return "", "ambiguous argument"
		}
	}
	return canon, ""
}

// help is OptionParser#help: the banner, then a line per option, its
// description at column 38 (summary_indent 4, summary_width 32).
func (p *parser) help() string {
	text := p.Banner + "\n"
	for _, o := range p.Opts {
		left := "    --" + o.Name
		if !o.Flag {
			left += " " + o.Arg
		}
		if o.Desc != "" {
			left = fmt.Sprintf("%-32s %s", left, o.Desc)
		}
		text += "    " + left + "\n"
	}
	return text
}

// candidates is OptionParser#candidate(word), what --*-completion-bash
// prints: the declared long options a word starting with "--" (or "-"
// alone) completes to.
func (p *parser) candidates(word string) string {
	switch {
	case word == "-":
	case strings.HasPrefix(word, "--"):
		word, _, _ = strings.Cut(word, "=")
	default:
		return "" // a short word: no option here has a short name
	}
	pattern := completionPattern(word, true, p.UTF8)
	var out strings.Builder
	for _, o := range p.Opts {
		if pattern.MatchString("--" + o.Name) {
			out.WriteString("--" + o.Name + "\n")
		}
	}
	return out.String()
}

// compsys is what --*-completion-zsh[=NAME] prints.
func (p *parser) compsys(name string) string {
	text := "#compdef " + name + "\n\ntypeset -A opt_args\nlocal context state line\n\n_arguments -s -S \\\n"
	for _, o := range p.Opts {
		text += `  "--` + o.Name + `[]" \` + "\n"
	}
	return text + "  '*:file:_files' && return 0\n"
}

// Parse is OptionParser#parse! for long options that take a required
// argument, with the built-ins --help (-h), --version and the
// --*-completion-bash/zsh helpers. Options may come anywhere; a long option
// may be cut short as OptionParser's completion allows, in any case, with
// "_" read as "-", and takes `--x=v` or `--x v`; a short option completes a
// long one's name from its first letter and takes the rest of its word, "="
// included (-v=3 is "=3"), else the next word; "--" ends the options. It
// returns *Exit for a built-in that exits, *Error for a ParseError and
// *Raise for an ArgumentError, with what was parsed before it (the
// callbacks that already ran). --version=NAME, where Ruby would look NAME
// up as a constant and print its VERSION, always reports no version.
//
// A Flag takes no argument: "--json=x" is a needless argument; "-jx" is -j
// then -x, and "-j-" is -j alone, as OptionParser re-reads the rest of the
// word as another short option.
func Parse(args []string, spec Spec) (*Parsed, error) {
	p := &parser{Spec: spec, parsed: &Parsed{Strings: map[string]string{}, Integers: map[string]*big.Int{},
		Lists: map[string][]string{}, Flags: map[string]bool{}}}
	for _, o := range spec.Opts {
		p.lists[0] = append(p.lists[0], switchDef{o.Name, declared, o})
	}
	p.lists[1] = officious

	next := func(i *int) (string, bool, error) {
		if *i >= len(args) {
			return "", false, nil
		}
		val := args[*i]
		*i++
		if p.UTF8 && !utf8.ValidString(val) {
			return "", false, errInvalidUTF8
		}
		return val, true, nil
	}

	for i := 0; i < len(args); {
		arg := args[i]
		i++
		if arg == "--" {
			p.parsed.Rest = append(p.parsed.Rest, args[i:]...)
			return p.parsed, nil
		}
		if p.UTF8 && !utf8.ValidString(arg) {
			return p.parsed, errInvalidUTF8
		}
		switch {
		case strings.HasPrefix(arg, "--"):
			name, val, eq := strings.Cut(arg[2:], "=")
			if name == "" && eq {
				return nil, &Error{"needless argument: " + arg}
			}
			sw, why := p.complete(strings.ReplaceAll(name, "_", "-"), true)
			if why != "" {
				return nil, &Error{why + ": " + arg}
			}
			switch sw.kind {
			case help:
				if eq {
					return nil, &Error{"needless argument: " + arg}
				}
				return nil, &Exit{Code: 0, Stdout: p.help()}
			case version:
				if eq {
					return nil, &Exit{Code: 1, Stderr: p.Prog + ": no version found in package " + val + "\n"}
				}
				return nil, &Exit{Code: 1, Stderr: p.Prog + ": version unknown\n"}
			case zsh:
				return nil, &Exit{Code: 0, Stdout: p.compsys(val)}
			}
			if sw.opt.Flag {
				if eq {
					return nil, &Error{"needless argument: " + arg}
				}
				if why, err := p.take(sw.opt, ""); err != nil {
					return p.parsed, err
				} else if why != "" {
					return nil, &Error{why + ": " + arg}
				}
				continue
			}
			fromNext := false
			if !eq {
				v, ok, err := next(&i)
				if err != nil {
					return p.parsed, err
				}
				if !ok {
					return nil, &Error{"missing argument: " + arg}
				}
				val, fromNext = v, true
			}
			if sw.kind == bash {
				return nil, &Exit{Code: 0, Stdout: p.candidates(val)}
			}
			if why, err := p.take(sw.opt, val); err != nil {
				return p.parsed, err
			} else if why != "" {
				if fromNext {
					return nil, &Error{why + ": " + arg + " " + val}
				}
				return nil, &Error{why + ": " + arg}
			}
		case len(arg) > 1 && arg[0] == '-':
			r, size := utf8.DecodeRuneInString(arg[1:])
			ch, rest := string(r), arg[1+size:]
			sw, why := p.complete(ch, false)
			if why != "" || sw.kind == zsh || sw.kind == bash {
				if why == "" {
					why = "ambiguous option" // "-*" matches both completion helpers
				}
				return nil, &Error{why + ": " + arg}
			}
			switch sw.kind {
			case help:
				if strings.HasPrefix(rest, "=") {
					return nil, &Error{"needless argument: " + arg}
				}
				return nil, &Exit{Code: 0, Stdout: p.help()}
			case version: // reached only when no declared option starts with "v"
				return nil, &Exit{Code: 1, Stderr: p.Prog + ": version unknown\n"}
			}
			if sw.opt.Flag {
				// The rest of the word is more short options ("-jw"), or a
				// needless argument after "=".
				if strings.HasPrefix(rest, "=") {
					return nil, &Error{"needless argument: " + arg}
				}
				if why, err := p.take(sw.opt, ""); err != nil {
					return p.parsed, err
				} else if why != "" {
					return nil, &Error{why + ": " + arg}
				}
				if more := "-" + strings.TrimLeft(rest, "-"); rest != "" && more != "-" {
					args = append(append(append([]string(nil), args[:i]...), more), args[i:]...)
				}
				continue
			}
			// The value is the rest of the word, else the next word; only
			// the latter is named in an error.
			val, fromNext := rest, false
			if rest == "" {
				v, ok, err := next(&i)
				if err != nil {
					return p.parsed, err
				}
				if !ok {
					return nil, &Error{"missing argument: " + arg}
				}
				val, fromNext = v, true
			}
			if why, err := p.take(sw.opt, val); err != nil {
				return p.parsed, err
			} else if why != "" {
				if fromNext {
					return nil, &Error{why + ": " + arg + " " + val}
				}
				return nil, &Error{why + ": " + arg}
			}
		default:
			if p.Posix {
				p.parsed.Rest = append(p.parsed.Rest, args[i-1:]...)
				return p.parsed, nil
			}
			p.parsed.Rest = append(p.parsed.Rest, arg)
		}
	}
	return p.parsed, nil
}
