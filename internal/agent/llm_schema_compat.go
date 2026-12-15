package agent

import (
	"bytes"
	"encoding/json"
)

// A tool's parameters are a JSON Schema, and a JSON Schema may say "anything" with the bare word true where
// a schema is expected. Go's [][]any comes out as {"type":"array","items":{"type":"array","items":true}}.
// That is valid and OpenAI takes it, but some backends behind OpenAI-compatible gateways do not: the one
// serving kimi-k3 answered 400 "当前模型不支持函数调用" (this model does not support function calling) to a
// request whose only fault was one tool with such an items, and refused every request from the agent
// because the agent sends all its tools every time. The empty schema {} means exactly the same and is
// accepted everywhere, so the request is rewritten on its way out.
//
// Only the parameters of a tool that has such a place are touched; every other byte of the request stays
// as it was, so what the gateway caches by prefix does not move.

// normalizeToolSchemas returns body with every bare true schema inside a tool's parameters written as {}.
// It returns body itself when there is nothing to change or when body is not a request it understands.
func normalizeToolSchemas(body []byte) []byte {
	start, end, ok := valueSpan(body, "tools")
	if !ok {
		return body
	}
	var tools []json.RawMessage
	if err := json.Unmarshal(body[start:end], &tools); err != nil || len(tools) == 0 {
		return body
	}
	changed := false
	for i := range tools {
		if fixed, ok := fixToolParameters(tools[i]); ok {
			tools[i] = fixed
			changed = true
		}
	}
	if !changed {
		return body
	}
	var list bytes.Buffer
	list.WriteByte('[')
	for i, t := range tools {
		if i > 0 {
			list.WriteByte(',')
		}
		list.Write(t)
	}
	list.WriteByte(']')
	return splice(body, start, end, list.Bytes())
}

// fixToolParameters rewrites the parameters of one tool. A chat-completions tool keeps them under
// function.parameters, a Responses tool directly under parameters.
func fixToolParameters(tool json.RawMessage) (json.RawMessage, bool) {
	for _, path := range [][]string{{"function", "parameters"}, {"parameters"}} {
		start, end, ok := valueSpan(tool, path...)
		if !ok {
			continue
		}
		var schema any
		dec := json.NewDecoder(bytes.NewReader(tool[start:end]))
		dec.UseNumber() // numbers go back out exactly as they came in
		if dec.Decode(&schema) != nil || !fixSchema(schema) {
			return tool, false
		}
		var fixed bytes.Buffer
		enc := json.NewEncoder(&fixed)
		enc.SetEscapeHTML(false)
		if enc.Encode(schema) != nil {
			return tool, false
		}
		return splice(tool, start, end, bytes.TrimRight(fixed.Bytes(), "\n")), true
	}
	return tool, false
}

// fixSchema rewrites bare true into {} in every place a schema is expected below node, in place, and says
// whether it changed anything. It goes by what each keyword means, not by its spelling: a property that
// happens to be called "items" is a schema like any other, while default, enum and const hold data and are
// left alone. additionalProperties keeps its boolean: writing it that way is the normal case and every
// backend takes it.
func fixSchema(node any) bool {
	m, ok := node.(map[string]any)
	if !ok {
		return false
	}
	changed := false
	for key, v := range m {
		switch key {
		case "items":
			if list, isList := v.([]any); isList { // the tuple form
				changed = fixEach(list) || changed
			} else {
				changed = fixSlot(m, key) || changed
			}
		case "additionalItems", "contains", "propertyNames", "not", "if", "then", "else", "contentSchema":
			changed = fixSlot(m, key) || changed
		case "prefixItems", "allOf", "anyOf", "oneOf":
			if list, isList := v.([]any); isList {
				changed = fixEach(list) || changed
			}
		case "properties", "patternProperties", "$defs", "definitions", "dependentSchemas":
			if named, isMap := v.(map[string]any); isMap {
				for name := range named {
					changed = fixSlot(named, name) || changed
				}
			}
		case "additionalProperties", "unevaluatedProperties", "unevaluatedItems":
			if _, isSchema := v.(map[string]any); isSchema {
				changed = fixSchema(v) || changed
			}
		}
	}
	return changed
}

// fixSlot makes whatever schema sits in m[key] an object: true becomes {}, an object is fixed inside.
func fixSlot(m map[string]any, key string) bool {
	switch s := m[key].(type) {
	case bool:
		if s {
			m[key] = map[string]any{}
			return true
		}
	case map[string]any:
		return fixSchema(s)
	}
	return false
}

// fixEach does the same for a list of schemas.
func fixEach(list []any) bool {
	changed := false
	for i, el := range list {
		switch s := el.(type) {
		case bool:
			if s {
				list[i] = map[string]any{}
				changed = true
			}
		case map[string]any:
			changed = fixSchema(s) || changed
		}
	}
	return changed
}

// valueSpan finds the value stored under the object keys in path and says where it sits in raw.
func valueSpan(raw []byte, path ...string) (start, end int, ok bool) {
	offset := 0
	for _, want := range path {
		dec := json.NewDecoder(bytes.NewReader(raw))
		if t, err := dec.Token(); err != nil || t != json.Delim('{') {
			return 0, 0, false
		}
		found := false
		for dec.More() {
			t, err := dec.Token()
			key, isKey := t.(string)
			if err != nil || !isKey {
				return 0, 0, false
			}
			var v json.RawMessage
			if dec.Decode(&v) != nil {
				return 0, 0, false
			}
			if key == want {
				// v is the value without the space before it, and the decoder now stands just past it.
				to := int(dec.InputOffset())
				from := to - len(v)
				offset += from
				raw = raw[from:to]
				found = true
				break
			}
		}
		if !found {
			return 0, 0, false
		}
	}
	return offset, offset + len(raw), true
}

// splice returns raw with raw[start:end] replaced by with.
func splice(raw []byte, start, end int, with []byte) []byte {
	out := make([]byte, 0, len(raw)-(end-start)+len(with))
	out = append(out, raw[:start]...)
	out = append(out, with...)
	return append(out, raw[end:]...)
}
