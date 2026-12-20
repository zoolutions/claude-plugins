package load

import (
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// RetiredMax is the one stderr line the retired --max flag prints.
const RetiredMax = "load.rb: --max no longer gates; the load average is reported only (see --max-cpu, --min-mem)"

// Options is options: the thresholds from argv, hand-parsed as the script
// does, each bad value warned on w and replaced by its default. argv's
// strings are in enc; one that is not valid in it raises, as the `=`
// form's regexp does in Ruby, once a flag's exact form is absent.
func Options(argv []string, enc rubyish.Encoding, w io.Writer) (Thresholds, error) {
	for _, arg := range argv {
		if arg == "--max" || strings.HasPrefix(arg, "--max=") {
			fmt.Fprintln(w, RetiredMax)
			break
		}
	}
	var t Thresholds
	var err error
	for _, f := range []struct {
		name  string
		into  *float64
		def   float64
		rng   string
		valid func(float64) bool
	}{
		{"--max-cpu", &t.MaxCPU, DefaultMaxCPU, "(0, 100]", func(v float64) bool { return v > 0 && v <= 100 }},
		{"--min-mem", &t.MinMem, DefaultMinMem, "[0, 100)", func(v float64) bool { return v >= 0 && v < 100 }},
		{"--min-disk", &t.MinDisk, DefaultMinDisk, "[0, 100)", func(v float64) bool { return v >= 0 && v < 100 }},
		{"--min-disk-gb", &t.MinDiskGB, DefaultMinDiskGB, "[0, ∞)", func(v float64) bool { return v >= 0 }},
	} {
		if *f.into, err = flag(argv, enc, w, f.name, f.def, f.rng, f.valid); err != nil {
			return Thresholds{}, err
		}
	}
	return t, nil
}

func flag(argv []string, enc rubyish.Encoding, w io.Writer, name string, def float64, rng string, valid func(float64) bool) (float64, error) {
	raw, given, err := value(argv, enc, name)
	if err != nil || !given {
		return def, err
	}
	v, ok := rubyish.KernelFloat(deref(raw))
	if ok && !math.IsInf(v, 0) && !math.IsNaN(v) && valid(v) {
		return v, nil
	}
	fmt.Fprintf(w, "load.rb: ignoring %s %s (want a number in %s); using %s\n", name, inspect(raw, enc), rng, Number(def))
	return def, nil
}

// DiskPath is disk_path: --disk-path's value, else the current directory
// (pwd). A value that is empty or starts with "-" is warned on w.
func DiskPath(argv []string, enc rubyish.Encoding, w io.Writer, pwd func() (string, error)) (string, error) {
	raw, given, err := value(argv, enc, "--disk-path")
	if err != nil {
		return "", err
	}
	if !given {
		return pwd()
	}
	if s := deref(raw); s != "" && !strings.HasPrefix(s, "-") {
		return s, nil
	}
	fmt.Fprintf(w, "load.rb: ignoring --disk-path %s (want a path); using the current directory\n", inspect(raw, enc))
	return pwd()
}

// value is flag's lookup: the first exact name takes the next argument,
// even another flag (nil past the end); only without it is the first
// `name=value` taken, whose value holds no newline. given is false for
// neither. Without the exact name every argument meets the regexp, so one
// invalid in enc raises.
func value(argv []string, enc rubyish.Encoding, name string) (raw *string, given bool, err error) {
	if i := index(argv, name); i >= 0 {
		if i+1 < len(argv) {
			return &argv[i+1], true, nil
		}
		return nil, true, nil
	}
	for _, arg := range argv {
		if !enc.Valid(arg) {
			return nil, false, &Raise{"ArgumentError", "invalid byte sequence in " + enc.String()}
		}
		if v, ok := strings.CutPrefix(arg, name+"="); ok && raw == nil && !strings.Contains(v, "\n") {
			raw = &v
		}
	}
	return raw, raw != nil, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func inspect(s *string, enc rubyish.Encoding) string {
	if s == nil {
		return "nil"
	}
	return rubyish.Inspect(*s, enc)
}
