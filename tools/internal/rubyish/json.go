package rubyish

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
)

// ParseJSON is JSON.parse of the json gem 3.x as far as the tools need it:
// objects become map[string]any, arrays []any, numbers json.Number, and it
// refuses what the gem refuses and Go's decoder does not: duplicate keys, a
// lone surrogate escape, nesting past 100 (an empty container does not count).
func ParseJSON(raw []byte) (any, error) {
	if err := prescan(raw); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := value(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data")
	}
	return v, nil
}

func value(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '[' {
			arr := []any{}
			for dec.More() {
				v, err := value(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			_, err := dec.Token()
			return arr, err
		}
		obj := map[string]any{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key := k.(string)
			if _, dup := obj[key]; dup {
				return nil, errors.New("duplicate key " + strconv.Quote(key))
			}
			v, err := value(dec)
			if err != nil {
				return nil, err
			}
			obj[key] = v
		}
		_, err := dec.Token()
		return obj, err
	}
	return tok, nil
}

// prescan checks nesting depth and surrogate escapes on the raw bytes.
func prescan(b []byte) error {
	depth := 0
	var closers []bool // per open container: counted toward the depth?
	for i := 0; i < len(b); i++ {
		switch c := b[i]; c {
		case '[', '{':
			j := i + 1
			for j < len(b) && (b[j] == ' ' || b[j] == '\t' || b[j] == '\n' || b[j] == '\r') {
				j++
			}
			empty := j < len(b) && (b[j] == ']' || b[j] == '}')
			closers = append(closers, !empty)
			if !empty {
				depth++
				if depth > 100 {
					return errors.New("nesting too deep")
				}
			}
		case ']', '}':
			if n := len(closers); n > 0 {
				if closers[n-1] {
					depth--
				}
				closers = closers[:n-1]
			}
		case '"':
			for i++; i < len(b) && b[i] != '"'; i++ {
				if b[i] != '\\' {
					continue
				}
				i++
				if i < len(b) && b[i] == 'u' && i+4 < len(b) {
					u, err := strconv.ParseUint(string(b[i+1:i+5]), 16, 32)
					if err != nil {
						continue // Go's decoder rejects it
					}
					i += 4
					switch {
					case u >= 0xDC00 && u <= 0xDFFF:
						return errors.New("lone low surrogate")
					case u >= 0xD800 && u <= 0xDBFF:
						if i+6 < len(b) && b[i+1] == '\\' && b[i+2] == 'u' {
							if lo, err := strconv.ParseUint(string(b[i+3:i+7]), 16, 32); err == nil && lo >= 0xDC00 && lo <= 0xDFFF {
								i += 6
								continue
							}
						}
						return errors.New("lone high surrogate")
					}
				}
			}
		}
	}
	return nil
}
