package effort

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zoolutions/claude-plugins/tools/internal/rubyish"
)

// helperGolden is one line of testdata/golden/helpers.jsonl: a call of a
// pure helper and Ruby's answer (effort_driver.rb; a Float is its IEEE
// bits in hex).
type helperGolden struct {
	Fn   string            `json:"fn"`
	Args []json.RawMessage `json:"args"`
	Want json.RawMessage   `json:"want"`
}

func bitsOf(f float64) string {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], math.Float64bits(f))
	return hex.EncodeToString(b[:])
}

// arg decodes a JSON argument as Ruby's JSON.parse would: integers as
// int64, other numbers as float64, objects as *rubyish.Hash.
func arg(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	v, err := rubyish.ParseJSONHash(raw)
	if err != nil {
		t.Fatalf("arg %s: %v", raw, err)
	}
	return plain(v)
}

func plain(v any) any {
	switch x := v.(type) {
	case json.Number:
		return rubyish.NumberValue(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = plain(e)
		}
		return out
	}
	return v
}

func floatArg(t *testing.T, raw json.RawMessage) float64 {
	t.Helper()
	switch x := arg(t, raw).(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	}
	t.Fatalf("not a number: %s", raw)
	return 0
}

func strArg(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("not a string: %s", raw)
	}
	return s
}

// raised stands for an error: Ruby raised on the same call.
type raised struct{}

func must[T any](v T, err error) any {
	if err != nil {
		return raised{}
	}
	return v
}

// answer is the Go side of effort_driver.rb's answer.
func answer(t *testing.T, c helperGolden) any {
	t.Helper()
	a := c.Args
	switch c.Fn {
	case "range_of":
		var hours bool
		json.Unmarshal(a[1], &hours)
		r, ok := RangeOf(strArg(t, a[0]), hours)
		if !ok {
			return nil
		}
		return []any{bitsOf(r.Low), bitsOf(r.High)}
	case "deviation":
		return must(Deviation(arg(t, a[0]), arg(t, a[1])))
	case "range_text":
		return must(RangeText(arg(t, a[0]), strArg(t, a[1])))
	case "hours_text":
		return HoursText(floatArg(t, a[0]))
	case "tokens_text":
		return TokensText(arg(t, a[0]).(int64))
	case "size_deviation":
		return must(SizeDeviation(strArg(t, a[0]), strArg(t, a[1])))
	case "mentions":
		return mentions(strArg(t, a[0]), strArg(t, a[1]))
	case "waits":
		return waitCommandRe(strArg(t, a[0]))
	case "commits":
		return commitCommandRe(strArg(t, a[0]))
	case "round2":
		return bitsOf(rubyish.Round(floatArg(t, a[0]), 2))
	case "float_to_s":
		return rubyish.FloatToS(floatArg(t, a[0]))
	case "json_float":
		return must(rubyish.GenerateJSON([]any{floatArg(t, a[0])}))
	case "verdict":
		s := strArg(t, a[0])
		return verdict(&s)
	case "mode":
		s := strArg(t, a[0])
		return mode(&s)
	case "problem_count":
		if n := problemCount(strArg(t, a[0])); n != nil {
			return int64(*n)
		}
		return nil
	case "splice":
		return Splice(strArg(t, a[0]), strArg(t, a[1]))
	case "origin_key":
		s := strArg(t, a[0])
		return originKey(&s)
	case "slug":
		return slug(strArg(t, a[0]))
	case "parse_estimate":
		est, ok := ParseEstimate(strArg(t, a[0]))
		if !ok {
			return nil
		}
		return must(rubyish.GenerateJSON(estimateHash(est)))
	case "read_data":
		h, err := readData(strArg(t, a[0]))
		if err != nil {
			return raised{}
		}
		if h == nil {
			return nil
		}
		return must(rubyish.GenerateJSON(h))
	case "active_seconds":
		var lists [][][]any
		if err := json.Unmarshal(a[0], &lists); err != nil {
			t.Fatal(err)
		}
		var rowLists [][]*Row
		for _, rows := range lists {
			var out []*Row
			for _, r := range rows {
				row := &Row{Time: time.UnixMilli(int64(r[0].(float64))), Assistant: r[1].(bool), Waits: r[2].(bool)}
				if r[3] != nil {
					row.UsageID = r[3]
				}
				out = append(out, row)
			}
			rowLists = append(rowLists, out)
		}
		var before *time.Time
		var ms *float64
		json.Unmarshal(a[1], &ms)
		if ms != nil {
			b := time.UnixMilli(int64(*ms))
			before = &b
		}
		return bitsOf(activeSecondsFloat(rowLists, before))
	case "time_parse":
		s := strArg(t, a[0])
		at, ok := ParseTimeArg(s, rubyish.Zone{Loc: time.UTC})
		if !ok {
			return refused{s}
		}
		return fmt.Sprintf("%d %d", at.Unix(), at.Nanosecond())
	}
	t.Fatalf("unknown fn %s", c.Fn)
	return nil
}

// refused is a --since value the port does not read: Ruby must refuse it
// too, unless it is outside the documented forms (Time.parse guesses).
type refused struct{ text string }

// TestGoldenHelpers replays testdata/golden/helpers.jsonl.
func TestGoldenHelpers(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "golden", "helpers.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 16<<20)
	n := 0
	for sc.Scan() {
		n++
		var c helperGolden
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		var want any
		if err := json.Unmarshal(c.Want, &want); err != nil {
			t.Fatal(err)
		}
		if f, ok := want.(float64); ok {
			want = int64(f)
		}
		got := answer(t, c)
		if _, ok := got.(raised); ok {
			if w, _ := want.(string); !strings.HasPrefix(w, "raise:") {
				t.Errorf("line %d: %s(%s): Ruby answers %#v, the port fails", n, c.Fn, strings.Join(rawArgs(c.Args), ", "), want)
			}
			continue
		}
		if r, ok := got.(refused); ok {
			if want != "error" && sinceRe.MatchString(r.text) {
				t.Errorf("line %d: time_parse(%q): Ruby reads %v, the port refuses a documented form", n, r.text, want)
			}
			continue
		}
		if !reflect.DeepEqual(normalize(got), normalize(want)) {
			t.Errorf("line %d: %s(%s)\n want %#v\n  got %#v", n, c.Fn, strings.Join(rawArgs(c.Args), ", "), want, got)
		}
	}
	if n < 1000 {
		t.Errorf("only %d helper goldens", n)
	}
}

func normalize(v any) any {
	switch x := v.(type) {
	case int:
		return int64(x)
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	}
	return v
}

func rawArgs(args []json.RawMessage) []string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = string(a)
		if len(out[i]) > 200 {
			out[i] = out[i][:200] + "…"
		}
	}
	return out
}
