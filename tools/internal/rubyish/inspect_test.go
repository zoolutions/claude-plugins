package rubyish

import (
	"bufio"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestInspectNamedRows(t *testing.T) {
	for _, tc := range []struct {
		in   string
		enc  Encoding
		want string
	}{
		{"\xff", UTF8, `"\xFF"`}, {"\x1b", UTF8, `"\e"`}, {"#{", UTF8, `"\#{"`}, {"\x01\x7f", UTF8, `"\u0001\u007F"`},
		{"\u00a0\u0085", UTF8, "\"\u00a0\\u0085\""}, {"\U0010FFFF\u0378", UTF8, `"\u{10FFFF}\u0378"`},
		{"é", Binary, `"\xC3\xA9"`}, {"é", ASCII, `"\xC3\xA9"`}, {"\x01", Binary, `"\x01"`}, {`a"b\`, UTF8, `"a\"b\\"`},
	} {
		if got := Inspect(tc.in, tc.enc); got != tc.want {
			t.Errorf("Inspect(%q, %v) = %s, want %s", tc.in, tc.enc, got, tc.want)
		}
	}
}

// testdata/inspect.txt is Ruby 3.4's String#inspect: "R first last" for
// each range of code points a UTF-8 inspect leaves as they are, then
// "<U|B|A> input-hex inspect-hex" for strings in UTF-8, BINARY and US-ASCII.
func TestInspectMatchesRuby(t *testing.T) {
	f, err := os.Open("testdata/inspect.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ranges, cases := 0, 0
	next := rune(0) // every code point below it is checked
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		switch fields[0] {
		case "#":
			continue
		case "R":
			first, _ := strconv.ParseInt(fields[1], 16, 32)
			last, _ := strconv.ParseInt(fields[2], 16, 32)
			for r := next; r <= rune(last); r++ {
				if r >= 0xD800 && r <= 0xDFFF || r == '"' || r == '\\' || r == '#' {
					continue
				}
				want := r >= rune(first)
				if got := Inspect(string(r), UTF8) == `"`+string(r)+`"`; got != want {
					t.Errorf("U+%04X left as it is: %v, Ruby %v", r, got, want)
				}
			}
			next = rune(last) + 1
			ranges++
		default:
			if len(fields) == 2 { // the empty input
				fields = []string{fields[0], "", fields[1]}
			}
			in, _ := hex.DecodeString(fields[1])
			want, _ := hex.DecodeString(fields[2])
			enc := map[string]Encoding{"U": UTF8, "B": Binary, "A": ASCII}[fields[0]]
			if got := Inspect(string(in), enc); got != string(want) {
				t.Errorf("Inspect(%q, %v) = %s, Ruby %s", in, enc, got, want)
			}
			cases++
		}
	}
	for r := next; r <= 0x10FFFF; r++ {
		if r < 0xD800 || r > 0xDFFF {
			if s := string(r); Inspect(s, UTF8) == `"`+s+`"` {
				t.Errorf("U+%04X left as it is, Ruby escapes it", r)
			}
		}
	}
	if ranges < 700 || cases < 2000 {
		t.Fatalf("only %d ranges and %d cases", ranges, cases)
	}
}

func TestArgvEncoding(t *testing.T) {
	if ArgvEncoding(true, "linux") != UTF8 || ArgvEncoding(false, "linux") != ASCII || ArgvEncoding(false, "darwin") != Binary {
		t.Error("ArgvEncoding")
	}
	if UTF8.Valid("\xff") || !UTF8.Valid("é") || ASCII.Valid("é") || !Binary.Valid("\xff") {
		t.Error("Valid")
	}
	if UTF8.String() != "UTF-8" || ASCII.String() != "US-ASCII" {
		t.Error("String")
	}
}
