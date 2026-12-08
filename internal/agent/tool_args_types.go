package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/tool"
)

// Some models write a number or a flag as a string: {"limit_lines":"102"}. The tool's own schema says the
// field is an integer, so the string can only mean one thing, and the decode error it used to cost the model a
// round trip (two of them, in the run this was found in) buys nothing.
//
// The rewrite is driven by the schema, never by how a value looks: a field declared as a string keeps its
// digits. Nothing is guessed. A string that is not exactly a number or a flag ("many", "", "1e3" for an
// integer, "007", "+5", "yes") stays as it is and the tool rejects it as before. Only top-level properties are
// read; nested objects and arrays are left alone.

// argKindRegistry remembers, per tool, which properties the schema declares as integer, number, boolean, array or object.
// The zero value is empty and a nil registry converts nothing.
type argKindRegistry struct {
	mu    sync.RWMutex
	kinds map[string]map[string]string // tool name -> property -> "integer" | "number" | "boolean"
}

// load reads the schemas of list. A tool whose schema cannot be read is skipped, and a tool already known is
// replaced, so loading the registry first and an agent's own tools after is safe.
func (r *argKindRegistry) load(ctx context.Context, list []tool.BaseTool) {
	if r == nil {
		return
	}
	found := map[string]map[string]string{}
	for _, t := range list {
		if t == nil {
			continue
		}
		info, err := t.Info(ctx)
		if err != nil || info == nil || info.ParamsOneOf == nil {
			continue
		}
		js, err := info.ParamsOneOf.ToJSONSchema()
		if err != nil || js == nil || js.Properties == nil {
			continue
		}
		var props map[string]string
		for pair := js.Properties.Oldest(); pair != nil; pair = pair.Next() {
			if pair.Value == nil {
				continue
			}
			switch pair.Value.Type {
			case "integer", "number", "boolean", "object":
				if props == nil {
					props = map[string]string{}
				}
				props[pair.Key] = pair.Value.Type
			case "array":
				if props == nil {
					props = map[string]string{}
				}
				props[pair.Key] = "array"
				if it := pair.Value.Items; it != nil && it.Type == "string" {
					props[pair.Key] = "array:string"
				}
			}
		}
		if props != nil {
			found[info.Name] = props
		}
	}
	if len(found) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.kinds == nil {
		r.kinds = make(map[string]map[string]string, len(found))
	}
	for name, props := range found {
		r.kinds[name] = props
	}
}

// coerce returns args with every string that the schema of toolName declares as an integer, number or boolean
// replaced by that value. Arguments that need no change come back byte for byte.
func (r *argKindRegistry) coerce(toolName, args string) string {
	if r == nil {
		return args
	}
	r.mu.RLock()
	props := r.kinds[toolName]
	r.mu.RUnlock()
	if len(props) == 0 {
		return args
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(args), &obj) != nil {
		return args
	}
	changed := false
	for name, kind := range props {
		raw, ok := obj[name]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			continue // not a string: already a number, a flag or something else the tool will judge
		}
		if literal, ok := scalarLiteral(kind, s); ok {
			obj[name] = json.RawMessage(literal)
			changed = true
		}
	}
	if !changed {
		return args
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // a command with && in it must not turn into \u0026\u0026 in the approval prompt
	if enc.Encode(obj) != nil {
		return args
	}
	return strings.TrimSuffix(out.String(), "\n")
}

// scalarLiteral is the JSON literal a string stands for under a declared kind, or false when it stands for
// nothing exact. A number must be a valid JSON number as written (no "+5", no ".5", no leading zeros); an
// integer must also fit 64 bits and have no fraction or exponent; a flag is "true" or "false" in any case.
func scalarLiteral(kind, s string) (string, bool) {
	s = strings.TrimSpace(s)
	switch kind {
	case "array", "array:string", "object":
		// A model that writes a list or an object as a string of JSON means the JSON. A bare word for a list of
		// strings means a one-element list. A string field is never touched: only declared arrays/objects get here.
		if s == "" {
			return "", false
		}
		want := byte('[')
		if kind == "object" {
			want = '{'
		}
		if s[0] == want {
			if json.Valid([]byte(s)) {
				return s, true
			}
			return "", false
		}
		if kind == "array:string" && s[0] != '[' && s[0] != '{' {
			b, err := json.Marshal([]string{s})
			if err == nil {
				return string(b), true
			}
		}
	case "boolean":
		switch lower := strings.ToLower(s); lower {
		case "true", "false":
			return lower, true
		}
	case "integer", "number":
		if s == "" || !(s[0] == '-' || (s[0] >= '0' && s[0] <= '9')) {
			return "", false
		}
		var n json.Number
		if json.Unmarshal([]byte(s), &n) != nil {
			return "", false
		}
		if kind == "integer" {
			if _, err := strconv.ParseInt(s, 10, 64); err != nil {
				return "", false
			}
		}
		return s, true
	}
	return "", false
}
