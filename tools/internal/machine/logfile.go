package machine

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// normalise is the executable plus the first meaningful argument:
// `ruby /app/bin/rails server -p 3000` is `ruby rails`, a macOS app is its
// executable's name.
func normalise(command string) string {
	h := head(command)
	if strings.Contains(h, ".app/Contents/MacOS/") {
		return basename(h)
	}
	f := fields(command)
	name := ""
	if len(f) > 0 {
		name, f = f[0], f[1:]
	}
	parts := []string{strings.TrimSuffix(basename(name), ":")}
	for _, a := range f {
		if !strings.HasPrefix(a, "-") && !strings.Contains(a, "=") && a != "exec" {
			parts = append(parts, basename(a))
			break
		}
	}
	return strings.Join(parts, " ")
}

// logEntry is the line one busy sample adds to the log, keys in the
// script's order and numbers as Ruby writes them.
func logEntry(s Sample, top []Proc, cwds map[int]string, now time.Time) string {
	var b strings.Builder
	b.WriteString(`{"time":` + jsonString(now.UTC().Format("2006-01-02T15:04:05Z")))
	b.WriteString(`,"cpu":` + floatString(s.CPU))
	b.WriteString(`,"mem_available_pct":` + nullable(s.HasMemPct, floatString(s.MemPct)))
	b.WriteString(`,"mem_available_mb":` + nullable(s.HasMemMB, strconv.FormatInt(s.MemMB, 10)))
	b.WriteString(`,"memory_pressure":` + nullable(s.Pressure != "", jsonString(s.Pressure)))
	b.WriteString(`,"load":[`)
	for i, l := range s.Load {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(floatString(l))
	}
	b.WriteString(`],"top":[`)
	for i, p := range top {
		if i > 0 {
			b.WriteByte(',')
		}
		cwd, ok := cwds[p.PID]
		fmt.Fprintf(&b, `{"pid":%d,"cpu":%s,"rss_mb":%d,"elapsed_seconds":%d,"command":%s,"cwd":%s}`,
			p.PID, floatString(p.CPU), floorDiv(p.RSSKB, 1024), p.Age, jsonString(truncate(p.Command, logCommandWidth)), nullable(ok, jsonString(cwd)))
	}
	b.WriteString("]}")
	return b.String()
}

func nullable(ok bool, text string) string {
	if !ok {
		return "null"
	}
	return text
}

// floorDiv is Ruby's Integer#/: rounds toward negative infinity.
func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// appendLog appends one line to load.jsonl, moving it to load.jsonl.1 first
// once it is past keepMB (the older .1 goes).
func appendLog(dir, line string, keepMB int64) error {
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return err
	}
	path := fileJoin(dir, logFile)
	if info, err := os.Stat(path); err == nil {
		limit := new(big.Int).Mul(big.NewInt(keepMB), big.NewInt(1048576))
		if big.NewInt(info.Size()).Cmp(limit) > 0 {
			if err := os.Rename(path, path+".1"); err != nil {
				return err
			}
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

type logRecord struct {
	time time.Time
	top  *jsonValue
}

// readLog is the busy samples since cutoff, the older file first; a line
// that is not an object with a readable time is skipped.
func readLog(dir string, cutoff time.Time) []logRecord {
	path := fileJoin(dir, logFile)
	var out []logRecord
	for _, file := range []string{path + ".1", path} {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, line := range lines(string(data)) {
			v, err := parseJSON([]byte(line))
			if err != nil || v.kind != 'o' {
				continue
			}
			tv, ok := v.fields["time"]
			if !ok || tv.kind != 's' {
				continue
			}
			t, err := xmlschema(tv.str)
			if err != nil || t.Before(cutoff) {
				continue
			}
			out = append(out, logRecord{time: t, top: v.fields["top"]})
		}
	}
	return out
}

// xmlschema is Time.iso8601: a date and time with an optional fraction and
// zone; with no zone, local time. A bare date is refused, as Ruby 2.6 and
// 3.4 refuse it. Out-of-range fields are
// refused as Ruby's Time.utc refuses them; a day past the month's end rolls
// over as it does there.
var xmlschemaRe = regexp.MustCompile(`(?i)\A` + space + `*(-?\d+)-(\d\d)-(\d\d)T(\d\d):(\d\d):(\d\d)(\.\d+)?(Z|[+-]\d\d(?::?\d\d)?)?` + space + `*\z`)

var errTime = errors.New("invalid xmlschema format")

func xmlschema(text string) (time.Time, error) {
	m := xmlschemaRe.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, errTime
	}
	year, err := strconv.Atoi(m[1])
	if err != nil {
		return time.Time{}, errTime
	}
	mon, day := atoi(m[2]), atoi(m[3])
	hour, min, sec := 0, 0, 0
	if m[4] != "" {
		hour, min, sec = atoi(m[4]), atoi(m[5]), atoi(m[6])
	}
	if mon < 1 || mon > 12 || day < 1 || day > 31 || hour > 24 || min > 59 || sec > 60 || (hour == 24 && (min > 0 || sec > 0)) {
		return time.Time{}, errTime
	}
	nsec := 0
	if m[7] != "" {
		frac := (m[7][1:] + "000000000")[:9]
		nsec = atoi(frac)
	}
	loc := time.Local
	if m[4] != "" && m[8] != "" {
		zone := m[8]
		if strings.EqualFold(zone, "Z") {
			loc = time.UTC
		} else {
			digits := strings.ReplaceAll(zone[1:], ":", "")
			off := atoi(digits[:2]) * 3600
			if len(digits) > 2 {
				off += atoi(digits[2:]) * 60
			}
			if zone[0] == '-' {
				off = -off
			}
			if off <= -86400 || off >= 86400 {
				return time.Time{}, errTime
			}
			loc = time.FixedZone("", off)
		}
	}
	return time.Date(year, time.Month(mon), day, hour, min, sec, nsec, loc), nil
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// topCommand is e["top"].first["command"] as the script reads it: nothing
// for a missing, empty or false list; an error where Ruby raises.
func topCommand(top *jsonValue) (string, bool, error) {
	if top == nil || top.kind != 'a' || len(top.items) == 0 {
		return "", false, nil
	}
	first := top.items[0]
	switch first.kind {
	case '0':
		return "", false, nil
	case 'b':
		if string(first.raw) == "false" {
			return "", false, nil
		}
	case 'o':
		if c, ok := first.fields["command"]; ok && c.kind == 's' {
			return c.str, true, nil
		}
	case 's':
		// String#[]("command"): the word itself when it is in the string.
		if strings.Contains(first.str, "command") {
			return "command", true, nil
		}
	}
	return "", false, fmt.Errorf("the first process of a busy sample has no command: %s", first.raw)
}

// logSummary is `log --show`: busy samples per hour (UTC) and the
// commands most often on top.
func logSummary(records []logRecord, since string) (string, error) {
	if len(records) == 0 {
		return "no busy samples in the last " + since, nil
	}
	hours := map[string]int{}
	var tops []string
	for _, r := range records {
		u := r.time.UTC()
		hours[fmt.Sprintf("%04d-%02d-%02d %02d:00", u.Year(), int(u.Month()), u.Day(), u.Hour())]++
		c, ok, err := topCommand(r.top)
		if err != nil {
			return "", err
		}
		if ok {
			tops = append(tops, normalise(c))
		}
	}
	out := []string{fmt.Sprintf("%d busy samples in the last %s", len(records), since), "per hour (UTC):"}
	keys := make([]string, 0, len(hours))
	for k := range hours {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, fmt.Sprintf("  %s  %d", k, hours[k]))
	}
	out = append(out, "most often on top:")
	counts := map[string]int{}
	var order []string
	for _, c := range tops {
		if counts[c] == 0 {
			order = append(order, c)
		}
		counts[c]++
	}
	sort.SliceStable(order, func(i, j int) bool {
		if counts[order[i]] != counts[order[j]] {
			return counts[order[i]] > counts[order[j]]
		}
		return bytes.Compare([]byte(order[i]), []byte(order[j])) < 0
	})
	if len(order) > 5 {
		order = order[:5]
	}
	for _, c := range order {
		n := counts[c]
		out = append(out, fmt.Sprintf("  %3d%%  %s (%d of %d)", roundInt(float64(n)*100.0/float64(len(records))), c, n, len(records)))
	}
	return strings.Join(out, "\n"), nil
}
