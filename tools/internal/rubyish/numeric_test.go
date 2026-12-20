package rubyish

import (
	"bufio"
	"encoding/hex"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The rows the load port's issue names, verified with ruby -e on 3.4.11.
func TestKernelFloatNamedRows(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want float64
		ok   bool
	}{
		{"9_0", 90, true}, {"0x5A", 90, true}, {"0x1p3", 8, true}, {".5", 0.5, true}, {"5.", 5, true},
		{" 90 \n", 90, true}, {"1e400", math.Inf(1), true}, {"1" + strings.Repeat("0", 70) + " ", 1e59, true},
		{"1_" + strings.Repeat("0", 70), 1e59, true}, {"1" + strings.Repeat("0", 70), 1e70, true},
		{"inf", 0, false}, {"Infinity", 0, false}, {"NaN", 0, false}, {"0b11", 0, false}, {"1__0", 0, false},
		{"5e", 0, false}, {"- 5", 0, false}, {"0x", 0, false}, {"5\x00", 0, false}, {"", 0, false},
		// Ruby 3.4.3 on: the copy keeps "0x" and checks hex digits.
		{"0x000000000000000000000 ", 0, false}, {"0xf99999999999999999999E_1e.", 7.724745845140773e+28, true},
	} {
		got, ok := KernelFloat(tc.in)
		if ok != tc.ok || ok && got != tc.want {
			t.Errorf("KernelFloat(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestKernelIntegerNamedRows(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string // "" is nil
	}{
		{"010", "8"}, {"0x10", "16"}, {"1_0", "10"}, {"+7", "7"}, {" 7 ", "7"}, {"0b11", "3"}, {"08", ""},
		{"18446744073709551616", "18446744073709551616"}, {"1_2\x00", "12"}, {"7\x00", ""}, {"0_10", "8"}, {"", ""},
	} {
		got, ok := KernelInteger(tc.in)
		text := ""
		if ok {
			text = got.String()
		}
		if text != tc.want {
			t.Errorf("KernelInteger(%q) = %q (%v), want %q", tc.in, text, ok, tc.want)
		}
	}
}

// testdata/kernel_numeric.txt is Ruby 3.4's Float(s, exception: false) and
// Integer(s, exception: false) on curated and random strings: the input in
// hex, the float's bits in hex or nil, the integer or nil.
func TestKernelFloatAndIntegerMatchRuby(t *testing.T) {
	f, err := os.Open("testdata/kernel_numeric.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	scanner := bufio.NewScanner(f)
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		if strings.HasPrefix(scanner.Text(), "#") {
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 { // the empty input
			fields = append([]string{""}, fields...)
		}
		raw, err := hex.DecodeString(fields[0])
		if err != nil {
			t.Fatal(err)
		}
		in := string(raw)
		got, ok := KernelFloat(in)
		switch {
		case fields[1] == "nil" && ok:
			t.Errorf("KernelFloat(%q) = %v, Ruby nil", in, got)
		case fields[1] != "nil":
			bits, err := strconv.ParseUint(fields[1], 16, 64)
			if err != nil {
				t.Fatal(err)
			}
			if want := math.Float64frombits(bits); !ok || math.Float64bits(got) != bits {
				t.Errorf("KernelFloat(%q) = %v, %v; Ruby %v", in, got, ok, want)
			}
		}
		i, ok := KernelInteger(in)
		switch {
		case fields[2] == "nil" && ok:
			t.Errorf("KernelInteger(%q) = %v, Ruby nil", in, i)
		case fields[2] != "nil" && (!ok || i.String() != fields[2]):
			t.Errorf("KernelInteger(%q) = %v, %v; Ruby %s", in, i, ok, fields[2])
		}
		n++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if n < 5000 {
		t.Fatalf("only %d cases", n)
	}
}

func TestToF(t *testing.T) {
	huge, _ := new(big.Int).SetString("1"+strings.Repeat("0", 400), 10)
	for _, tc := range []struct {
		in   *big.Int
		want float64
	}{
		{big.NewInt(0), 0}, {big.NewInt(-7), -7}, {new(big.Int).Lsh(big.NewInt(1), 53), 1 << 53},
		{new(big.Int).Add(new(big.Int).Lsh(big.NewInt(1), 53), big.NewInt(1)), 1 << 53}, // a tie, to even
		{huge, math.Inf(1)}, {new(big.Int).Neg(huge), math.Inf(-1)},
	} {
		if got := ToF(tc.in); got != tc.want {
			t.Errorf("ToF(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
