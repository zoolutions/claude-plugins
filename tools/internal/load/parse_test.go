package load

import (
	"math"
	"math/big"
	"reflect"
	"strings"
	"testing"
)

func near(t *testing.T, got *float64, want, delta float64) {
	t.Helper()
	if got == nil {
		t.Errorf("got nil, want %v", want)
	} else if math.Abs(*got-want) > delta {
		t.Errorf("got %v, want %v ± %v", *got, want, delta)
	}
}

func isNil(t *testing.T, got *float64, what string) {
	t.Helper()
	if got != nil {
		t.Errorf("%s = %v, want nil", what, *got)
	}
}

// --- the macOS CPU sample: iostat -n 0 -c 2 -w 1 ---------------------------

const iostat = "        cpu    load average\n   us sy id   1m   5m   15m\n   21 14 66  44.18 39.95 38.76\n   40 50 11  44.18 39.95 38.76\n"

func TestIostatLastRowWins(t *testing.T) { near(t, ParseIostat(iostat), 89, 0.001) }

// The first row is the average since boot, not a sample.
func TestIostatOneRowIsNoSample(t *testing.T) {
	isNil(t, ParseIostat(strings.Join(lines(iostat)[:3], "")), "one row")
}

func TestIostatWithoutAnIdColumn(t *testing.T) {
	isNil(t, ParseIostat("     cpu\n us sy\n 21 14\n 40 50\n"), "no id")
}

func TestIostatGarbage(t *testing.T) {
	for _, text := range []string{"", "\xff\xfe", " us sy id\n 21 14 66\n 40 50 x\n"} {
		isNil(t, ParseIostat(text), text)
	}
}

// Beyond the Ruby suite: a last row shorter than the id column (Ruby's
// rows.last[idx] is nil), CRLF, and an idle share outside [0, 100].
func TestIostatShortLastRowAndOddShapes(t *testing.T) {
	isNil(t, ParseIostat(" us sy id\n 21 14 66\n 40 50\n"), "short row")
	near(t, ParseIostat(" us sy id\r\n 21 14 66\r\n 40 50 11\r\n"), 89, 0.001)
	isNil(t, ParseIostat(" us sy id\n 1 1 1\n 1 1 100.5\n"), "over 100")
	near(t, ParseIostat(" id\n 1\n 0x10\n"), 84, 0.001)
}

// --- the Linux CPU sample: /proc/stat and the cgroup quota -----------------

func TestProcStatCountsIowaitAsIdle(t *testing.T) {
	before := "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 2 3\n"
	after := "cpu  150 0 150 850 150 0 0 0 0 0\ncpu0 1 2 3\n"
	// Δtotal 300, Δ(idle + iowait) 200: one third busy.
	near(t, ProcStatCPU(before, after), 33.33, 0.01)
}

func TestProcStatZeroDeltaIsNil(t *testing.T) {
	line := "cpu  100 0 100 700 100 0 0 0\n"
	isNil(t, ProcStatCPU(line, line), "zero delta")
}

func TestProcStatShortOrBadLineIsNil(t *testing.T) {
	isNil(t, ProcStatCPU("cpu 1 2 3\n", "cpu 2 3 4\n"), "short")
	isNil(t, ProcStatCPU("intr 1 2 3 4 5 6 7 8\n", "intr 2 3 4 5 6 7 8 9\n"), "intr")
	isNil(t, ProcStatCPU("", ""), "nil")
}

// Beyond the Ruby suite: Integer() reads 010 as octal, a field past the
// eighth is ignored, sizes must agree, and bignums stay exact.
func TestProcStatFieldsAsRubyIntegers(t *testing.T) {
	if got := ProcStatFields("cpu 010 0 0 0 0\n"); got == nil || got[0].Int64() != 8 {
		t.Errorf("010 = %v", got)
	}
	if got := ProcStatFields("cpu 1 2 3 4 5 6 7 8 nope\n"); len(got) != 8 {
		t.Errorf("nine fields = %v", got)
	}
	if ProcStatFields("cpu 1 2 3 4 08\n") != nil || ProcStatFields(" cpu 1 2 3 4 5") == nil {
		t.Error("08 or a leading space")
	}
	isNil(t, ProcStatCPU("cpu 1 1 1 1 1\n", "cpu 2 2 2 2 2 2\n"), "sizes differ")
	huge := "cpu " + strings.Repeat("9", 30) + " 0 0 0 0\n"
	near(t, ProcStatCPU("cpu 0 0 0 0 0\n", huge), 100, 0.001)
}

func TestQuotaCPUHalfUsed(t *testing.T) {
	// 2-core quota, 1 s elapsed, 1 core-second used.
	got, err := QuotaCPU("200000 100000\n", big.NewInt(0), big.NewInt(1_000_000), fp(1.0))
	if err != nil {
		t.Fatal(err)
	}
	near(t, got, 50, 0.001)
}

func TestQuotaCPUOverTheQuotaCapsAt100(t *testing.T) {
	got, _ := QuotaCPU("100000 100000\n", big.NewInt(0), big.NewInt(3_000_000), fp(1.0))
	near(t, got, 100, 0.001)
}

func TestQuotaCPUWithoutAQuotaIsNil(t *testing.T) {
	for _, tc := range []struct {
		cpuMax        string
		before, after *big.Int
		elapsed       float64
	}{
		{"max 100000\n", big.NewInt(0), big.NewInt(1_000_000), 1.0},
		{"", big.NewInt(0), big.NewInt(1_000_000), 1.0},
		{"200000 100000\n", nil, big.NewInt(1_000_000), 1.0},
		{"200000 100000\n", big.NewInt(0), big.NewInt(1_000_000), 0.0},
	} {
		got, err := QuotaCPU(tc.cpuMax, tc.before, tc.after, &tc.elapsed)
		if err != nil {
			t.Fatal(err)
		}
		isNil(t, got, tc.cpuMax)
	}
}

func TestUsageUsec(t *testing.T) {
	if got, _ := UsageUsec("usage_usec 1234\nuser_usec 1000\n"); got == nil || got.Int64() != 1234 {
		t.Errorf("got %v", got)
	}
	for _, text := range []string{"user_usec 1000\n", ""} {
		if got, _ := UsageUsec(text); got != nil {
			t.Errorf("%q = %v", text, got)
		}
	}
	// Beyond the Ruby suite: Integer() of the capture raises on 08.
	if _, err := UsageUsec("usage_usec 08\n"); err == nil {
		t.Error("08 did not raise")
	}
}

// --- memory: Linux /proc/meminfo, the cgroup and PSI -----------------------

const meminfo = "MemTotal:       16000000 kB\nMemFree:         1000000 kB\nMemAvailable:    4000000 kB\n"

func TestMeminfoAvailableShare(t *testing.T) {
	got, _ := MeminfoFree(meminfo)
	near(t, got, 25, 0.001)
	for _, text := range []string{"MemTotal: 16000000 kB\n", "MemTotal: 0 kB\nMemAvailable: 0 kB\n", ""} {
		got, _ := MeminfoFree(text)
		isNil(t, got, text)
	}
}

func TestCgroupMemoryShare(t *testing.T) {
	// 1000 max, 700 current, 200 of it reclaimable page cache: 500 free of 1000.
	got, _ := CgroupFree("1000\n", "700\n", "anon 500\ninactive_file 200\n")
	near(t, got, 50, 0.001)
	for _, tc := range [][3]string{{"max\n", "700\n", "inactive_file 200\n"}, {"1000\n", "", "inactive_file 200\n"},
		{"1000\n", "700\n", "anon 500\n"}, {"garbage", "700\n", "inactive_file 200\n"}} {
		got, _ := CgroupFree(tc[0], tc[1], tc[2])
		isNil(t, got, tc[0])
	}
}

func TestCgroupMemoryShareStaysWithin0And100(t *testing.T) {
	got, _ := CgroupFree("1000\n", "1500\n", "inactive_file 0\n")
	near(t, got, 0, 0.001)
	got, _ = CgroupFree("1000\n", "100\n", "inactive_file 200\n")
	near(t, got, 100, 0.001)
}

func TestPSISomeAvg10(t *testing.T) {
	near(t, PSI("some avg10=14.20 avg60=3.00 avg300=1.00 total=12345\nfull avg10=2.00 avg60=0.00 avg300=0.00 total=1\n"), 14.2, 0.001)
	for _, text := range []string{"full avg10=2.00 avg60=0.00\n", "some avg10=nope\n", ""} {
		isNil(t, PSI(text), text)
	}
}

// Beyond the Ruby suite: the raises the script's rescues turn into nil, a
// PSI past the float range, the last avg10 of a some line, \v as space.
func TestMemoryParsersRaiseAsRubyDoes(t *testing.T) {
	if _, err := MeminfoFree("MemTotal: 10\nMemAvailable: 08\n"); err == nil {
		t.Error("meminfo 08 did not raise")
	}
	if got, _ := MeminfoFree("MemTotal: 010\nMemAvailable: 010\n"); got == nil || *got != 80 {
		t.Errorf("MemTotal is to_i (10), MemAvailable Integer() (8): %v", got)
	}
	big := strings.Repeat("9", 400)
	if _, err := MeminfoFree("MemTotal: " + big + "\nMemAvailable: " + big + "\n"); err == nil {
		t.Error("NaN in [x, 100.0].min did not raise")
	}
	if _, err := CgroupFree("10\n", "5\n", "inactive_file 09\n"); err == nil {
		t.Error("cgroup 09 did not raise")
	}
	if _, err := CgroupFree(big+"\n", "0\n", "inactive_file 0\n"); err == nil {
		t.Error("NaN clamp did not raise")
	}
	if got := PSI("some avg10=1e400\n"); got == nil || !math.IsInf(*got, 1) {
		t.Errorf("1e400 = %v", got)
	}
	near(t, PSI("some avg10=1 x avg10=2.5\n"), 2.5, 0)
	near(t, PSI("some\vavg10=3\n"), 3, 0)
	isNil(t, PSI("something avg10=3\n"), "something")
	isNil(t, PSI("some avg10=3\x00\n"), "a NUL")
}

// --- the load average --------------------------------------------------------

func TestParsesTheMacosSysctlShape(t *testing.T) { near(t, Parse("{ 2.44 9.86 15.56 }"), 2.44, 0.001) }

func TestParsesTheLinuxProcLoadavgShape(t *testing.T) {
	near(t, Parse("0.52 0.58 0.59 1/389 12345\n"), 0.52, 0.001)
}

func TestParsesACommaDecimal(t *testing.T) { near(t, Parse("{ 2,44 9,86 15,56 }"), 2.44, 0.001) }

func TestOddBytesParseToNil(t *testing.T) { isNil(t, Parse("\xff\xfe load"), "odd bytes") }

func TestGarbageParsesToNil(t *testing.T) {
	for _, text := range []string{"", "sysctl: unknown oid"} {
		isNil(t, Parse(text), text)
	}
}

// Beyond the Ruby suite: \A stays anchored, \v and CRLF are space, NBSP is not.
func TestParseAnchorsAndSpaces(t *testing.T) {
	near(t, Parse("\v\r\n{ 3.5"), 3.5, 0)
	isNil(t, Parse("x 1.0"), "unanchored")
	isNil(t, Parse("\u00a01.0"), "NBSP")
	near(t, Parse("7."), 7, 0)
	if got := Parse("9" + strings.Repeat("9", 400)); got == nil || !math.IsInf(*got, 1) {
		t.Errorf("400 digits = %v", got)
	}
}

// --- cores and cgroups -----------------------------------------------------------

func TestTheProcessCgroupAndItsAncestorsInnermostFirst(t *testing.T) {
	if got := CgroupDirs("0::/user.slice/session-1.scope\n", "/cg"); !reflect.DeepEqual(got, []string{"/cg/user.slice/session-1.scope", "/cg/user.slice", "/cg"}) {
		t.Errorf("got %q", got)
	}
	if got := CgroupDirs("0::/\n", "/cg"); !reflect.DeepEqual(got, []string{"/cg"}) {
		t.Errorf("got %q", got)
	}
}

func TestNoCgroupV2LineOrAnEscapingPathReadsTheRootOnly(t *testing.T) {
	for _, text := range []string{"12:memory:/docker/abc\n", "", "0::/../../host.slice\n", "0::/a/./b\n", "0::/a b\n", "0::/a\r\n"} {
		if got := CgroupDirs(text, "/cg"); !reflect.DeepEqual(got, []string{"/cg"}) {
			t.Errorf("%q: got %q", text, got)
		}
	}
	if got := CgroupDirs("1:cpu:/x\n0::/a//b/\n", "/cg/"); !reflect.DeepEqual(got, []string{"/cg/a/b", "/cg/a", "/cg/"}) {
		t.Errorf("a later line, doubled slashes, a root with a slash: got %q", got)
	}
}

// --- disk: df -Pk ------------------------------------------------------------------

const (
	macosDF = "Filesystem   1024-blocks      Used Available Capacity  Mounted on\n" +
		"/dev/disk3s5   971350180 520000000 400000000    57%    /System/Volumes/Data\n"
	linuxDF = "Filesystem     1024-blocks      Used Available Capacity Mounted on\n" +
		"/dev/nvme0n1p2   102400000  92160000  10240000      91% /\n"
	wrappedDF = "Filesystem                                                1024-blocks     Used Available Capacity Mounted on\n" +
		"//user@some-very-long-network-host.example.com/share/path\n" +
		"                                                             1000000   400000    600000      40% /Volumes/My Share\n"
)

func parseDF(t *testing.T, text string) *Disk {
	t.Helper()
	d, err := ParseDF(text)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestParseDFMacos(t *testing.T) {
	d := parseDF(t, macosDF)
	near(t, &d.Pct, 100.0*400_000_000/920_000_000, 0.001)
	near(t, &d.GB, 400_000_000/1024.0/1024, 0.001)
}

func TestParseDFLinux(t *testing.T) {
	d := parseDF(t, linuxDF)
	near(t, &d.Pct, 10, 0.001)
	near(t, &d.GB, 9.766, 0.001)
}

func TestParseDFWithAWrappedDeviceNameAndAMountWithASpace(t *testing.T) {
	d := parseDF(t, wrappedDF)
	near(t, &d.Pct, 60, 0.001)
	near(t, &d.GB, 600_000/1024.0/1024, 0.001)
}

func TestParseDFGarbageIsNil(t *testing.T) {
	for _, text := range []string{"", "Filesystem 1024-blocks Used Available Capacity Mounted on\n", "no such file\n",
		"Filesystem a b c d e\n/dev/x 0 0 0 0% /\n"} {
		if d := parseDF(t, text); d != nil {
			t.Errorf("%q = %+v", text, d)
		}
	}
	// Beyond the Ruby suite: Integer() of a capture raises on 08.
	if _, err := ParseDF("h\n/dev/x 1 08 1 1% /\n"); err == nil {
		t.Error("08 did not raise")
	}
}
