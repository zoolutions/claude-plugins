package load

import (
	"bytes"
	"regexp"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

func options(t *testing.T, argv ...string) (Thresholds, string) {
	t.Helper()
	var w bytes.Buffer
	got, err := Options(argv, rubyish.UTF8, &w)
	if err != nil {
		t.Fatalf("%q raised %v", argv, err)
	}
	return got, w.String()
}

func wantOptions(t *testing.T, argv []string, want Thresholds, stderr string) {
	t.Helper()
	got, warned := options(t, argv...)
	if got != want || warned != stderr {
		t.Errorf("%q = %+v %q, want %+v %q", argv, got, warned, want, stderr)
	}
}

const retired = RetiredMax + "\n"

func TestDefaultsWithoutFlags(t *testing.T) {
	wantOptions(t, nil, Thresholds{85, 20, 10, 20}, "")
}

func TestNewFlagsInBothForms(t *testing.T) {
	wantOptions(t, []string{"--max-cpu", "90", "--min-mem", "15"}, Thresholds{90, 15, 10, 20}, "")
	wantOptions(t, []string{"--max-cpu=72.5", "--min-mem=0"}, Thresholds{72.5, 0, 10, 20}, "")
	wantOptions(t, []string{"--max-cpu", "100"}, Thresholds{100, 20, 10, 20}, "")
}

func TestBadValuesWarnAndUseTheDefault(t *testing.T) {
	for flag, values := range map[string][]string{
		"--max-cpu": {"0", "-1", "100.5", "nope", "NaN", "Infinity"},
		"--min-mem": {"-1", "100", "nope", "NaN"},
	} {
		for _, bad := range values {
			for _, argv := range [][]string{{flag, bad}, {flag + "=" + bad}} {
				got, warned := options(t, argv...)
				want := regexp.MustCompile(`\Aload\.rb: ignoring ` + flag + ` "` + regexp.QuoteMeta(bad) + `" \(want a number in .+\); using \d+\n\z`)
				if got != Defaults || !want.MatchString(warned) {
					t.Errorf("%q = %+v %q", argv, got, warned)
				}
			}
		}
	}
}

func TestAFlagWithoutAValueWarns(t *testing.T) {
	got, warned := options(t, "--max-cpu")
	if got != Defaults || !regexp.MustCompile(`\Aload\.rb: ignoring --max-cpu nil .*; using 85\n\z`).MatchString(warned) {
		t.Errorf("got %+v %q", got, warned)
	}
}

func TestTheRetiredMaxWarnsOnceAndChangesNothing(t *testing.T) {
	for _, argv := range [][]string{{"--max", "2"}, {"--max=2"}, {"--max"}, {"--max", "2", "--max=3"}} {
		wantOptions(t, argv, Defaults, retired)
	}
}

func TestDiskFlagsInBothForms(t *testing.T) {
	wantOptions(t, []string{"--min-disk", "5", "--min-disk-gb=50"}, Thresholds{85, 20, 5, 50}, "")
	wantOptions(t, []string{"--min-disk-gb", "0", "--min-disk=0"}, Thresholds{85, 20, 0, 0}, "")
}

func TestBadDiskFlagsWarnAndUseTheDefault(t *testing.T) {
	for _, argv := range [][]string{{"--min-disk", "100"}, {"--min-disk", "-1"}, {"--min-disk-gb", "-5"}, {"--min-disk-gb", "many"}} {
		if _, warned := options(t, argv...); !regexp.MustCompile(`ignoring ` + argv[0] + ` `).MatchString(warned) {
			t.Errorf("%q warned %q", argv, warned)
		}
	}
}

func diskPath(t *testing.T, argv ...string) (string, string) {
	t.Helper()
	var w bytes.Buffer
	path, err := DiskPath(argv, rubyish.UTF8, &w, func() (string, error) { return "/pwd", nil })
	if err != nil {
		t.Fatalf("%q raised %v", argv, err)
	}
	return path, w.String()
}

func TestTheDiskPathFlag(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		want string
	}{{[]string{"--disk-path", "/data"}, "/data"}, {[]string{"--disk-path=/data"}, "/data"}, {nil, "/pwd"}, {[]string{"--disk-path"}, "/pwd"}} {
		if got, _ := diskPath(t, tc.argv...); got != tc.want {
			t.Errorf("%q = %q", tc.argv, got)
		}
	}
}

func TestADiskPathThatIsMissingOrAnOptionWarnsAndUsesTheCurrentDirectory(t *testing.T) {
	for _, argv := range [][]string{{"--disk-path"}, {"--disk-path", "--min-disk", "5"}, {"--disk-path", "-x"}} {
		if got, warned := diskPath(t, argv...); got != "/pwd" || !regexp.MustCompile(`ignoring --disk-path`).MatchString(warned) {
			t.Errorf("%q = %q %q", argv, got, warned)
		}
	}
}

func TestTheNewFlagsNeverReadAsTheRetiredOne(t *testing.T) {
	wantOptions(t, []string{"--max-cpu", "90", "--max-cpu=91"}, Thresholds{90, 20, 10, 20}, "")
	wantOptions(t, []string{"--max", "2", "--max-cpu", "90"}, Thresholds{90, 20, 10, 20}, retired)
}

// --- beyond the Ruby suite ------------------------------------------------------

// The exact form wins over an earlier = form and takes the next argument
// even when it is a flag; the = form's value holds no newline; an unknown
// flag is ignored; the retired line comes before any value warning.
func TestFlagLookupAsTheScriptDoesIt(t *testing.T) {
	wantOptions(t, []string{"--max-cpu=91", "--max-cpu", "90"}, Thresholds{90, 20, 10, 20}, "")
	wantOptions(t, []string{"--max-cpu=91", "--max-cpu=92"}, Thresholds{91, 20, 10, 20}, "")
	wantOptions(t, []string{"--max-cpu", "--min-mem", "5"}, Thresholds{85, 5, 10, 20},
		"load.rb: ignoring --max-cpu \"--min-mem\" (want a number in (0, 100]); using 85\n")
	wantOptions(t, []string{"--max-cpu=9\n0", "--frobnicate", "-max-cpu", "1"}, Defaults, "")
	wantOptions(t, []string{"--max-cpu=9_0", "--min-mem=0x5", "--min-disk= 5 ", "--min-disk-gb=1e400"}, Thresholds{90, 5, 5, 20},
		"load.rb: ignoring --min-disk-gb \"1e400\" (want a number in [0, ∞)); using 20\n")
	wantOptions(t, []string{"--max-cpu", "0", "--max", "2"}, Defaults,
		retired+"load.rb: ignoring --max-cpu \"0\" (want a number in (0, 100]); using 85\n")
	wantOptions(t, []string{"--max-cpu=", "--min-mem", "\x1b#{x}"}, Defaults,
		"load.rb: ignoring --max-cpu \"\" (want a number in (0, 100]); using 85\n"+
			"load.rb: ignoring --min-mem \"\\e\\#{x}\" (want a number in [0, 100)); using 20\n")
}

// An argument that is not valid in ARGV's encoding raises once a flag's
// exact form is absent (its regexp meets every argument); warnings before
// it stand. Under macOS's C locale ARGV is binary and nothing raises.
func TestAnInvalidArgumentRaisesInTheRegexp(t *testing.T) {
	var w bytes.Buffer
	_, err := Options([]string{"--max-cpu", "\xff"}, rubyish.UTF8, &w)
	if err == nil || w.String() != "load.rb: ignoring --max-cpu \"\\xFF\" (want a number in (0, 100]); using 85\n" {
		t.Errorf("UTF-8: %v %q", err, w.String())
	}
	w.Reset()
	got, err := Options([]string{"--max-cpu=\xc3\xa9", "\x01"}, rubyish.Binary, &w)
	if err != nil || got != Defaults || w.String() != "load.rb: ignoring --max-cpu \"\\xC3\\xA9\" (want a number in (0, 100]); using 85\n" {
		t.Errorf("binary: %v %q", err, w.String())
	}
	if _, err := Options([]string{"é"}, rubyish.ASCII, &w); err == nil {
		t.Error("US-ASCII did not raise")
	}
	if _, err := DiskPath([]string{"\xff"}, rubyish.UTF8, &w, nil); err == nil {
		t.Error("DiskPath did not raise")
	}
	all := []string{"--max-cpu", "1", "--min-mem", "1", "--min-disk", "1", "--min-disk-gb", "1", "--disk-path", "/d", "\xff"}
	if _, err := Options(all, rubyish.UTF8, &w); err != nil {
		t.Errorf("every exact form: %v", err)
	}
}
