package load

import (
	"math"
	"math/big"
	"strings"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys"
)

// Env is what the script's keyword arguments inject: the platform, the
// command runner, the files, the sleep, the clock and the core count.
type Env struct {
	Platform string                               // contains "darwin" or "linux", or neither
	Run      func(argv ...string) (string, error) // RUN: stdout on exit 0, "" (nil) on another exit, an error when it cannot start
	ReadFile func(path string) ([]byte, error)
	Sleep    func(seconds int)
	Clock    func() float64 // monotonic seconds
	NumCPU   int            // Etc.nprocessors

	ProcLoadavg, ProcStat, Meminfo, ProcPressure, ProcCgroup, CgroupRoot string
	Cgroups                                                              []string // nil: the process's, from ProcCgroup
}

// SampleSeconds is how long the Linux CPU sample sleeps; iostat's interval.
const SampleSeconds = 1

// NewEnv is the script's defaults on system.
func NewEnv(system sys.System) Env {
	start := system.Now()
	return Env{
		Platform: system.Platform(),
		Run: func(argv ...string) (string, error) {
			r := system.Run(sys.RunOpts{Argv: argv, Env: []string{"LC_ALL=C"}})
			if r.StartErr != nil {
				return "", r.StartErr
			}
			if !r.OK() {
				return "", nil
			}
			return string(r.Stdout), nil
		},
		ReadFile:     system.ReadFile,
		Sleep:        func(seconds int) { system.Sleep(time.Duration(seconds) * time.Second) },
		Clock:        func() float64 { return system.Now().Sub(start).Seconds() },
		NumCPU:       system.NumCPU(),
		ProcLoadavg:  "/proc/loadavg",
		ProcStat:     "/proc/stat",
		Meminfo:      "/proc/meminfo",
		ProcPressure: "/proc/pressure/memory",
		ProcCgroup:   "/proc/self/cgroup",
		CgroupRoot:   "/sys/fs/cgroup",
	}
}

func (e Env) darwin() bool { return strings.Contains(e.Platform, "darwin") }
func (e Env) linux() bool  { return strings.Contains(e.Platform, "linux") }

// read is read: the file's bytes, "" (nil) when it cannot be read.
func (e Env) read(path string) string {
	b, err := e.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

func (e Env) cgroups() []string {
	if e.Cgroups != nil {
		return e.Cgroups
	}
	return CgroupDirs(e.read(e.ProcCgroup), e.CgroupRoot)
}

// ReadLoad is read_load: the load average, nil when unreadable.
func ReadLoad(e Env) *float64 {
	switch {
	case e.darwin():
		out, err := e.Run("sysctl", "-n", "vm.loadavg")
		if err != nil {
			return nil
		}
		return Parse(out)
	case e.linux():
		b, err := e.ReadFile(e.ProcLoadavg)
		if err != nil {
			return nil
		}
		return Parse(string(b))
	}
	return nil
}

// Cores is cores: the core count, capped by the tightest cgroup v2 quota on
// the process's cgroup or an ancestor. A quota no Integer can hold (Inf)
// fails Float#ceil, and the rescue keeps the core count.
func Cores(e Env) int {
	n := e.NumCPU
	for _, dir := range e.cgroups() {
		q := QuotaCores(e.read(join(dir, "cpu.max")))
		if q == nil {
			continue
		}
		if math.IsNaN(*q) || math.IsInf(*q, 0) {
			return e.NumCPU
		}
		if c := math.Ceil(*q); c < float64(n) {
			n = int(c)
		}
	}
	return n
}

// ReadCPU is read_cpu: CPU use in percent, nil when unreadable.
func ReadCPU(e Env) *float64 {
	switch {
	case e.darwin():
		out, err := e.Run("iostat", "-n", "0", "-c", "2", "-w", "1")
		if err != nil {
			return nil
		}
		return ParseIostat(out)
	case e.linux():
		cpu, err := readLinuxCPU(e)
		if err != nil {
			return nil
		}
		return cpu
	}
	return nil
}

// readLinuxCPU is read_linux_cpu: the worst of the host figure and the
// figure of each cgroup with a quota. The reads, the clock and the one
// sleep keep the script's order.
func readLinuxCPU(e Env) (*float64, error) {
	type quota struct{ cpuMax, cpuStat string }
	var quotas []quota
	for _, dir := range e.cgroups() {
		if cpuMax := e.read(join(dir, "cpu.max")); QuotaCores(cpuMax) != nil {
			quotas = append(quotas, quota{cpuMax, join(dir, "cpu.stat")})
		}
	}
	usages := func() ([]*big.Int, error) {
		out := make([]*big.Int, len(quotas))
		for i, q := range quotas {
			u, err := UsageUsec(e.read(q.cpuStat))
			if err != nil {
				return nil, err
			}
			out[i] = u
		}
		return out, nil
	}
	statBefore := e.read(e.ProcStat)
	usageBefore, err := usages()
	if err != nil {
		return nil, err
	}
	started := e.Clock()
	if ProcStatFields(statBefore) == nil && !anyInt(usageBefore) {
		return nil, nil
	}
	e.Sleep(SampleSeconds)
	statAfter := e.read(e.ProcStat)
	usageAfter, err := usages()
	if err != nil {
		return nil, err
	}
	elapsed := e.Clock() - started
	figures := []*float64{ProcStatCPU(statBefore, statAfter)}
	for i, q := range quotas {
		f, err := QuotaCPU(q.cpuMax, usageBefore[i], usageAfter[i], &elapsed)
		if err != nil {
			return nil, err
		}
		figures = append(figures, f)
	}
	return extreme(figures, 1)
}

// Mem is read_mem's { mem:, pressure:, psi: }.
type Mem struct {
	Mem, PSI *float64
	Pressure *int
}

// ReadMem is read_mem: the memory still available in percent, the macOS
// pressure level (1, 2 or 4) and Linux's PSI `some avg10`; all nil when
// anything raises.
func ReadMem(e Env) Mem {
	m, err := readMem(e)
	if err != nil {
		return Mem{}
	}
	return m
}

func readMem(e Env) (Mem, error) {
	switch {
	case e.darwin():
		out, err := e.Run("sysctl", "-n", "kern.memorystatus_vm_pressure_level")
		if err != nil {
			return Mem{}, err
		}
		level, ok := rubyish.KernelInteger(rubyish.Strip(out))
		out, err = e.Run("sysctl", "-n", "kern.memorystatus_level")
		if err != nil {
			return Mem{}, err
		}
		m := Mem{Mem: Percent(out)}
		if ok && level.IsInt64() {
			if l := int(level.Int64()); l == 1 || l == 2 || l == 4 {
				m.Pressure = &l
			}
		}
		return m, nil
	case e.linux():
		dirs := e.cgroups()
		var limits, pressures []*float64
		for _, dir := range dirs {
			f, err := CgroupFree(e.read(join(dir, "memory.max")), e.read(join(dir, "memory.current")), e.read(join(dir, "memory.stat")))
			if err != nil {
				return Mem{}, err
			}
			limits = append(limits, f)
		}
		for _, dir := range dirs {
			pressures = append(pressures, PSI(e.read(join(dir, "memory.pressure"))))
		}
		host, err := MeminfoFree(e.read(e.Meminfo))
		if err != nil {
			return Mem{}, err
		}
		mem, err := extreme(append([]*float64{host}, limits...), -1)
		if err != nil {
			return Mem{}, err
		}
		psi, err := extreme(append([]*float64{PSI(e.read(e.ProcPressure))}, pressures...), 1)
		if err != nil {
			return Mem{}, err
		}
		return Mem{Mem: mem, PSI: psi}, nil
	}
	return Mem{}, nil
}

// ReadDisk is read_disk: the free share and gigabytes of the filesystem
// holding path, nil when df fails or prints nothing usable.
func ReadDisk(e Env, path string) *Disk {
	out, err := e.Run("df", "-Pk", "--", path)
	if err != nil {
		return nil
	}
	d, err := ParseDF(out)
	if err != nil {
		return nil
	}
	return d
}

func anyInt(xs []*big.Int) bool {
	for _, x := range xs {
		if x != nil {
			return true
		}
	}
	return false
}
