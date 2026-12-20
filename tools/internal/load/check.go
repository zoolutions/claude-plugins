package load

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// The thresholds' defaults, the PSI limit and the exit code of busy.
const (
	DefaultMaxCPU    = 85.0
	DefaultMinMem    = 20.0
	DefaultMinDisk   = 10.0
	DefaultMinDiskGB = 20.0
	PSILimit         = 10.0
	Busy             = 3
	critical         = 4
)

var pressureWords = map[int]string{2: "warn", 4: "critical"}

// Raise is a Ruby exception the script would raise: a rescue turns it into
// nil, and one that reaches main exits 1 with empty stdout.
type Raise struct{ Class, Msg string }

func (r *Raise) Error() string { return r.Msg + " (" + r.Class + ")" }

// Disk is parse_df's { pct:, gb: }: the free share and free gigabytes.
type Disk struct{ Pct, GB float64 }

// Reading is what check is given; nil is Ruby's nil.
type Reading struct {
	CPU, Mem, Load, PSI *float64
	Pressure, Cores     *int
	Disk                *Disk
}

// Thresholds is options(argv).
type Thresholds struct{ MaxCPU, MinMem, MinDisk, MinDiskGB float64 }

// Defaults are the thresholds without flags.
var Defaults = Thresholds{DefaultMaxCPU, DefaultMinMem, DefaultMinDisk, DefaultMinDiskGB}

// Check is check: the line and the exit code, 0 or Busy. A NaN or infinite
// figure that must be rounded raises FloatDomainError, as Float#round does.
func Check(r Reading, t Thresholds) (string, int, error) {
	var reasons []string
	if r.CPU != nil && *r.CPU > t.MaxCPU {
		reasons = append(reasons, "cpu over "+Number(t.MaxCPU)+"%")
	}
	if r.Mem != nil && *r.Mem < t.MinMem {
		reasons = append(reasons, "memory under "+Number(t.MinMem)+"% free")
	}
	if r.Pressure != nil && *r.Pressure == critical {
		reasons = append(reasons, "memory pressure critical")
	}
	if r.PSI != nil && *r.PSI > PSILimit {
		reasons = append(reasons, "memory pressure "+Number(*r.PSI)+" over "+Number(PSILimit))
	}
	lowPct := r.Disk != nil && r.Disk.Pct < t.MinDisk
	lowGB := r.Disk != nil && r.Disk.GB < t.MinDiskGB
	if lowPct {
		reasons = append(reasons, "disk under "+Number(t.MinDisk)+"% free")
	}
	if lowGB {
		reasons = append(reasons, "disk under "+Number(t.MinDiskGB)+" GB free")
	}

	// A pressure reading alone is no memory figure: it only ever adds a reason.
	verdict := "unknown"
	switch {
	case len(reasons) > 0:
		verdict = "busy (" + strings.Join(reasons, ", ") + ")"
	case r.CPU != nil || r.Mem != nil || r.Disk != nil:
		verdict = "ok"
	}
	cpu, err := cpuText(r.CPU)
	if err != nil {
		return "", 0, err
	}
	mem, err := memText(r.Mem, r.Pressure, r.PSI)
	if err != nil {
		return "", 0, err
	}
	disk, err := diskText(r.Disk, lowPct || lowGB)
	if err != nil {
		return "", 0, err
	}
	line := strings.Join([]string{cpu, mem, disk, loadText(r.Load, r.Cores)}, " · ") + " — " + verdict
	if len(reasons) > 0 {
		return line, Busy, nil
	}
	return line, 0, nil
}

func cpuText(cpu *float64) (string, error) {
	if cpu == nil {
		return "cpu unknown", nil
	}
	n, err := roundText(*cpu)
	return "cpu " + n + "%", err
}

func memText(mem *float64, pressure *int, psi *float64) (string, error) {
	detail := ""
	if pressure != nil {
		detail = pressureWords[*pressure]
	}
	if detail == "" && psi != nil && *psi > 0 {
		detail = "psi " + Number(*psi)
	}
	text := "mem unknown"
	if mem != nil {
		n, err := roundText(*mem)
		if err != nil {
			return "", err
		}
		text = "mem " + n + "% free"
	}
	if detail != "" {
		text += " (" + detail + ")"
	}
	return text, nil
}

// diskText prints the free gigabytes only when the disk gates. Both figures
// round down then, so one under the floor never reads as the floor.
func diskText(disk *Disk, gates bool) (string, error) {
	if disk == nil {
		return "disk unknown", nil
	}
	if !gates {
		n, err := roundText(disk.Pct)
		return "disk " + n + "% free", err
	}
	pct, err := floorText(disk.Pct)
	if err != nil {
		return "", err
	}
	gb, err := floorText(disk.GB)
	return "disk " + pct + "% free (" + gb + " GB)", err
}

func loadText(load *float64, cores *int) string {
	if load == nil {
		return "load unknown"
	}
	c := "?"
	if cores != nil {
		c = strconv.Itoa(*cores)
	}
	return "load " + rubyish.FormatFixed(*load, 1) + "/" + c
}

// Number is number: 85 → "85", 72.5 → "72.5", 14.2 → "14.2". It strips
// what /\.?0+\z/ matches leftmost, as String#sub does.
func Number(v float64) string {
	s := rubyish.FormatFixed(v, 2)
	for i := 0; i < len(s); i++ {
		rest := s[i:]
		if rest[0] == '.' {
			rest = rest[1:]
		}
		if rest != "" && strings.Trim(rest, "0") == "" {
			return s[:i]
		}
	}
	return s
}

// roundText is Float#round (half away from zero) as an Integer's text.
func roundText(x float64) (string, error) { return integerText(x, math.Round) }

// floorText is Float#floor as an Integer's text.
func floorText(x float64) (string, error) { return integerText(x, math.Floor) }

func integerText(x float64, f func(float64) float64) (string, error) {
	switch {
	case math.IsNaN(x):
		return "", &Raise{"FloatDomainError", "NaN"}
	case math.IsInf(x, 1):
		return "", &Raise{"FloatDomainError", "Infinity"}
	case math.IsInf(x, -1):
		return "", &Raise{"FloatDomainError", "-Infinity"}
	}
	i, _ := big.NewFloat(f(x)).Int(nil)
	return i.String(), nil
}

// clamp is Comparable#clamp(lo, hi) on a Float: NaN cannot be compared.
func clamp(x, lo, hi float64) (float64, error) {
	if math.IsNaN(x) {
		return 0, &Raise{"ArgumentError", fmt.Sprintf("comparison of Float with %s failed", Number(lo))}
	}
	switch {
	case x == lo:
		return x, nil // -0.0 stays -0.0
	case x < lo:
		return lo, nil
	case x > hi:
		return hi, nil
	}
	return x, nil
}

// extreme is Array#max (sign 1) or #min (-1) of floats: nil for none, and
// a NaN among two or more cannot be compared.
func extreme(values []*float64, sign float64) (*float64, error) {
	var best *float64
	n := 0
	for _, v := range values {
		if v == nil {
			continue
		}
		n++
		if best == nil || sign*(*v) > sign*(*best) {
			best = v
		}
	}
	if n > 1 {
		for _, v := range values {
			if v != nil && math.IsNaN(*v) {
				return nil, &Raise{"ArgumentError", "comparison of Float with Float failed"}
			}
		}
	}
	return best, nil
}
