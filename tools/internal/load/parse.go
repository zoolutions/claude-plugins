package load

import (
	"math/big"
	"regexp"
	"strings"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// The script's regexps on binary strings: ^ and $ are line anchors, \s and
// \S spelled out because Go's \s lacks \v, \d and \b ASCII as in Ruby.
var (
	loadRe     = regexp.MustCompile(`\A[ \t\n\v\f\r{]*(\d+(?:[.,]\d+)?)`)
	usageRe    = regexp.MustCompile(`(?m)^usage_usec (\d+)$`)
	totalRe    = regexp.MustCompile(`(?m)^MemTotal:[ \t\n\v\f\r]+(\d+)`)
	availRe    = regexp.MustCompile(`(?m)^MemAvailable:[ \t\n\v\f\r]+(\d+)`)
	inactiveRe = regexp.MustCompile(`(?m)^inactive_file (\d+)$`)
	psiRe      = regexp.MustCompile(`(?m)^some\b.*\bavg10=([^ \t\n\v\f\r]+)`)
	dfRe       = regexp.MustCompile(`(\d+)[ \t\n\v\f\r]+(\d+)[ \t\n\v\f\r]+(\d+)[ \t\n\v\f\r]+(\d+)%[ \t\n\v\f\r]+/`)
	cgroupRe   = regexp.MustCompile(`(?m)^0::(/[^ \t\n\v\f\r]*)$`)
)

// Parse is parse: the first number of `sysctl -n vm.loadavg` ("{ 2.44 … }")
// or /proc/loadavg, a comma decimal accepted.
func Parse(text string) *float64 {
	m := loadRe.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	v, _ := rubyish.KernelFloat(strings.ReplaceAll(m[1], ",", "."))
	return &v
}

// ParseIostat is parse_iostat: 100 − the `id` column of the last row of
// `iostat -n 0 -c 2 -w 1`; the first row is the average since boot, so one
// row is no sample.
func ParseIostat(text string) *float64 {
	var rows [][]string
	for _, line := range lines(text) {
		if f := fields(line); len(f) > 0 {
			rows = append(rows, f)
		}
	}
	header, col := -1, -1
	for i, row := range rows {
		if col = index(row, "id"); col >= 0 {
			header = i
			break
		}
	}
	if header < 0 || len(rows)-header-1 < 2 {
		return nil
	}
	cell := ""
	if last := rows[len(rows)-1]; col < len(last) {
		cell = last[col]
	}
	idle, ok := rubyish.KernelFloat(cell)
	if !ok || idle < 0 || idle > 100 {
		return nil
	}
	v := 100 - idle
	return &v
}

// ProcStatFields is proc_stat_fields: the `cpu` line of /proc/stat, its
// first eight fields as integers, nil unless at least five all parse.
func ProcStatFields(text string) []*big.Int {
	first := ""
	if l := lines(text); len(l) > 0 {
		first = l[0]
	}
	f := fields(first)
	if len(f) == 0 || f[0] != "cpu" {
		return nil
	}
	f = f[1:]
	if len(f) > 8 {
		f = f[:8]
	}
	if len(f) < 5 {
		return nil
	}
	numbers := make([]*big.Int, len(f))
	for i, field := range f {
		n, ok := rubyish.KernelInteger(field)
		if !ok {
			return nil
		}
		numbers[i] = n
	}
	return numbers
}

// ProcStatCPU is proc_stat_cpu: 100 × (1 − Δ(idle + iowait) / Δtotal).
func ProcStatCPU(before, after string) *float64 {
	a, b := ProcStatFields(before), ProcStatFields(after)
	if a == nil || b == nil || len(a) != len(b) {
		return nil
	}
	total := new(big.Int).Sub(sum(b), sum(a))
	idle := new(big.Int).Sub(new(big.Int).Add(b[3], b[4]), new(big.Int).Add(a[3], a[4]))
	if total.Sign() <= 0 || idle.Sign() < 0 || idle.Cmp(total) > 0 {
		return nil
	}
	v := 100.0 * (1 - rubyish.ToF(idle)/rubyish.ToF(total))
	return &v
}

// UsageUsec is usage_usec: cpu.stat's usage_usec. Integer() raises on a
// capture it refuses ("08").
func UsageUsec(text string) (*big.Int, error) {
	m := usageRe.FindStringSubmatch(text)
	if m == nil {
		return nil, nil
	}
	return mustInteger(m[1])
}

// QuotaCores is quota_cores: the cores a `cpu.max` quota allows, nil for
// `max` and anything unreadable.
func QuotaCores(cpuMax string) *float64 {
	f := fields(cpuMax)
	if len(f) < 2 {
		return nil
	}
	quota, ok1 := rubyish.KernelInteger(f[0])
	period, ok2 := rubyish.KernelInteger(f[1])
	if !ok1 || !ok2 || quota.Sign() <= 0 || period.Sign() <= 0 {
		return nil
	}
	v := rubyish.ToF(quota) / rubyish.ToF(period)
	return &v
}

// QuotaCPU is quota_cpu: the share of a cgroup v2 CPU quota used over
// elapsed seconds, capped at 100.
func QuotaCPU(cpuMax string, before, after *big.Int, elapsed *float64) (*float64, error) {
	cores := QuotaCores(cpuMax)
	if cores == nil || before == nil || after == nil || elapsed == nil || !(*elapsed > 0) {
		return nil, nil
	}
	used := rubyish.ToF(new(big.Int).Sub(after, before)) / 1_000_000.0 / *elapsed
	v, err := clamp(100.0*used / *cores, 0, 100)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// Percent is percent: a share in [0, 100], else nil.
func Percent(text string) *float64 {
	v, ok := rubyish.KernelFloat(rubyish.Strip(text))
	if !ok || v < 0 || v > 100 {
		return nil
	}
	return &v
}

// MeminfoFree is meminfo_free: MemAvailable / MemTotal, at most 100.
func MeminfoFree(text string) (*float64, error) {
	total := new(big.Int)
	if m := totalRe.FindStringSubmatch(text); m != nil {
		total.SetString(m[1], 10) // String#to_i
	}
	m := availRe.FindStringSubmatch(text)
	if m == nil || total.Sign() <= 0 {
		return nil, nil
	}
	available, err := mustInteger(m[1])
	if err != nil {
		return nil, err
	}
	share := 100.0 * rubyish.ToF(available) / rubyish.ToF(total)
	hundred := 100.0
	return extreme([]*float64{&share, &hundred}, -1)
}

// CgroupFree is cgroup_free: (max − (current − inactive_file)) / max of a
// cgroup v2 memory limit, within [0, 100].
func CgroupFree(memoryMax, memoryCurrent, memoryStat string) (*float64, error) {
	limit, ok1 := rubyish.KernelInteger(rubyish.Strip(memoryMax))
	current, ok2 := rubyish.KernelInteger(rubyish.Strip(memoryCurrent))
	m := inactiveRe.FindStringSubmatch(memoryStat)
	if !ok1 || limit.Sign() <= 0 || !ok2 || m == nil {
		return nil, nil
	}
	inactive, err := mustInteger(m[1])
	if err != nil {
		return nil, err
	}
	free := new(big.Int).Sub(limit, new(big.Int).Sub(current, inactive))
	v, err := clamp(100.0*rubyish.ToF(free)/rubyish.ToF(limit), 0, 100)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// PSI is psi: `some avg10` of a PSI file.
func PSI(text string) *float64 {
	m := psiRe.FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	v, ok := rubyish.KernelFloat(m[1])
	if !ok {
		return nil
	}
	return &v
}

// ParseDF is parse_df: the free share and gigabytes of `df -Pk` output,
// the data row found by its numbers (a long device name may sit on a line
// of its own, a mount point may hold spaces).
func ParseDF(text string) (*Disk, error) {
	l := lines(text)
	if len(l) > 0 {
		l = l[1:]
	}
	m := dfRe.FindStringSubmatch(strings.Join(l, " "))
	if m == nil {
		return nil, nil
	}
	used, err := mustInteger(m[2])
	if err != nil {
		return nil, err
	}
	available, err := mustInteger(m[3])
	if err != nil {
		return nil, err
	}
	all := new(big.Int).Add(used, available)
	if all.Sign() <= 0 {
		return nil, nil
	}
	free := rubyish.ToF(available)
	return &Disk{Pct: 100.0 * free / rubyish.ToF(all), GB: free / (1024.0 * 1024)}, nil
}

// CgroupDirs is cgroup_dirs: the process's cgroup v2 directory and its
// ancestors up to root, innermost first; root alone for a path with . or ..
// or no cgroup v2 line.
func CgroupDirs(procCgroup, root string) []string {
	path := ""
	if m := cgroupRe.FindStringSubmatch(procCgroup); m != nil {
		path = m[1]
	}
	var parts []string
	for _, p := range strings.Split(path, "/") {
		if p == "." || p == ".." {
			return []string{root}
		}
		if p != "" {
			parts = append(parts, p)
		}
	}
	dirs := make([]string, 0, len(parts)+1)
	for n := len(parts); n >= 0; n-- {
		dirs = append(dirs, join(root, parts[:n]...))
	}
	return dirs
}

// mustInteger is Integer(s), which raises where Integer(s, exception: false)
// returns nil.
func mustInteger(s string) (*big.Int, error) {
	n, ok := rubyish.KernelInteger(s)
	if !ok {
		return nil, &Raise{"ArgumentError", "invalid value for Integer(): " + rubyish.Inspect(s, rubyish.Binary)}
	}
	return n, nil
}

// join is File.join for parts without a slash.
func join(root string, parts ...string) string {
	for _, p := range parts {
		if !strings.HasSuffix(root, "/") {
			root += "/"
		}
		root += p
	}
	return root
}

// lines is String#lines: each line with its "\n".
func lines(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			return append(out, s)
		}
		out = append(out, s[:i+1])
		s = s[i+1:]
	}
	return out
}

// fields is String#split with no argument on a binary string: runs of
// ASCII whitespace, \v included, separate; NBSP and NUL do not.
func fields(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r < 0x80 && rubyishSpace(byte(r)) })
}

func rubyishSpace(c byte) bool { return c == ' ' || c >= '\t' && c <= '\r' }

func index(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

func sum(xs []*big.Int) *big.Int {
	total := new(big.Int)
	for _, x := range xs {
		total.Add(total, x)
	}
	return total
}
