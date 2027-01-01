package jsonform

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestObjectFormDecoder(t *testing.T) {
	parse := func(text string) (map[string]any, bool) {
		dec := json.NewDecoder(strings.NewReader(text))
		dec.UseNumber()
		return Object(dec)
	}
	for _, text := range []string{
		"", "null", "[]", "3", "{", `{"a"}`, `{"a":}`, `{"a":"x"`, `{"a":[0}`,
		`{"a":{]}`, `{"a":true,}`, `{"a":[1,]}`, "{} true", "{} {}", "{}!",
		`{"a":null,"a":null}`, `{"nested":{"id":"x","ID":"y"}}`,
		`{"list":[{"name":false,"\u006eame":true}]}`, `{"keys":{"K":1,"\u212a":2}}`,
		`{"x":` + strings.Repeat("[", 16) + strings.Repeat("]", 16) + "}",
	} {
		if _, ok := parse(text); ok {
			t.Errorf("accepted invalid or ambiguous form %q", text)
		}
	}
	got, ok := parse(" " + `{"a":[{},{"id":null},{"ID":2}],"b":[],"c":9007199254740993,"d":"{}"}` + "\n")
	if !ok || got["c"] != json.Number("9007199254740993") || got["d"] != "{}" {
		t.Fatal("valid form or exact integer lost")
	}
	if list, ok := got["b"].([]any); !ok || list == nil || len(list) != 0 {
		t.Fatal("empty array must remain distinct from null")
	}
}
