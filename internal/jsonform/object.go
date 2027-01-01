// Package jsonform reads small JSON configuration objects before field binding.
package jsonform

import (
	"encoding/json"
	"io"
	"strings"
)

// Object consumes exactly one object. The caller sets the byte limit and, for
// typed requests, UseNumber. Keys are unique even after JSON unescaping and
// case folding because struct fields and HTTP header names are case insensitive.
func Object(d *json.Decoder) (map[string]any, bool) {
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	fields, ok := object(d, 1)
	if !ok {
		return nil, false
	}
	_, err := d.Token()
	return fields, err == io.EOF
}

// StringLists checks forms whose arrays only contain strings. Check the named
// fields before binding too, since some binders decode a string as a new array.
// A null field retains its optional semantics, a null element is never valid.
func StringLists(fields map[string]any, names ...string) bool {
	for _, name := range names {
		if v := fields[name]; v != nil {
			if _, ok := v.([]any); !ok {
				return false
			}
		}
	}
	for _, v := range fields {
		switch v := v.(type) {
		case map[string]any:
			if !StringLists(v) {
				return false
			}
		case []any:
			for _, item := range v {
				if _, ok := item.(string); !ok {
					return false
				}
			}
		}
	}
	return true
}

func object(d *json.Decoder, depth int) (map[string]any, bool) {
	fields := make(map[string]any)
	seen := make(map[string]bool)
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil, false
		}
		folded := strings.ToUpper(strings.ToLower(key))
		if seen[folded] {
			return nil, false
		}
		seen[folded] = true
		item, ok := value(d, depth)
		if !ok {
			return nil, false
		}
		fields[key] = item
	}
	end, err := d.Token()
	return fields, err == nil && end == json.Delim('}')
}

func value(d *json.Decoder, depth int) (any, bool) {
	token, err := d.Token()
	if err != nil {
		return nil, false
	}
	delim, nested := token.(json.Delim)
	if !nested {
		return token, true
	}
	// Forms have shallow schemas. Bound recursion even for unknown fields.
	if depth >= 16 {
		return nil, false
	}
	switch delim {
	case '{':
		return object(d, depth+1)
	case '[':
		items := []any{}
		for d.More() {
			item, ok := value(d, depth+1)
			if !ok {
				return nil, false
			}
			items = append(items, item)
		}
		end, err := d.Token()
		return items, err == nil && end == json.Delim(']')
	}
	return nil, false
}
