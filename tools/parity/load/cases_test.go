//go:build parity

package load

import (
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
)

// The function-level corpus: every function the driver knows, on the
// shapes the issue lists (CRLF, NBSP, \v, \xff\xfe, octal-looking and huge
// numbers, comma decimals, short and long lines) and random mixes of them.

var numbers = []string{"0", "1", "5", "08", "010", "0x10", "1_0", "9_0", "100", "-1", "+7", "1e5", ".5", "5.", "1,5", "2,44",
	"18446744073709551616", strings.Repeat("9", 30), strings.Repeat("9", 320), "0b11", "nope", "NaN", "inf", "1e400"}

var junk = []string{"", " ", "\t", "\v", "\r\n", "\n", "\u00a0", "\xff\xfe", "\x00", "{", "}", "_", ",", ".", "-", "x", "id", "cpu",
	"max", "/", "%", "avg10=", "some", "full", "MemTotal:", "MemAvailable:", "usage_usec", "inactive_file", "0::/", "0::"}

type corpus struct {
	rng   *rand.Rand
	lines []string
}

func (c *corpus) add(name string, args ...string) {
	c.lines = append(c.lines, name+"\t"+strings.Join(args, "\t"))
}

func (c *corpus) pick(list []string) string { return list[c.rng.IntN(len(list))] }

// mix is 1 to n atoms from the lists, joined.
func (c *corpus) mix(n int, lists ...[]string) string {
	var sb strings.Builder
	for range 1 + c.rng.IntN(n) {
		sb.WriteString(c.pick(lists[c.rng.IntN(len(lists))]))
	}
	return sb.String()
}

func (c *corpus) maybe(s string) string {
	if c.rng.IntN(6) == 0 {
		return "n"
	}
	return encS(s)
}

var spaces = []string{" ", "  ", "\t", "\v", "\r", "\f", "\u00a0", "\x00"}

// row is fields joined by random ASCII (and some non-ASCII) whitespace.
func (c *corpus) row(fields ...string) string {
	var sb strings.Builder
	for i, f := range fields {
		if i > 0 {
			sb.WriteString(c.pick(spaces[:6]))
			if c.rng.IntN(20) == 0 {
				sb.WriteString(c.pick(spaces))
			}
		}
		sb.WriteString(f)
	}
	return sb.String()
}

func functionCases() []string {
	c := &corpus{rng: rand.New(rand.NewPCG(68, 1))}
	nl := []string{"\n", "\r\n", "", "\n\n"}

	// The load average: sysctl's braces, /proc/loadavg, odd bytes.
	for _, s := range []string{"{ 2.44 9.86 15.56 }", "{ 2,44 9,86 15,56 }", "0.52 0.58 0.59 1/389 12345\n", "\xff\xfe load", "",
		"sysctl: unknown oid", "\v\r\n{ 3.5", "x 1.0", "\u00a01.0", "7.", "1,", ",5", "{{{ 1.25", " { 12345678901234567890.5"} {
		c.add("parse", encS(s))
		c.add("read_load_linux", encS(s))
	}
	c.add("read_load_linux", "n")
	for range 600 {
		c.add("parse", encS(c.mix(5, []string{"{", " ", "\t", "\v", "\n", "\u00a0"}, numbers, junk)))
	}

	// iostat.
	header := "        cpu    load average\n   us sy id   1m   5m   15m\n"
	for range 600 {
		text := ""
		if c.rng.IntN(4) > 0 {
			text = c.pick([]string{header, " us sy id\n", " id\n", " us sy\n", " id id\n"})
		}
		for range c.rng.IntN(4) {
			text += c.row(c.pick(numbers), c.pick(numbers), c.pick(append(numbers, "11", "66", "100.5", "-0.0")), "1.0") + c.pick(nl)
		}
		if c.rng.IntN(5) == 0 {
			text += c.mix(3, junk)
		}
		c.add("parse_iostat", encS(text))
	}

	// /proc/stat.
	stat := func() string {
		if c.rng.IntN(8) == 0 {
			return c.mix(4, junk, numbers)
		}
		fields := []string{c.pick([]string{"cpu", "cpu", "cpu", "cpu0", "intr", " cpu"})}
		for range 3 + c.rng.IntN(8) {
			if c.rng.IntN(5) == 0 {
				fields = append(fields, c.pick(numbers))
			} else {
				fields = append(fields, strconv.Itoa(c.rng.IntN(1000)))
			}
		}
		return c.row(fields...) + c.pick(nl) + c.pick([]string{"", "cpu0 1 2 3\n"})
	}
	for range 800 {
		before := stat()
		c.add("proc_stat_fields", encS(before))
		c.add("proc_stat_cpu", encS(before), encS(stat()))
	}
	c.add("proc_stat_cpu", encS("cpu 0 0 0 0 0\n"), encS("cpu 0 0 0 "+strings.Repeat("9", 400)+" "+strings.Repeat("9", 400)+"\n"))
	c.add("proc_stat_cpu", encS("cpu 0 0 0 0 0\n"), encS("cpu "+strings.Repeat("9", 400)+" 0 0 0 0\n"))

	// cpu.max, cpu.stat and the quota sample.
	cpuMax := func() string {
		if c.rng.IntN(6) == 0 {
			return c.mix(3, junk, numbers)
		}
		return c.row(c.pick(append(numbers, "max", "200000", "150000", "50000")), c.pick(append(numbers, "100000", "0"))) + c.pick(nl)
	}
	for range 500 {
		m := cpuMax()
		c.add("quota_cores", encS(m))
		c.add("usage_usec", encS(c.pick([]string{"usage_usec ", "usage_usec  ", "user_usec ", "x\nusage_usec "})+c.pick(numbers)+c.pick(nl)))
		elapsed := c.pick([]string{encF(1), encF(0), encF(-1), "n", encF(math.NaN()), encF(math.Inf(1)), encF(0.5)})
		c.add("quota_cpu", encS(m), c.pick([]string{"i0", "n", "i1000000", "i-5"}),
			c.pick([]string{"i1000000", "i0", "n", "i3000000", "i" + strings.Repeat("9", 400)}), elapsed)
	}
	for _, s := range []string{"max 100000\n", "0 100000", "50000 0", "1e5 100000", "0x10 16", "200000\v100000", "1 2 3", "200000", "010 1"} {
		c.add("quota_cores", encS(s))
	}

	// Memory: percent, meminfo, the cgroup, PSI.
	for range 600 {
		c.add("percent", encS(c.mix(3, spaces, numbers, []string{"45", "100", "0", "-0", "100.0", "45\n"})))
		info := c.pick([]string{"MemTotal:", "MemTotal: ", "MemTotal:\n", "Memtotal: "}) + c.pick(numbers) + " kB" + c.pick(nl) +
			c.pick([]string{"MemAvailable:", "MemAvailable:\t", "MemAvailable: \v", "memavailable: ", "x"}) + c.pick(numbers) + c.pick(nl)
		if c.rng.IntN(3) == 0 {
			info = c.pick([]string{"MemFree: 1\n", ""}) + info
		}
		c.add("meminfo_free", encS(info))
		c.add("cgroup_free", c.maybe(c.pick(numbers)+c.pick(nl)), c.maybe(c.pick(numbers)+c.pick(nl)),
			c.maybe(c.pick([]string{"inactive_file ", "anon 1\ninactive_file ", "inactive_file  ", "inactive_files "})+c.pick(numbers)+c.pick(nl)))
		c.add("psi", encS(c.pick([]string{"some ", "full ", "some\v", "something ", "some\t", " some "})+
			c.pick([]string{"avg10=", "avg10= ", "x avg10=1 avg10=", "avg100="})+c.pick(append(numbers, "14.20", "2.5", "1e400", "-3"))+
			c.pick([]string{" avg60=0.00 avg300=0.00 total=1\n", "\n", "", "\r\n"})))
	}
	meminfo := "MemTotal:       16000000 kB\nMemFree:         1000000 kB\nMemAvailable:    4000000 kB\n"
	big := strings.Repeat("9", 400)
	c.add("meminfo_free", encS("MemTotal: "+big+"\nMemAvailable: "+big+"\n"))
	c.add("cgroup_free", encS(big+"\n"), encS("0\n"), encS("inactive_file 0\n"))

	// df -Pk.
	dfHead := "Filesystem   1024-blocks      Used Available Capacity  Mounted on\n"
	for range 600 {
		text := ""
		if c.rng.IntN(5) > 0 {
			text = dfHead
		}
		dev := c.pick([]string{"/dev/disk3s5", "//user@host/share", "map auto_home", ""})
		if c.rng.IntN(4) == 0 {
			dev += "\n"
		}
		text += dev + " " + c.row(c.pick(numbers), c.pick(numbers), c.pick(numbers), c.pick(numbers)+"%") +
			c.pick([]string{" /", "   /System/Volumes/Data", " /Volumes/My Share", "/", " x"}) + c.pick(nl)
		c.add("parse_df", encS(text))
	}
	c.add("parse_df", encS(dfHead+"/dev/x 1 "+big+" 0 1% /\n"))
	c.add("parse_df", encS(dfHead+"/dev/x 1 1 "+big+" 1% /\n"))

	// cgroup_dirs.
	for _, s := range []string{"0::/user.slice/session-1.scope\n", "0::/\n", "12:memory:/docker/abc\n", "", "0::/../../host.slice\n",
		"0::/a/./b\n", "0::/a b\n", "0::/a\r\n", "1:cpu:/x\n0::/a//b/\n", "0::/a\v\n", "0::/\xff/\u00a0\n", "0::a\n", " 0::/a\n", "0::/a\n0::/b\n"} {
		for _, root := range []string{"/cg", "/cg/", "/", ""} {
			c.add("cgroup_dirs", encS(s), encS(root))
		}
	}

	// number and check.
	floats := []float64{0, math.Copysign(0, -1), 0.5, 1.5, 2.5, -0.5, 9.6, 9.99, 10, 10.01, 14.2, 19.99, 20, 30.5, 45, 56.5, 72.5, 84.999,
		85, 85.0001, 85.4, 99.995, 100, 1.005, 2.675, 1e20, 1e300, math.MaxFloat64, math.SmallestNonzeroFloat64, math.NaN(), math.Inf(1), math.Inf(-1)}
	for _, f := range floats {
		c.add("number", encF(f))
	}
	optF := func() string {
		if c.rng.IntN(5) == 0 {
			return "n"
		}
		return encF(floats[c.rng.IntN(len(floats))])
	}
	threshold := func(def float64) string {
		if c.rng.IntN(2) == 0 {
			return encF(def)
		}
		return encF(floats[c.rng.IntN(len(floats)-3)])
	}
	for range 2000 {
		pct, gb := "n", "n"
		if c.rng.IntN(4) > 0 {
			pct, gb = encF(floats[c.rng.IntN(len(floats))]), encF(floats[c.rng.IntN(len(floats))])
		}
		c.add("check", optF(), optF(), optF(), c.pick([]string{"i12", "i1", "n", "i64"}), c.pick([]string{"n", "i1", "i2", "i3", "i4"}),
			optF(), pct, gb, threshold(85), threshold(20), threshold(10), threshold(20))
	}

	// options and disk_path.
	names := []string{"--max-cpu", "--min-mem", "--min-disk", "--min-disk-gb", "--disk-path", "--max", "--max-cpu=", "--min-mem=",
		"--min-disk=", "--min-disk-gb=", "--disk-path=", "--max=", "--frobnicate", "-max-cpu", "--MAX-CPU"}
	values := []string{"90", "9_0", "0x5A", ".5", "5.", " 90 ", "1e400", "inf", "NaN", "Infinity", "0", "-1", "100", "100.5", "",
		"\xff", "é", "\x01", "\x7f", "\x1b#{x}", "\"\\", "9\n0", "--max-cpu", "-x", "/data", "15", "72.5", "20", "nil", "\u0085\u00a0", "😀"}
	for range 3000 {
		var args []string
		for range c.rng.IntN(5) {
			name, value := c.pick(names), c.pick(values)
			switch {
			case strings.HasSuffix(name, "="):
				args = append(args, name+value)
			case c.rng.IntN(5) == 0:
				args = append(args, name)
			default:
				args = append(args, name, value)
			}
		}
		enc := byte("UUUUBA"[c.rng.IntN(6)])
		c.add("options", encArgv(enc, args))
		c.add("disk_path", encArgv(enc, args))
	}
	for _, args := range [][]string{{"--max-cpu", "90", "--max-cpu=91"}, {"--max-cpu=91", "--max-cpu", "90"}, {"--max"}, {"--max", "2", "--max=3"},
		{"--max-cpu"}, {"--min-mem", "0"}, {"--min-mem", "100"}, {"--min-disk-gb", "1e400"}, {"--disk-path", "--min-disk", "5"}} {
		c.add("options", encArgv('U', args))
		c.add("disk_path", encArgv('U', args))
	}

	// The macOS runners: each command prints, exits 1 or cannot start.
	iostats := []string{header + "   21 14 66  44.18 39.95 38.76\n   40 50 11  44.18 39.95 38.76\n", header + "   21 14 66  1 1 1\n", "garbage\n", ""}
	outputs := func(list ...string) string {
		switch c.rng.IntN(6) {
		case 0:
			return cannot
		case 1:
			return fails
		}
		return c.pick(list)
	}
	for range 600 {
		c.add("read_load_darwin", encRun(map[string]string{"sysctl -n vm.loadavg": outputs("{ 2.44 9.86 15.56 }\n", "x", "")}))
		c.add("read_cpu_darwin", encRun(map[string]string{"iostat -n 0 -c 2 -w 1": outputs(iostats...)}))
		c.add("read_mem_darwin", encRun(map[string]string{
			"sysctl -n kern.memorystatus_vm_pressure_level": outputs("1\n", "2\n", "4\n", "3\n", "x\n", "0x4", " 4 ", ""),
			"sysctl -n kern.memorystatus_level":             outputs("45\n", "140\n", "unknown oid", "0\n", "100", " 45\x00", ""),
		}))
		path := c.pick([]string{"/work", "-x", "", "/Volumes/My Share", "\xff"})
		c.add("read_disk", encRun(map[string]string{"df -Pk -- " + path: outputs(dfHead+"/dev/x 100 60 40 60% /\n", "", "no such file\n",
			dfHead+"/dev/x 1 08 1 1% /\n")}), encS(path))
	}

	// The Linux samples over files: some missing (n), some changing in the sleep.
	usage := func() string {
		return c.maybe(c.pick([]string{"usage_usec ", "usage_usec 0\nuser_usec "}) + c.pick(append(numbers, "100000", "900000", "1500000")) + "\n")
	}
	for range 800 {
		args := []string{c.maybe(stat()), c.maybe(stat()), encF(10), c.pick([]string{encF(11), encF(10), encF(10.5), encF(9)})}
		for range c.rng.IntN(4) {
			args = append(args, c.maybe(cpuMax()), usage(), usage())
		}
		c.add("read_cpu_linux", args...)
	}
	pressure := func() string {
		return c.maybe("some avg10=" + c.pick([]string{"0.00", "2.50", "12.00", "14.20", "1e400", "nope", "-1"}) + " avg60=0 avg300=0 total=1\n")
	}
	for range 800 {
		args := []string{c.maybe(c.pick([]string{meminfo, "MemTotal: 0 kB\n", "MemTotal: 10\nMemAvailable: 08\n", "garbage"})), pressure()}
		for range c.rng.IntN(4) {
			args = append(args, c.maybe(c.pick([]string{"max\n", "1000\n", "0\n", "08\n"})), c.maybe(c.pick([]string{"700\n", "950\n", "1500\n", "x"})),
				c.maybe(c.pick([]string{"inactive_file 0\n", "anon 500\ninactive_file 200\n", "inactive_file 08\n", "anon 1\n"})), pressure())
		}
		c.add("read_mem_linux", args...)
	}
	for range 300 {
		args := []string{c.pick([]string{"i12", "i64", "i4", "i1"})}
		for range c.rng.IntN(4) {
			args = append(args, c.maybe(cpuMax()))
		}
		c.add("cores", args...)
	}
	c.add("cores", "i12", encS(big+" 1\n"), encS("100000 100000\n"))
	c.add("cores", "i12", encS(big+" "+big+"\n"))
	return c.lines
}
