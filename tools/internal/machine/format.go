package machine

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
)

const reportWidth = 80

// age is a duration in its largest whole unit: 5d, 3h, 30m, 5s.
func age(seconds int64) string {
	switch {
	case seconds >= 86400:
		return fmt.Sprintf("%dd", seconds/86400)
	case seconds >= 3600:
		return fmt.Sprintf("%dh", seconds/3600)
	case seconds >= 60:
		return fmt.Sprintf("%dm", seconds/60)
	}
	return fmt.Sprintf("%ds", seconds)
}

// bigAge is age for a duration past int64 (`log --show --since` echoes it).
func bigAge(seconds *big.Int) string {
	if seconds.IsInt64() {
		return age(seconds.Int64())
	}
	return new(big.Int).Quo(seconds, big.NewInt(86400)).String() + "d"
}

// truncate counts characters: width-1 of them and "…" past the width.
func truncate(text string, width int) string {
	r := []rune(text)
	if len(r) > width {
		return string(r[:width-1]) + "…"
	}
	return text
}

var durationRe = regexp.MustCompile(`\A(\d+)([smhd]?)\z`)

// duration reads "0", "90" (seconds), "30m", "6h", "2d" exactly, however
// large.
func duration(text string) (*big.Int, error) {
	m := durationRe.FindStringSubmatch(text)
	if m == nil {
		return nil, fmt.Errorf("not a duration: %s", text)
	}
	n, _ := new(big.Int).SetString(m[1], 10)
	unit := map[string]int64{"": 1, "s": 1, "m": 60, "h": 3600, "d": 86400}[m[2]]
	return n.Mul(n, big.NewInt(unit)), nil
}

var sizeRe = regexp.MustCompile(`(?i)\A(\d+(?:\.\d+)?)([kmgt]?)b?\z`)

// size reads "512M", "8G", "1.5G", "4096" (bytes): K, M, G, T, with or
// without a B, as (number.to_f * unit).to_i.
func size(text string) (int64, error) {
	m := sizeRe.FindStringSubmatch(text)
	if m == nil {
		return 0, fmt.Errorf("not a size: %s", text)
	}
	unit := map[string]float64{"": 1, "k": 1024, "m": 1 << 20, "g": 1 << 30, "t": 1 << 40}[toLowerASCII(m[2])]
	v := toF(m[1]) * unit
	if v >= math.MaxInt64 {
		return math.MaxInt64, nil
	}
	return int64(v), nil
}

func toLowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
