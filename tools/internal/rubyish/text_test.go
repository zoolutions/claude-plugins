package rubyish

import (
	"reflect"
	"regexp"
	"testing"
)

// Every expected value below is what Ruby 3.4 answered for the same input.

func TestScrub(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain – text", "plain – text"},
		{"\xff", "\uFFFD"},
		{"\xff\xfe", "\uFFFD\uFFFD"},
		{"\xe3\x81", "\uFFFD"},
		{"\xe3\x81\xe3\x81", "\uFFFD\uFFFD"},
		{"\xf0\x9f\x98", "\uFFFD"},
		{"\xc0\x80", "\uFFFD\uFFFD"},
		{"\xe0\x80\x80", "\uFFFD\uFFFD\uFFFD"},
		{"\xed\xa0\x80", "\uFFFD\uFFFD\uFFFD"},
		{"\xf4\x90\x80\x80", "\uFFFD\uFFFD\uFFFD\uFFFD"},
		{"\xf0\x90", "\uFFFD"},
		{"a\xe2\x80", "a\uFFFD"},
		{"ok \xc3(", "ok \uFFFD("},
	} {
		if got := Scrub([]byte(tc.in)); got != tc.want {
			t.Errorf("Scrub(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStrip(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"\x00 a \t\v\f\r\n\x00", "a"},
		{" \u00a0a\u00a0 ", "\u00a0a\u00a0"}, // a no-break space is not ASCII whitespace
		{"\x00\x00", ""},
		{"", ""},
	} {
		if got := Strip(tc.in); got != tc.want {
			t.Errorf("Strip(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSplitString(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"a|b||", []string{"a", "b"}},
		{"|a|b", []string{"", "a", "b"}},
		{"", nil},
		{"||", nil},
		{"a", []string{"a"}},
		{"a||b", []string{"a", "", "b"}},
	} {
		if got := SplitString(tc.in, "|"); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("SplitString(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// A single space splits as awk does: on runs of ASCII whitespace, leading
// whitespace ignored (Ruby's answers).
func TestSplitStringOnASpace(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{" a  b\tc\n ", []string{"a", "b", "c"}},
		{"a\u00a0b\u3000c", []string{"a\u00a0b\u3000c"}},
		{"a\x00b c", []string{"a\x00b", "c"}},
		{"a\vb\fc", []string{"a", "b", "c"}},
		{"  ", nil},
		{"a  b ", []string{"a", "b"}},
	} {
		if got := SplitString(tc.in, " "); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("SplitString(%q, \" \") = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Captures join the fields, those that matched only (Ruby's answers).
func TestSplitKeepsCaptures(t *testing.T) {
	for _, tc := range []struct {
		re, in string
		want   []string
	}{
		{`(\d)`, "a1b2c", []string{"a", "1", "b", "2", "c"}},
		{`(\d)|(x)`, "a1bxc", []string{"a", "1", "b", "x", "c"}},
		{`(\d)(\d)?`, "a12b", []string{"a", "1", "2", "b"}},
		{`(\d)`, "a1b2", []string{"a", "1", "b", "2"}},
		{`(\d)`, "1a", []string{"", "1", "a"}},
		{`(\d)`, "", nil},
	} {
		if got := Split(regexp.MustCompile(tc.re), tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Split(/%s/, %q) = %q, want %q", tc.re, tc.in, got, tc.want)
		}
	}
}

func TestSplit(t *testing.T) {
	re := regexp.MustCompile(`(?mi)^##` + Ws + `+Estimate` + Ws + `*$`)
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"x\n## Estimate\ny\n## Estimate\n", []string{"x\n", "\ny\n"}},
		{"## Estimate", nil},
		{"", nil},
		{"none", []string{"none"}},
	} {
		if got := Split(re, tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Split(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestClasses(t *testing.T) {
	ws := regexp.MustCompile(`\A` + Ws + `\z`)
	for _, c := range []string{" ", "\t", "\n", "\v", "\f", "\r"} {
		if !ws.MatchString(c) {
			t.Errorf(`\s should match %q`, c)
		}
	}
	if ws.MatchString("\u00a0") {
		t.Error(`\s is ASCII only`)
	}
	space := regexp.MustCompile(`\A` + Space + `\z`)
	for _, c := range []string{" ", "\v", "\u00a0", "\u202f", "\u3000", "\u2009", "\u0085"} {
		if !space.MatchString(c) {
			t.Errorf("[[:space:]] should match %q", c)
		}
	}
	if space.MatchString("\u200b") || space.MatchString("x") {
		t.Error("[[:space:]] matched a non-space")
	}
}

func TestAsciiWords(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"2 h", "2 h"},
		{"2 hé", "2 h_"},
		{"2 h–4", "2 h–4"},    // a dash is no word character
		{"2 h٣", "2 h_"},      // an Arabic-Indic digit is
		{"2 h\u0301", "2 h_"}, // a combining mark is
		{"2 h𝒳", "2 h_"},
		{"2 h🎉", "2 h🎉"},
		{"2 h½", "2 h_"}, // Latin-1's No characters count
		{"2 h²", "2 h_"},
		{"2 hª", "2 h_"},
		{"2 hµ", "2 h_"},
		{"2 h·", "2 h·"},
		// Letters Unicode assigned after 15.0, Ruby 3.4's table: no word
		// characters to Ruby, so none here.
		{"2 h\U00010D40", "2 h\U00010D40"},
		{"2 h\u1AE0", "2 h\u1AE0"},
		{"2 h\u0897", "2 h\u0897"},
		{"2 h\uA7CB", "2 h\uA7CB"},
		{"2 h\U0001E5D0", "2 h\U0001E5D0"},
		{"2 h\u0F20", "2 h_"},
	} {
		if got := AsciiWords(tc.in); got != tc.want {
			t.Errorf("AsciiWords(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Ruby: "2 hé" =~ /h\b/ is nil, "2 h–" =~ /h\b/ is 2.
	re := regexp.MustCompile(`h\b`)
	if re.MatchString(AsciiWords("2 hé")) || !re.MatchString(AsciiWords("2 h–")) {
		t.Error(`\b on AsciiWords disagrees with Ruby`)
	}
}

func TestDowncase(t *testing.T) {
	for in, want := range map[string]string{"ACTIVE Time": "active time", "Fİles": "fi\u0307les", "\u212Aelvin": "kelvin", "ẞ": "ß"} {
		if got := Downcase(in); got != want {
			t.Errorf("Downcase(%q) = %q, want %q", in, got, want)
		}
	}
}
