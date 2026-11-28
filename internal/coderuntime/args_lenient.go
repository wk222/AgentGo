package coderuntime

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// DecodeArgs decodes a tool call's JSON arguments into into, forgiving the one
// slip models make all the time: a number, boolean, list or object sent as a
// string ("offset": "50", "edits": "[{...}]", "replace_all": "true"). Text
// protocols and gateways that translate a model's native calls produce these.
//
// Only a value Go could not place is touched, and only when the string holds
// valid JSON of another kind (or is empty, which counts as "not given").
// Anything else keeps the decoder's own error, which names the field.
func DecodeArgs(argsJSON string, into any) error {
	data := []byte(argsJSON)
	err := json.Unmarshal(data, into)
	var typeErr *json.UnmarshalTypeError
	var tree any
	for round := 0; err != nil && errors.As(err, &typeErr) && typeErr.Value == "string" && round < 16; round++ {
		if tree == nil {
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.UseNumber()
			if dec.Decode(&tree) != nil {
				return err
			}
		}
		if !coerceField(tree, strings.Split(typeErr.Field, ".")) {
			return err
		}
		fixed, mErr := json.Marshal(tree)
		if mErr != nil {
			return err
		}
		data = fixed
		err = json.Unmarshal(data, into)
	}
	return err
}

// coerceField rewrites the string found at path inside node into the JSON
// value it spells. The path comes from json.UnmarshalTypeError.Field, so list
// positions appear as numbers ("edits.0.replace_all"). It reports whether
// anything changed.
func coerceField(node any, path []string) bool {
	if len(path) == 0 {
		return false
	}
	switch n := node.(type) {
	case map[string]any:
		child, ok := n[path[0]]
		if !ok {
			return false
		}
		if len(path) > 1 {
			return coerceField(child, path[1:])
		}
		text, isString := child.(string)
		if !isString {
			return false
		}
		value, drop, ok := valueOfString(text)
		if !ok {
			return false
		}
		if drop {
			delete(n, path[0])
		} else {
			n[path[0]] = value
		}
		return true
	case []any:
		if at, err := strconv.Atoi(path[0]); err == nil {
			if at < 0 || at >= len(n) {
				return false
			}
			return coerceField(n[at], path[1:])
		}
		changed := false
		for _, item := range n {
			if coerceField(item, path) {
				changed = true
			}
		}
		return changed
	}
	return false
}

// valueOfString reads text as the JSON value it spells. An empty string means
// the argument was left out (drop). Text that is not JSON, or is itself a JSON
// string, is not a slip we can undo.
func valueOfString(text string) (value any, drop, ok bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, true, true
	}
	if text[0] == '"' {
		return nil, false, false
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil || dec.More() {
		return nil, false, false
	}
	return value, false, true
}
