package rubyish

import (
	"bufio"
	"compress/gzip"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

func TestNormalizeOSPathNamedRows(t *testing.T) {
	for in, want := range map[string]string{
		"e\u0301t\u00e9":  "\u00e9t\u00e9",
		"\u212b":          "\u212b", // U+2000–U+2FFF stays as it is
		"\u00c5":          "\u00c5",
		"\u2000a\u0301":   "\u2000\u00e1",
		"a\xffb":          "a\ufffdb",
		"a\u0301\xe2\x82": "\u00e1\ufffd\ufffd",
		"a\u0f75\u0301":   "a\u0f71\u0f74\u0301", // NFC: \u00e1\u0f71\u0f74
		"q\u0301\u0f75":   "q\u0301\u0f71\u0f74", // NFC: q\u0f71\u0f74\u0301
		"":                "",
	} {
		if got := NormalizeOSPath(in); got != want {
			t.Errorf("NormalizeOSPath(%q) = %q, want %q", in, got, want)
		}
	}
}

// testdata/ospath.txt.gz is what Dir.pwd read back on macOS inside a
// directory of each name (testdata/ospath.rb).
func TestNormalizeOSPathMatchesRuby(t *testing.T) {
	f, err := os.Open("testdata/ospath.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	n, changed := 0, 0
	scanner := bufio.NewScanner(z)
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "#") {
			continue
		}
		fields := strings.Fields(scanner.Text())
		name, err := hex.DecodeString(fields[0])
		if err != nil {
			t.Fatal(err)
		}
		want, err := hex.DecodeString(fields[1])
		if err != nil {
			t.Fatal(err)
		}
		if got := NormalizeOSPath(string(name)); got != string(want) {
			t.Errorf("NormalizeOSPath(%q) = %q, want %q", name, got, want)
		}
		n++
		if string(name) != string(want) {
			changed++
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if n < 130000 || changed < 18000 {
		t.Errorf("only %d names, %d changed", n, changed)
	}
}
