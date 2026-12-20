package load

import (
	"bytes"
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

func macos() *sysfake.Fake {
	f := sysfake.New()
	f.OS, f.CPUs, f.Cwd = "darwin", 12, "/work"
	f.Dirs["/work"] = true
	f.Env["LANG"] = "en_US.UTF-8"
	f.Dirs["/usr/share/locale/en_US.UTF-8"] = true
	f.Files["/usr/share/locale/en_US.UTF-8/LC_CTYPE"] = nil
	f.Script(sysResult("1\n", 0), "sysctl", "-n", "kern.memorystatus_vm_pressure_level")
	f.Script(sysResult("45\n", 0), "sysctl", "-n", "kern.memorystatus_level")
	f.Script(sysResult(iostat, 0), "iostat", "-n", "0", "-c", "2", "-w", "1")
	f.Script(sysResult("{ 39.50 9.86 15.56 }\n", 0), "sysctl", "-n", "vm.loadavg")
	f.Script(sysResult(macosDF, 0), "df", "-Pk", "--", "/work")
	return f
}

func runLoad(f *sysfake.Fake, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	code := Run(f, args, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}

func ran(f *sysfake.Fake) []string {
	var out []string
	for _, r := range f.Runs {
		out = append(out, strings.Join(r.Argv, " "))
	}
	return out
}

func TestRunPrintsTheLineInTheScriptsOrder(t *testing.T) {
	f := macos()
	stdout, stderr, code := runLoad(f)
	if stdout != "cpu 89% · mem 45% free · disk 43% free · load 39.5/12 — busy (cpu over 85%)\n" || stderr != "" || code != 3 {
		t.Errorf("got %q %q %d", stdout, stderr, code)
	}
	want := []string{"sysctl -n kern.memorystatus_vm_pressure_level", "sysctl -n kern.memorystatus_level",
		"iostat -n 0 -c 2 -w 1", "sysctl -n vm.loadavg", "df -Pk -- /work"}
	if got := ran(f); !reflect.DeepEqual(got, want) {
		t.Errorf("ran %q", got)
	}
	for _, r := range f.Runs {
		if !reflect.DeepEqual(r.Env, []string{"LC_ALL=C"}) {
			t.Errorf("%q ran with %q", r.Argv, r.Env)
		}
	}
}

func TestRunWithFlags(t *testing.T) {
	f := macos()
	f.Script(sysResult(linuxDF, 0), "df", "-Pk", "--", "/data")
	stdout, stderr, code := runLoad(f, "--max-cpu", "95", "--max", "2", "--disk-path", "/data", "--min-disk-gb", "5")
	if stdout != "cpu 89% · mem 45% free · disk 10% free · load 39.5/12 — ok\n" || stderr != retired || code != 0 {
		t.Errorf("got %q %q %d", stdout, stderr, code)
	}
}

// Nothing readable is unknown, exit 0: the caller spawns.
func TestRunWithNothingReadableIsUnknown(t *testing.T) {
	f := sysfake.New()
	f.OS = "windows"
	stdout, _, code := runLoad(f)
	if stdout != "cpu unknown · mem unknown · disk unknown · load unknown — unknown\n" || code != 0 {
		t.Errorf("got %q %d", stdout, code)
	}
}

// The disk-path warning comes after the sample; an argument that is not
// UTF-8 under a UTF-8 locale ends the run with exit 1 and no line.
func TestRunWarningsAndRaises(t *testing.T) {
	f := macos()
	stdout, stderr, code := runLoad(f, "--disk-path", "", "--min-mem", "x")
	if stdout == "" || code != 3 || stderr != "load.rb: ignoring --min-mem \"x\" (want a number in [0, 100)); using 20\n"+
		"load.rb: ignoring --disk-path \"\" (want a path); using the current directory\n" {
		t.Errorf("got %q %q %d", stdout, stderr, code)
	}
	f = macos()
	stdout, stderr, code = runLoad(f, "\xff")
	if stdout != "" || code != 1 || !strings.Contains(stderr, "invalid byte sequence in UTF-8") || len(f.Runs) != 0 {
		t.Errorf("got %q %q %d %q", stdout, stderr, code, ran(f))
	}
	// Under the C locale macOS's ARGV is binary: no raise, \x escapes.
	f = macos()
	delete(f.Env, "LANG")
	stdout, stderr, code = runLoad(f, "--max-cpu", "\x01\xff")
	if stdout == "" || code != 3 || stderr != "load.rb: ignoring --max-cpu \"\\x01\\xFF\" (want a number in (0, 100]); using 85\n" {
		t.Errorf("C locale: %q %q %d", stdout, stderr, code)
	}
	// Every exact form present: only --disk-path's regexp meets the byte,
	// after the sample.
	f = macos()
	stdout, _, code = runLoad(f, "--max-cpu", "1", "--min-mem", "1", "--min-disk", "1", "--min-disk-gb", "1", "\xff")
	if stdout != "" || code != 1 || len(f.Runs) != 4 {
		t.Errorf("got %q %d %q", stdout, code, ran(f))
	}
}

// A getcwd that fails raises in Dir.pwd; a symlinked cwd is resolved.
func TestRunPwd(t *testing.T) {
	f := macos()
	f.Links["/link"] = "/work"
	f.Cwd = "/link"
	if stdout, _, _ := runLoad(f); !strings.Contains(stdout, "disk 43% free") {
		t.Errorf("symlinked cwd: %q %q", stdout, ran(f))
	}
	if got, err := pwd(&brokenCwd{macos()}); got != "" || err == nil {
		t.Errorf("pwd = %q %v", got, err)
	}
}

// macOS's getcwd still names a removed directory, where Ruby's getcwd(3)
// raises: exit 1, nothing on stdout and no df.
func TestRunInARemovedDirectoryRaises(t *testing.T) {
	f := macos()
	f.Cwd = "/gone"
	stdout, stderr, code := runLoad(f)
	if code != 1 || stdout != "" || !strings.Contains(stderr, "Errno::ENOENT") {
		t.Errorf("= %d %q %q", code, stdout, stderr)
	}
	for _, c := range ran(f) {
		if strings.HasPrefix(c, "df ") {
			t.Errorf("ran %q", c)
		}
	}
}

// Linux's getcwd itself fails in a removed directory; a path it does give
// that Realpath cannot find (an ancestor mounted over since) is Ruby's
// Dir.pwd as it is.
func TestPwdOnLinuxKeepsAPathRealpathCannotFind(t *testing.T) {
	f := macos()
	f.OS = "linux"
	f.Cwd = "/gone"
	if got, err := pwd(f); got != "/gone" || err != nil {
		t.Errorf("pwd = %q %v", got, err)
	}
}

// An ancestor without search permission: macOS's getcwd(3) fails with
// EACCES, so Ruby raises; Linux's getcwd still answers, so Ruby goes on.
func TestPwdUnderAnUnsearchableAncestor(t *testing.T) {
	got, err := pwd(&deniedRealpath{macos()})
	var raise *Raise
	if got != "" || !errors.As(err, &raise) || raise.Class != "Errno::EACCES" {
		t.Errorf("macOS: pwd = %q %v", got, err)
	}
	linux := macos()
	linux.OS = "linux"
	if got, err := pwd(&deniedRealpath{linux}); got != "/work" || err != nil {
		t.Errorf("Linux: pwd = %q %v", got, err)
	}
}

// On macOS Dir.pwd composes the path: df gets the NFC spelling.
func TestRunComposesTheWorkingDirectoryOnMacOS(t *testing.T) {
	f := macos()
	f.Cwd = "/e\u0301t\u00e9"
	f.Dirs[f.Cwd] = true
	runLoad(f)
	if got := ran(f); got[len(got)-1] != "df -Pk -- /\u00e9t\u00e9" {
		t.Errorf("ran %q", got)
	}
}

type deniedRealpath struct{ *sysfake.Fake }

func (d *deniedRealpath) Getwd() (string, error) { return "/work", nil }

func (d *deniedRealpath) Realpath(string) (string, error) { return "", fs.ErrPermission }

type brokenCwd struct{ *sysfake.Fake }

func (b *brokenCwd) Getwd() (string, error) { return "", errENOENT }

// read_disk's path defaults to Dir.pwd; here main passes disk_path's.
func TestReadDiskDefaultsToTheCurrentDirectory(t *testing.T) {
	f := macos()
	f.Cwd = "/elsewhere"
	f.Dirs["/elsewhere"] = true
	runLoad(f)
	if got := ran(f); got[len(got)-1] != "df -Pk -- /elsewhere" {
		t.Errorf("ran %q", got)
	}
}
