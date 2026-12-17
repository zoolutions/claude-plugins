package machine

import (
	"regexp"
	"sort"
)

const (
	logCPU          = 85.0
	logKeepMB       = 5
	logLowMemory    = 10.0 // percent available
	logTop          = 10
	logCommandWidth = 100
	logSince        = 86400
	logFile         = "load.jsonl"
)

var logPressure = map[string]string{"1": "normal", "2": "warn", "4": "critical"}

// Proc is one process of a load sample.
type Proc struct {
	PID     int
	CPU     float64
	RSSKB   int64
	Age     int64
	Command string
}

// Sample is one reading of the machine; a reading that could not be had is
// nil (Has* false, Pressure "").
type Sample struct {
	CPU       float64
	MemPct    float64
	HasMemPct bool
	MemMB     int64
	HasMemMB  bool
	Pressure  string
	Load      []float64
	Procs     []Proc
}

// Busy: CPU over the limit, memory pressure warn or critical, or under
// 10% of memory available.
func (s Sample) Busy(limit float64) bool {
	return s.CPU > limit || s.Pressure == "warn" || s.Pressure == "critical" || (s.HasMemPct && s.MemPct < logLowMemory)
}

// Top is the ten busiest by CPU, then RSS. Ties keep ps's order, where
// Ruby's sort_by leaves them to the platform's qsort.
func (s Sample) Top() []Proc {
	procs := append([]Proc(nil), s.Procs...)
	sort.SliceStable(procs, func(i, j int) bool {
		if procs[i].CPU != procs[j].CPU {
			return procs[i].CPU > procs[j].CPU
		}
		return procs[i].RSSKB > procs[j].RSSKB
	})
	if len(procs) > logTop {
		procs = procs[:logTop]
	}
	return procs
}

// Sampler reads the machine in well under 2 s, without top. CPU: the sum
// of ps %cpu over the cores on macOS (a decaying average); on Linux the
// change in /proc/stat over half a second.
type Sampler struct {
	Platform string
	Runner   Runner
	ReadFile func(path string) (string, error)
	Sleep    func(seconds float64)
	Cores    int
}

func (s Sampler) Sample() Sample {
	procs := s.processes()
	out := Sample{Procs: procs, CPU: s.cpu(procs), Load: s.loadavg()}
	out.MemPct, out.HasMemPct, out.MemMB, out.HasMemMB = s.memory()
	if s.Platform == "macos" {
		text, _ := s.run("sysctl", "-n", "kern.memorystatus_vm_pressure_level")
		out.Pressure = logPressure[strip(text)]
	}
	return out
}

// run is Machine.run: the output only when the command exited 0.
func (s Sampler) run(argv ...string) (string, bool) {
	out, ok := s.Runner(argv...)
	if !ok {
		return "", false
	}
	return out, true
}

func (s Sampler) read(path string) string {
	text, err := s.ReadFile(path)
	if err != nil {
		return ""
	}
	return text
}

func (s Sampler) processes() []Proc {
	sel := []string{"-e", "-ww"}
	if s.Platform == "macos" {
		sel = []string{"-axww"}
	}
	text, _ := s.run(append(append([]string{"ps"}, sel...), "-o", "pid=,pcpu=,rss=,etime=,command=")...)
	var procs []Proc
	for _, line := range lines(text) {
		f := splitN(line, 5)
		if len(f) < 5 {
			continue
		}
		procs = append(procs, Proc{PID: int(toI(f[0])), CPU: toF(f[1]), RSSKB: toI(f[2]), Age: parseEtime(f[3]), Command: f[4]})
	}
	return procs
}

func (s Sampler) cpu(procs []Proc) float64 {
	if s.Platform != "linux" {
		cpus := make([]float64, len(procs))
		for i, p := range procs {
			cpus[i] = p.CPU
		}
		cores := s.Cores
		if cores < 1 {
			cores = 1
		}
		v := sum(cpus) / float64(cores)
		if v > 100.0 {
			v = 100.0
		}
		return roundHalfUp(v, 1)
	}
	t1, i1 := s.procStat()
	s.Sleep(0.5)
	t2, i2 := s.procStat()
	total := t2 - t1
	if total <= 0 {
		return 0.0
	}
	return roundHalfUp((1-float64(i2-i1)/float64(total))*100, 1)
}

// procStat is [total, idle] jiffies from the first line of /proc/stat.
func (s Sampler) procStat() (int64, int64) {
	first := ""
	if l := lines(s.read("/proc/stat")); len(l) > 0 {
		first = l[0]
	}
	f := fields(first)
	if len(f) > 0 {
		f = f[1:]
	}
	var total, idle int64
	for i, x := range f {
		n := toI(x)
		total += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return total, idle
}

var (
	freePct     = regexp.MustCompile(`free percentage:` + space + `*(\d+)`)
	systemHas   = regexp.MustCompile(`system has (\d+)`)
	memTotal    = regexp.MustCompile(`(?m)^MemTotal:` + space + `+(\d+)`)
	memAvail    = regexp.MustCompile(`(?m)^MemAvailable:` + space + `+(\d+)`)
	loadNumbers = regexp.MustCompile(`\d+(?:\.\d+)?`)
)

func (s Sampler) memory() (pct float64, hasPct bool, mb int64, hasMB bool) {
	if s.Platform != "macos" {
		info := s.read("/proc/meminfo")
		t, f := memTotal.FindStringSubmatch(info), memAvail.FindStringSubmatch(info)
		if t == nil || f == nil {
			return 0, false, 0, false
		}
		total, free := toF(t[1]), toF(f[1])
		if total <= 0 {
			return 0, false, 0, false
		}
		return roundHalfUp(free/total*100, 1), true, roundInt(free / 1024), true
	}
	text, _ := s.run("memory_pressure", "-Q")
	p := freePct.FindStringSubmatch(text)
	if p == nil {
		return 0, false, 0, false
	}
	pct = toF(p[1])
	if t := systemHas.FindStringSubmatch(text); t != nil {
		return pct, true, roundInt(float64(toI(t[1])) * pct / 100 / 1048576), true
	}
	return pct, true, 0, false
}

func (s Sampler) loadavg() []float64 {
	var text string
	if s.Platform == "macos" {
		text, _ = s.run("sysctl", "-n", "vm.loadavg")
	} else {
		text = s.read("/proc/loadavg")
	}
	out := []float64{}
	for _, m := range loadNumbers.FindAllString(text, 3) {
		out = append(out, toF(m))
	}
	return out
}
