package rubyish

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// Hash is a Ruby Hash with string keys: its keys in insertion order, and
// setting a key that is there keeps its place.
type Hash struct {
	keys []string
	vals map[string]any
}

// NewHash is an empty Hash.
func NewHash() *Hash { return &Hash{vals: map[string]any{}} }

// Set is h[k] = v.
func (h *Hash) Set(k string, v any) {
	if _, ok := h.vals[k]; !ok {
		h.keys = append(h.keys, k)
	}
	h.vals[k] = v
}

// Get is h[k]; ok is false when k is no key (Ruby's nil, as a missing key).
func (h *Hash) Get(k string) (any, bool) {
	if h == nil {
		return nil, false
	}
	v, ok := h.vals[k]
	return v, ok
}

// Value is h[k], nil when k is no key.
func (h *Hash) Value(k string) any {
	v, _ := h.Get(k)
	return v
}

// Keys is the keys in insertion order.
func (h *Hash) Keys() []string {
	if h == nil {
		return nil
	}
	return h.keys
}

// Len is h.size.
func (h *Hash) Len() int {
	if h == nil {
		return 0
	}
	return len(h.keys)
}

// ParseJSONHash is ParseJSON with every object a *Hash in the text's key
// order, as Ruby's JSON.parse keeps it. Numbers stay json.Number.
func ParseJSONHash(raw []byte) (any, error) {
	if err := prescan(raw); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := orderedValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data")
	}
	return v, nil
}

func orderedValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	if delim == '[' {
		arr := []any{}
		for dec.More() {
			v, err := orderedValue(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		_, err := dec.Token()
		return arr, err
	}
	obj := NewHash()
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key := k.(string)
		if _, dup := obj.vals[key]; dup {
			return nil, errors.New("duplicate key")
		}
		v, err := orderedValue(dec)
		if err != nil {
			return nil, err
		}
		obj.Set(key, v)
	}
	_, err = dec.Token()
	return obj, err
}
