//go:build parity

package load

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/load"
	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
	"github.com/zoolutions/claude-plugins/tools/internal/sys/sysfake"
)

// The Go side of load_driver.rb: the same case line, the same result line.

type argv struct {
	enc  rubyish.Encoding
	args []string
}

type spec struct {
	missing bool
	out     *string // nil: the command exits 1
}

type value any // nil, string, float64, *big.Int, argv or map[string]spec

func decode(text string) value {
	switch text[0] {
	case 'n':
		return nil
	case 's':
		return unhex(text[1:])
	case 'f':
		var bits uint64
		for _, c := range []byte(unhex(text[1:])) {
			bits = bits<<8 | uint64(c)
		}
		return math.Float64frombits(bits)
	case 'i':
		n, ok := new(big.Int).SetString(text[1:], 10)
		if !ok {
			panic("not an integer: " + text)
		}
		return n
	case 'v':
		a := argv{enc: map[byte]rubyish.Encoding{'U': rubyish.UTF8, 'B': rubyish.Binary}[text[1]]}
		for _, h := range strings.Split(text[2:], ",") {
			switch h {
			case "":
			case "-":
				a.args = append(a.args, "")
			default:
				a.args = append(a.args, unhex(h))
			}
		}
		return a
	case 'r':
		table := map[string]spec{}
		for _, entry := range strings.Split(text[1:], ",") {
			if entry == "" {
				continue
			}
			command, s, _ := strings.Cut(entry, ":")
			switch {
			case s == "x":
				table[unhex(command)] = spec{missing: true}
			case s == "e":
				table[unhex(command)] = spec{}
			default:
				out := unhex(s[1:])
				table[unhex(command)] = spec{out: &out}
			}
		}
		return table
	}
	panic("unknown argument " + text)
}

func unhex(h string) string {
	b, err := hex.DecodeString(h)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func str(v value) string {
	if v == nil {
		return ""
	}
	return v.(string)
}

func fptr(v value) *float64 {
	if v == nil {
		return nil
	}
	f := v.(float64)
	return &f
}

func iptr(v value) *big.Int {
	if v == nil {
		return nil
	}
	return v.(*big.Int)
}

func intptr(v value) *int {
	if v == nil {
		return nil
	}
	n := int(v.(*big.Int).Int64())
	return &n
}

func showF(f *float64) string {
	if f == nil {
		return "nil"
	}
	return fmt.Sprintf("f%016x", math.Float64bits(*f))
}

func showI(n *big.Int) string {
	if n == nil {
		return "nil"
	}
	return "i" + n.String()
}

func showS(s string) string { return "s" + hex.EncodeToString([]byte(s)) }

func showDisk(d *load.Disk) string {
	if d == nil {
		return "nil"
	}
	return "{pct=" + showF(&d.Pct) + ",gb=" + showF(&d.GB) + "}"
}

func showMem(m load.Mem) string {
	p := "nil"
	if m.Pressure != nil {
		p = fmt.Sprintf("i%d", *m.Pressure)
	}
	return "{mem=" + showF(m.Mem) + ",pressure=" + p + ",psi=" + showF(m.PSI) + "}"
}

func raised(err error) string {
	return "raise " + err.(*load.Raise).Class
}

// env is a Linux or macOS Env over an in-memory machine.
func env(platform string, f *sysfake.Fake) load.Env {
	return load.Env{Platform: platform, ReadFile: f.ReadFile, NumCPU: 12,
		Sleep: func(int) { panic("slept") }, Clock: func() float64 { panic("clock") },
		ProcLoadavg: "/proc/loadavg", ProcStat: "/proc/stat", Meminfo: "/proc/meminfo", ProcPressure: "/proc/pressure/memory",
		ProcCgroup: "/proc/self/cgroup", CgroupRoot: "/sys/fs/cgroup"}
}

func put(f *sysfake.Fake, path string, v value) {
	if v != nil {
		f.Files[path] = []byte(v.(string))
	}
}

func goCall(name string, a []value) string {
	switch name {
	case "parse":
		return showF(load.Parse(str(a[0])))
	case "parse_iostat":
		return showF(load.ParseIostat(str(a[0])))
	case "percent":
		return showF(load.Percent(str(a[0])))
	case "psi":
		return showF(load.PSI(str(a[0])))
	case "quota_cores":
		return showF(load.QuotaCores(str(a[0])))
	case "proc_stat_cpu":
		return showF(load.ProcStatCPU(str(a[0]), str(a[1])))
	case "proc_stat_fields":
		fields := load.ProcStatFields(str(a[0]))
		if fields == nil {
			return "nil"
		}
		var out []string
		for _, n := range fields {
			out = append(out, showI(n))
		}
		return "[" + strings.Join(out, ",") + "]"
	case "usage_usec":
		n, err := load.UsageUsec(str(a[0]))
		if err != nil {
			return raised(err)
		}
		return showI(n)
	case "quota_cpu":
		v, err := load.QuotaCPU(str(a[0]), iptr(a[1]), iptr(a[2]), fptr(a[3]))
		if err != nil {
			return raised(err)
		}
		return showF(v)
	case "meminfo_free":
		v, err := load.MeminfoFree(str(a[0]))
		if err != nil {
			return raised(err)
		}
		return showF(v)
	case "cgroup_free":
		v, err := load.CgroupFree(str(a[0]), str(a[1]), str(a[2]))
		if err != nil {
			return raised(err)
		}
		return showF(v)
	case "parse_df":
		d, err := load.ParseDF(str(a[0]))
		if err != nil {
			return raised(err)
		}
		return showDisk(d)
	case "cgroup_dirs":
		var out []string
		for _, d := range load.CgroupDirs(str(a[0]), str(a[1])) {
			out = append(out, showS(d))
		}
		return "[" + strings.Join(out, ",") + "]"
	case "number":
		return showS(load.Number(a[0].(float64)))
	case "check":
		r := load.Reading{CPU: fptr(a[0]), Mem: fptr(a[1]), Load: fptr(a[2]), Cores: intptr(a[3]), Pressure: intptr(a[4]), PSI: fptr(a[5])}
		if a[6] != nil {
			r.Disk = &load.Disk{Pct: a[6].(float64), GB: a[7].(float64)}
		}
		line, code, err := load.Check(r, load.Thresholds{MaxCPU: a[8].(float64), MinMem: a[9].(float64), MinDisk: a[10].(float64), MinDiskGB: a[11].(float64)})
		if err != nil {
			return raised(err)
		}
		return fmt.Sprintf("[%s,i%d]", showS(line), code)
	case "options", "disk_path":
		v := a[0].(argv)
		var w bytes.Buffer
		var out string
		if name == "options" {
			t, err := load.Options(v.args, v.enc, &w)
			if err != nil {
				out = raised(err)
			} else {
				out = fmt.Sprintf("{max_cpu=%s,min_mem=%s,min_disk=%s,min_disk_gb=%s}", showF(&t.MaxCPU), showF(&t.MinMem), showF(&t.MinDisk), showF(&t.MinDiskGB))
			}
		} else {
			path, err := load.DiskPath(v.args, v.enc, &w, func() (string, error) { return "/pwd", nil })
			if err != nil {
				out = raised(err)
			} else {
				out = showS(path)
			}
		}
		return out + "|err " + hex.EncodeToString(w.Bytes())
	case "read_load_darwin", "read_cpu_darwin", "read_mem_darwin", "read_disk":
		table := a[0].(map[string]spec)
		var ran []string
		e := env("arm64-darwin27", sysfake.New())
		e.Run = func(command ...string) (string, error) {
			key := strings.Join(command, " ")
			ran = append(ran, hex.EncodeToString([]byte(key)))
			s := table[key]
			switch {
			case s.missing:
				return "", fmt.Errorf("ENOENT")
			case s.out == nil:
				return "", nil
			}
			return *s.out, nil
		}
		var out string
		switch name {
		case "read_load_darwin":
			out = showF(load.ReadLoad(e))
		case "read_cpu_darwin":
			out = showF(load.ReadCPU(e))
		case "read_mem_darwin":
			out = showMem(load.ReadMem(e))
		default:
			out = showDisk(load.ReadDisk(e, str(a[1])))
		}
		return out + "|ran " + strings.Join(ran, ",")
	case "read_load_linux":
		f := sysfake.New()
		put(f, "/proc/loadavg", a[0])
		return showF(load.ReadLoad(env("x86_64-linux", f)))
	case "read_cpu_linux":
		return readCPULinux(a)
	case "read_mem_linux":
		f := sysfake.New()
		e := env("x86_64-linux", f)
		e.Meminfo, e.ProcPressure = "/t/meminfo", "/t/pressure"
		put(f, e.Meminfo, a[0])
		put(f, e.ProcPressure, a[1])
		e.Cgroups = []string{}
		for i := 0; 2+4*i < len(a); i++ {
			cg := fmt.Sprintf("/t/%d", i)
			e.Cgroups = append(e.Cgroups, cg)
			f.Dirs[cg] = true
			for j, file := range []string{"memory.max", "memory.current", "memory.stat", "memory.pressure"} {
				put(f, cg+"/"+file, a[2+4*i+j])
			}
		}
		return showMem(load.ReadMem(e))
	case "cores":
		f := sysfake.New()
		e := env("x86_64-linux", f)
		e.NumCPU = int(a[0].(*big.Int).Int64())
		e.Cgroups = []string{}
		for i, text := range a[1:] {
			cg := fmt.Sprintf("/t/%d", i)
			e.Cgroups = append(e.Cgroups, cg)
			f.Dirs[cg] = true
			put(f, cg+"/cpu.max", text)
		}
		return fmt.Sprintf("i%d", load.Cores(e))
	}
	panic("unknown function " + name)
}

// readCPULinux: stat before and after, the two clock readings, then per
// cgroup cpu.max and cpu.stat before and after; the after files land in
// the sleep.
func readCPULinux(a []value) string {
	f := sysfake.New()
	e := env("x86_64-linux", f)
	e.ProcStat = "/t/stat"
	put(f, e.ProcStat, a[0])
	e.Cgroups = []string{}
	for i := 0; 4+3*i < len(a); i++ {
		cg := fmt.Sprintf("/t/%d", i)
		e.Cgroups = append(e.Cgroups, cg)
		f.Dirs[cg] = true
		put(f, cg+"/cpu.max", a[4+3*i])
		put(f, cg+"/cpu.stat", a[5+3*i])
	}
	clock := []float64{a[2].(float64), a[3].(float64)}
	e.Clock = func() float64 {
		c := clock[0]
		clock = clock[1:]
		return c
	}
	slept := 0
	e.Sleep = func(int) {
		slept++
		set := func(path string, v value) {
			if v == nil {
				delete(f.Files, path)
			} else {
				f.Files[path] = []byte(v.(string))
			}
		}
		set(e.ProcStat, a[1])
		for i, cg := range e.Cgroups {
			set(cg+"/cpu.stat", a[6+3*i])
		}
	}
	return fmt.Sprintf("%s|slept %d", showF(load.ReadCPU(e)), slept)
}

// The encoders the cases are written with.

func encS(s string) string { return "s" + hex.EncodeToString([]byte(s)) }

func encF(f float64) string { return fmt.Sprintf("f%016x", math.Float64bits(f)) }

func encOptS(s *string) string {
	if s == nil {
		return "n"
	}
	return encS(*s)
}

func encOptF(f *float64) string {
	if f == nil {
		return "n"
	}
	return encF(*f)
}

func encArgv(enc byte, args []string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = hex.EncodeToString([]byte(a))
		if a == "" {
			parts[i] = "-"
		}
	}
	return "v" + string(enc) + strings.Join(parts, ",")
}

// cannot and fails are a runner table's command that cannot start and one
// that exits 1.
const cannot, fails = "\x00cannot", "\x00fails"

// encRun is a runner table: command → its output, cannot or fails.
func encRun(table map[string]string) string {
	keys := make([]string, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		s := encS(table[k])
		switch table[k] {
		case cannot:
			s = "x"
		case fails:
			s = "e"
		}
		parts = append(parts, hex.EncodeToString([]byte(k))+":"+s)
	}
	return "r" + strings.Join(parts, ",")
}
