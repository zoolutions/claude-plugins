package load

import (
	"errors"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	"github.com/zoolutions/claude-plugins/tools/internal/sys"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

const darwin, linux = "arm64-darwin27", "x86_64-linux"

var errENOENT = errors.New("no such file or directory")

// runner answers each command from a table: a missing entry fails the
// command, as a missing tool or an unknown sysctl name does (exit non-zero).
func runner(table map[string]string) func(argv ...string) (string, error) {
	return func(argv ...string) (string, error) {
		return table[strings.Join(argv, " ")], nil
	}
}

// missing is a runner whose commands cannot start (Errno::ENOENT).
func missing(argv ...string) (string, error) { return "", errENOENT }

// env is an Env on an in-memory file system that fails a test which sleeps
// or reads the clock, unless the test sets those.
func env(t *testing.T, platform string, files map[string]string) (Env, *sysfake.Fake) {
	f := sysfake.New()
	for path, text := range files {
		f.Files[path] = []byte(text)
	}
	return Env{
		Platform:    platform,
		Run:         func(argv ...string) (string, error) { t.Fatalf("ran %q", argv); return "", nil },
		ReadFile:    f.ReadFile,
		Sleep:       func(int) { t.Fatal("slept") },
		Clock:       func() float64 { t.Fatal("read the clock"); return 0 },
		NumCPU:      12,
		ProcLoadavg: "/proc/loadavg", ProcStat: "/proc/stat", Meminfo: "/proc/meminfo", ProcPressure: "/proc/pressure/memory",
		ProcCgroup: "/proc/self/cgroup", CgroupRoot: "/sys/fs/cgroup",
	}, f
}

// --- the macOS CPU sample -----------------------------------------------------

func TestMacosCPUReadsIostatWithoutSleeping(t *testing.T) {
	e, _ := env(t, darwin, nil)
	e.Run = runner(map[string]string{"iostat -n 0 -c 2 -w 1": iostat})
	near(t, ReadCPU(e), 89, 0.001)
}

func TestMacosCPUWithAFailingIostatIsNil(t *testing.T) {
	e, _ := env(t, darwin, nil)
	e.Run = runner(nil)
	isNil(t, ReadCPU(e), "failing iostat")
	e.Run = missing
	isNil(t, ReadCPU(e), "missing iostat")
}

// --- the Linux CPU sample -----------------------------------------------------

type level struct {
	cpuStat []string
	cpuMax  string
}

// linuxCPU writes the "after" files inside the injected sleep, so one
// sample spans it. levels: the cgroup and its ancestors, innermost first.
func linuxCPU(t *testing.T, stat [2]string, levels ...level) (*float64, []int) {
	t.Helper()
	if len(levels) == 0 {
		levels = []level{{}}
	}
	e, f := env(t, linux, map[string]string{"/t/stat": stat[0]})
	e.ProcStat = "/t/stat"
	for i, l := range levels {
		cg := "/t/cg" + strings.Repeat("/child", len(levels)-1-i)
		e.Cgroups = append(e.Cgroups, cg)
		f.Dirs[cg] = true
		if l.cpuStat != nil {
			f.Files[cg+"/cpu.stat"] = []byte(l.cpuStat[0])
		}
		if l.cpuMax != "" {
			f.Files[cg+"/cpu.max"] = []byte(l.cpuMax)
		}
	}
	clock := []float64{10.0, 11.0}
	e.Clock = func() float64 {
		if len(clock) == 0 {
			t.Fatal("the clock was read a third time")
		}
		c := clock[0]
		clock = clock[1:]
		return c
	}
	var slept []int
	e.Sleep = func(seconds int) {
		slept = append(slept, seconds)
		f.Files["/t/stat"] = []byte(stat[1])
		for i, l := range levels {
			if l.cpuStat != nil {
				f.Files[e.Cgroups[i]+"/cpu.stat"] = []byte(l.cpuStat[1])
			}
		}
	}
	return ReadCPU(e), slept
}

var hostStat = [2]string{"cpu  100 0 100 700 100 0 0 0\n", "cpu  150 0 150 850 150 0 0 0\n"}

func TestLinuxCPUReadsAQuotaSetOnAnAncestor(t *testing.T) {
	cpu, _ := linuxCPU(t, hostStat,
		level{[]string{"usage_usec 0\n", "usage_usec 100000\n"}, "max 100000\n"},
		level{[]string{"usage_usec 0\n", "usage_usec 900000\n"}, "100000 100000\n"},
		level{})
	near(t, cpu, 90, 0.001)
}

func TestLinuxCPUHostOnlySleepsOnce(t *testing.T) {
	cpu, slept := linuxCPU(t, hostStat)
	near(t, cpu, 33.33, 0.01)
	if !reflect.DeepEqual(slept, []int{1}) {
		t.Errorf("slept %v", slept)
	}
}

func TestLinuxCPUTakesTheHigherOfHostAndQuota(t *testing.T) {
	cpu, _ := linuxCPU(t, hostStat, level{[]string{"usage_usec 0\n", "usage_usec 1500000\n"}, "200000 100000\n"})
	near(t, cpu, 75, 0.001)
	cpu, _ = linuxCPU(t, hostStat, level{[]string{"usage_usec 0\n", "usage_usec 200000\n"}, "200000 100000\n"})
	near(t, cpu, 33.33, 0.01)
}

func TestLinuxCPUUnreadableIsNil(t *testing.T) {
	e, _ := env(t, linux, nil)
	e.ProcStat, e.Cgroups = "/nonexistent/stat", []string{"/nonexistent/cg"}
	e.Clock = func() float64 { return 0 }
	isNil(t, ReadCPU(e), "unreadable")
}

func TestAnUnsupportedPlatformReadsNoCPUOrMemory(t *testing.T) {
	e, _ := env(t, "x64-mingw32", nil)
	isNil(t, ReadCPU(e), "cpu")
	if m := ReadMem(e); m != (Mem{}) {
		t.Errorf("mem = %+v", m)
	}
}

// Beyond the Ruby suite: a quota cgroup alone still samples, an 08 in
// cpu.stat raises inside the rescue (nil), and a NaN figure among two.
func TestLinuxCPURaisesInsideTheRescue(t *testing.T) {
	cpu, _ := linuxCPU(t, [2]string{"", ""}, level{[]string{"usage_usec 0\n", "usage_usec 500000\n"}, "100000 100000\n"})
	near(t, cpu, 50, 0.001)
	cpu, _ = linuxCPU(t, hostStat, level{[]string{"usage_usec 0\n", "usage_usec 08\n"}, "100000 100000\n"})
	isNil(t, cpu, "08 after the sleep")
	huge := strings.Repeat("9", 400)
	cpu, _ = linuxCPU(t, [2]string{"cpu 0 0 0 0 0\n", "cpu 0 0 0 " + huge + " " + huge + "\n"},
		level{[]string{"usage_usec 0\n", "usage_usec 1\n"}, "100000 100000\n"})
	isNil(t, cpu, "NaN among two")
}

// --- memory: macOS sysctl --------------------------------------------------------

func macosMem(t *testing.T, level, pressure string) Mem {
	table := map[string]string{}
	if level != "" {
		table["sysctl -n kern.memorystatus_level"] = level + "\n"
	}
	if pressure != "" {
		table["sysctl -n kern.memorystatus_vm_pressure_level"] = pressure + "\n"
	}
	e, _ := env(t, darwin, nil)
	e.Run = runner(table)
	return ReadMem(e)
}

func wantMem(t *testing.T, got Mem, mem *float64, pressure *int, psi *float64) {
	t.Helper()
	if !reflect.DeepEqual(got, Mem{Mem: mem, Pressure: pressure, PSI: psi}) {
		t.Errorf("got %s", got)
	}
}

func (m Mem) String() string {
	show := func(v any) string {
		switch p := v.(type) {
		case *float64:
			if p != nil {
				return strings.TrimRight(strings.TrimRight(Number(*p), "0"), ".")
			}
		case *int:
			if p != nil {
				return string(rune('0' + *p))
			}
		}
		return "nil"
	}
	return "{mem: " + show(m.Mem) + ", pressure: " + show(m.Pressure) + ", psi: " + show(m.PSI) + "}"
}

func TestMacosMemoryLevelAndPressure(t *testing.T) {
	wantMem(t, macosMem(t, "45", "1"), fp(45), ip(1), nil)
	wantMem(t, macosMem(t, "45", "2"), fp(45), ip(2), nil)
	wantMem(t, macosMem(t, "45", "4"), fp(45), ip(4), nil)
}

func TestMacosAFailingSysctlReadsNilForThatFigure(t *testing.T) {
	wantMem(t, macosMem(t, "", "4"), nil, ip(4), nil)
	wantMem(t, macosMem(t, "45", ""), fp(45), nil, nil)
	wantMem(t, macosMem(t, "", ""), nil, nil, nil)
}

func TestMacosGarbageSysctlOutputReadsNil(t *testing.T) {
	wantMem(t, macosMem(t, "unknown oid", "x"), nil, nil, nil)
	wantMem(t, macosMem(t, "140", "3"), nil, nil, nil)
}

// Beyond the Ruby suite: a sysctl that cannot start raises, and the rescue
// nils both figures; the pressure sysctl runs first, so a failing one still
// lets the level read.
func TestMacosAMissingSysctlNilsBothFigures(t *testing.T) {
	e, _ := env(t, darwin, nil)
	var ran []string
	e.Run = func(argv ...string) (string, error) {
		ran = append(ran, strings.Join(argv, " "))
		if strings.HasSuffix(argv[2], "pressure_level") {
			return "4\n", nil
		}
		return "", errENOENT
	}
	wantMem(t, ReadMem(e), nil, nil, nil)
	if want := []string{"sysctl -n kern.memorystatus_vm_pressure_level", "sysctl -n kern.memorystatus_level"}; !reflect.DeepEqual(ran, want) {
		t.Errorf("ran %q", ran)
	}
	e.Run = missing
	wantMem(t, ReadMem(e), nil, nil, nil)
	wantMem(t, macosMem(t, " \x0045\x00 ", "0x4"), fp(45), ip(4), nil)
}

// --- memory: Linux /proc/meminfo, the cgroup and PSI -----------------------------

// linuxMem: files by name (meminfo, proc.pressure, and the cgroup's own
// memory.*), parent the same names for its parent.
func linuxMem(t *testing.T, files, parent map[string]string) Mem {
	e, f := env(t, linux, nil)
	e.Meminfo, e.ProcPressure = "/t/meminfo", "/t/proc.pressure"
	e.Cgroups = []string{"/t/cg/child", "/t/cg"}
	f.Dirs["/t/cg/child"] = true
	for name, text := range files {
		if name == "meminfo" || name == "proc.pressure" {
			f.Files["/t/"+name] = []byte(text)
		} else {
			f.Files["/t/cg/child/"+name] = []byte(text)
		}
	}
	for name, text := range parent {
		f.Files["/t/cg/"+name] = []byte(text)
	}
	return ReadMem(e)
}

func TestLinuxMemoryReadsALimitAndPressureSetOnAnAncestor(t *testing.T) {
	m := linuxMem(t, map[string]string{"meminfo": meminfo, "memory.max": "max\n"},
		map[string]string{"memory.max": "1000\n", "memory.current": "950\n", "memory.stat": "inactive_file 0\n",
			"memory.pressure": "some avg10=12.00 avg60=0 avg300=0 total=1\n"})
	near(t, m.Mem, 5, 0.001)
	near(t, m.PSI, 12, 0.001)
}

func TestLinuxMemoryTakesTheLowerShareAndTheHigherPSI(t *testing.T) {
	m := linuxMem(t, map[string]string{"meminfo": meminfo, "memory.max": "1000\n", "memory.current": "900\n",
		"memory.stat": "inactive_file 0\n", "proc.pressure": "some avg10=2.50 avg60=0 avg300=0 total=1\n",
		"memory.pressure": "some avg10=14.20 avg60=0 avg300=0 total=1\n"}, nil)
	near(t, m.Mem, 10, 0.001)
	near(t, m.PSI, 14.2, 0.001)
	if m.Pressure != nil {
		t.Errorf("pressure %v", *m.Pressure)
	}
	m = linuxMem(t, map[string]string{"meminfo": meminfo, "memory.max": "1000\n", "memory.current": "100\n",
		"memory.stat": "inactive_file 0\n", "proc.pressure": "some avg10=14.20 avg60=0 avg300=0 total=1\n",
		"memory.pressure": "some avg10=2.50 avg60=0 avg300=0 total=1\n"}, nil)
	near(t, m.Mem, 25, 0.001)
	near(t, m.PSI, 14.2, 0.001)
}

func TestLinuxMemoryWithMissingAndMalformedFiles(t *testing.T) {
	wantMem(t, linuxMem(t, map[string]string{"meminfo": meminfo, "memory.max": "max\n", "proc.pressure": "garbage",
		"memory.pressure": "\xff\xfe"}, nil), fp(25), nil, nil)
	wantMem(t, linuxMem(t, nil, nil), nil, nil, nil)
}

// Beyond the Ruby suite: an Integer() that raises in any cgroup nils every
// figure, PSI included.
func TestLinuxMemoryARaiseNilsEveryFigure(t *testing.T) {
	wantMem(t, linuxMem(t, map[string]string{"meminfo": meminfo, "proc.pressure": "some avg10=3\n"},
		map[string]string{"memory.max": "10\n", "memory.current": "1\n", "memory.stat": "inactive_file 08\n"}), nil, nil, nil)
}

// --- the load average --------------------------------------------------------------

func TestOddBytesInProcLoadavgReadNil(t *testing.T) {
	e, _ := env(t, linux, map[string]string{"/proc/loadavg": "\xff\xfe\n"})
	isNil(t, ReadLoad(e), "odd bytes")
}

func TestReadsTheLoadThroughTheRunnerOnMacos(t *testing.T) {
	e, _ := env(t, darwin, nil)
	e.Run = runner(map[string]string{"sysctl -n vm.loadavg": "{ 2.44 9.86 15.56 }\n"})
	near(t, ReadLoad(e), 2.44, 0.001)
	e.Run = runner(nil)
	isNil(t, ReadLoad(e), "failing sysctl")
	e.Run = missing
	isNil(t, ReadLoad(e), "missing sysctl")
}

func TestReadsAProcLoadavgFileOnLinux(t *testing.T) {
	e, _ := env(t, linux, map[string]string{"/proc/loadavg": "3.25 1.00 0.50 2/400 999\n"})
	near(t, ReadLoad(e), 3.25, 0.001)
}

func TestAMissingProcFileReadsNil(t *testing.T) {
	e, _ := env(t, linux, nil)
	isNil(t, ReadLoad(e), "missing")
}

func TestAnUnsupportedPlatformReadsNoLoad(t *testing.T) {
	e, _ := env(t, "x64-mingw32", nil)
	isNil(t, ReadLoad(e), "mingw")
}

// --- cores ---------------------------------------------------------------------------

func cores(t *testing.T, n int, cpuMax ...string) int {
	e, f := env(t, linux, nil)
	e.NumCPU = n
	for i, text := range cpuMax {
		dir := "/cg/" + string(rune('a'+i))
		e.Cgroups = append(e.Cgroups, dir)
		if text != "" {
			f.Files[dir+"/cpu.max"] = []byte(text)
		}
	}
	return Cores(e)
}

func TestACgroupCPUQuotaLowersTheCoreCount(t *testing.T) {
	for _, tc := range []struct {
		n      int
		cpuMax string
		want   int
	}{{64, "200000 100000\n", 2}, {64, "150000 100000\n", 2}, {4, "800000 100000\n", 4}} {
		if got := cores(t, tc.n, tc.cpuMax); got != tc.want {
			t.Errorf("%q on %d: %d, want %d", tc.cpuMax, tc.n, got, tc.want)
		}
	}
}

func TestTheTightestQuotaOnAnyAncestorSetsTheCoreCount(t *testing.T) {
	if got := cores(t, 64, "max 100000\n", "300000 100000\n", "800000 100000\n"); got != 3 {
		t.Errorf("got %d", got)
	}
}

func TestNoCgroupQuotaKeepsTheCoreCount(t *testing.T) {
	for _, text := range []string{"max 100000\n", "garbage", ""} {
		if got := cores(t, 12, text); got != 12 {
			t.Errorf("%q: %d", text, got)
		}
	}
}

// Beyond the Ruby suite: a quota too big for a float (Inf, or Inf/Inf)
// fails Float#ceil, and the rescue keeps the core count over every limit.
func TestAnInfiniteQuotaKeepsTheCoreCount(t *testing.T) {
	huge := strings.Repeat("9", 400)
	if got := cores(t, 12, "100000 100000\n", huge+" 1\n"); got != 12 {
		t.Errorf("Inf: %d", got)
	}
	if got := cores(t, 12, huge+" "+huge+"\n"); got != 12 {
		t.Errorf("NaN: %d", got)
	}
	e, f := env(t, linux, map[string]string{"/proc/self/cgroup": "0::/a\n", "/sys/fs/cgroup/cpu.max": "200000 100000\n"})
	f.Dirs["/sys/fs/cgroup/a"] = true
	if got := Cores(e); got != 2 {
		t.Errorf("the process's cgroups: %d", got)
	}
}

// --- disk -----------------------------------------------------------------------------

func TestReadDiskRunsDFOnThePath(t *testing.T) {
	e, _ := env(t, linux, nil)
	var seen []string
	e.Run = func(argv ...string) (string, error) { seen = argv; return linuxDF, nil }
	d := ReadDisk(e, "/work/tree")
	near(t, &d.Pct, 10, 0.001)
	if !reflect.DeepEqual(seen, []string{"df", "-Pk", "--", "/work/tree"}) {
		t.Errorf("ran %q", seen)
	}
}

func TestDFGetsThePathAfterASeparator(t *testing.T) {
	e, _ := env(t, linux, nil)
	var seen []string
	e.Run = func(argv ...string) (string, error) { seen = argv; return "", nil }
	ReadDisk(e, "-x")
	if !reflect.DeepEqual(seen, []string{"df", "-Pk", "--", "-x"}) {
		t.Errorf("ran %q", seen)
	}
}

func TestAFailingDFReadsNil(t *testing.T) {
	e, _ := env(t, linux, nil)
	e.Run = runner(nil)
	if ReadDisk(e, "/x") != nil {
		t.Error("failing df")
	}
	e.Run = missing
	if ReadDisk(e, "/x") != nil {
		t.Error("missing df")
	}
	e.Run = runner(map[string]string{"df -Pk -- /x": "h\n/dev/x 1 08 1 1% /\n"})
	if ReadDisk(e, "/x") != nil {
		t.Error("a raise inside the rescue")
	}
}

// NewEnv runs each command with LC_ALL=C and tells a command that could
// not start (an error) from one that failed ("").
func TestNewEnvRunsInTheCLocale(t *testing.T) {
	f := sysfake.New()
	f.Script(sysResult("out", 0), "a")
	f.Script(sysResult("ignored", 1), "b")
	e := NewEnv(f)
	if out, err := e.Run("a"); out != "out" || err != nil {
		t.Errorf("a = %q %v", out, err)
	}
	if out, err := e.Run("b"); out != "" || err != nil {
		t.Errorf("b = %q %v", out, err)
	}
	if _, err := e.Run("c"); err == nil {
		t.Error("c started")
	}
	if !reflect.DeepEqual(f.Runs[0].Env, []string{"LC_ALL=C"}) {
		t.Errorf("env %q", f.Runs[0].Env)
	}
	if e.Clock() != 0 {
		t.Error("the clock starts at 0")
	}
	e.Sleep(1)
	if e.Clock() != 1 {
		t.Error("the clock moves with the sleep")
	}
	if _, err := e.ReadFile("/nope"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile: %v", err)
	}
}

func sysResult(out string, code int) sys.RunResult {
	return sys.RunResult{Stdout: []byte(out), ExitCode: code}
}
