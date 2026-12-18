package machine

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
)

// The json gem's reading, where it differs from encoding/json in ways a
// hand-written config.json or governed.json can show: a document nested
// past 100 levels is refused, and /* */ and // comments are skipped, as
// the json 2.1 under macOS's /usr/bin/ruby does (json 3 refuses them; the
// more lenient reading is kept so a config that works today keeps working).

const maxNesting = 100

var errNesting = errors.New("nesting of 101 is too deep")

// stripComments blanks comments outside strings; a comment that never
// closes is left for the decoder to refuse.
func stripComments(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		c := data[i]
		switch {
		case c == '"':
			j := i + 1
			for j < len(data) && data[j] != '"' {
				if data[j] == '\\' {
					j++
				}
				j++
			}
			if j < len(data) {
				j++
			}
			j = min(j, len(data)) // a string cut off after a backslash
			out = append(out, data[i:j]...)
			i = j
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			end := bytes.Index(data[i+2:], []byte("*/"))
			if end < 0 {
				return append(out, data[i:]...)
			}
			out = append(out, ' ')
			i += 2 + end + 2
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			end := bytes.IndexByte(data[i:], '\n')
			if end < 0 {
				return append(out, ' ')
			}
			out = append(out, ' ')
			i += end
		default:
			out = append(out, c)
			i++
		}
	}
	return out
}

// jsonValue is one parsed value; an object keeps its keys in order, a
// repeated key keeping its first place and its last value.
type jsonValue struct {
	kind   byte // 'n' number, 's' string, 'b' bool, '0' null, 'a' array, 'o' object
	raw    json.RawMessage
	num    float64
	str    string
	keys   []string
	fields map[string]*jsonValue
	items  []*jsonValue
}

// parseJSON is JSON.parse: any value at the top, one document, nothing after.
func parseJSON(data []byte) (*jsonValue, error) {
	dec := json.NewDecoder(bytes.NewReader(stripComments(data)))
	dec.UseNumber()
	v, err := readValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected token after the document")
	}
	return v, nil
}

func readValue(dec *json.Decoder, depth int) (*jsonValue, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if depth+1 > maxNesting {
			return nil, errNesting
		}
		if t == '[' {
			v := &jsonValue{kind: 'a'}
			for dec.More() {
				item, err := readValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				v.items = append(v.items, item)
			}
			_, err := dec.Token()
			return v, err
		}
		v := &jsonValue{kind: 'o', fields: map[string]*jsonValue{}}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, _ := kt.(string)
			item, err := readValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			if _, seen := v.fields[key]; !seen {
				v.keys = append(v.keys, key)
			}
			v.fields[key] = item
		}
		_, err := dec.Token()
		return v, err
	case json.Number:
		f, err := strconv.ParseFloat(t.String(), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, err
		}
		return &jsonValue{kind: 'n', raw: json.RawMessage(t.String()), num: f}, nil
	case string:
		raw, _ := json.Marshal(t)
		return &jsonValue{kind: 's', raw: raw, str: t}, nil
	case bool:
		return &jsonValue{kind: 'b', raw: json.RawMessage(strconv.FormatBool(t))}, nil
	}
	return &jsonValue{kind: '0', raw: json.RawMessage("null")}, nil
}

// isInteger is a number written without a fraction or exponent: the json
// gem's Integer, as opposed to its Float.
func (v *jsonValue) isInteger() bool {
	return v.kind == 'n' && !strings.ContainsAny(string(v.raw), ".eE")
}

// toI is the value's #to_i: a number truncated, a string read as
// String#to_i, null 0; anything else has no #to_i (ok false).
func (v *jsonValue) toI() (int64, bool) {
	switch v.kind {
	case 'n':
		if v.num >= math.MaxInt64 {
			return math.MaxInt64, true
		}
		if v.num <= math.MinInt64 {
			return math.MinInt64, true
		}
		if v.isInteger() {
			if n, err := strconv.ParseInt(string(v.raw), 10, 64); err == nil {
				return n, true
			}
		}
		return int64(v.num), true
	case 's':
		return toI(v.str), true
	case '0':
		return 0, true
	}
	return 0, false
}
