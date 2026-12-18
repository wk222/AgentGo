package geminiweb

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// A large tool set costs more to describe than the conversation it serves:
// every full JSON schema is sent into the webpage chat. Above compactToolsAbove
// bytes of schemas the prompt lists one signature line per tool instead, and
// two helper tools, answered inside this extension without a trip to AgentGo,
// give the model the exact schema or a keyword search when it needs them.
const (
	compactToolsAbove  = 6000
	compactIndexBudget = 12000
	maxHelperRounds    = 3
	maxLookupHits      = 30
	maxSchemaBytes     = 24 << 10

	helperLookup = "tool_lookup"
	helperSchema = "get_tool_schema"
)

func isHelperName(name string) bool { return name == helperLookup || name == helperSchema }

// useCompactTools reports whether a request's tools are described by signatures.
// Forced tool choices keep the full schemas: the reply must be one real call.
func useCompactTools(r chatRequest) bool {
	mode, name, err := r.choice()
	if err != nil || mode != "auto" || name != "" || len(r.Tools) == 0 {
		return false
	}
	for _, t := range r.Tools {
		if isHelperName(t.Function.Name) {
			return false
		}
	}
	raw, _ := json.Marshal(r.Tools)
	return len(raw) > compactToolsAbove
}

type schemaProp struct {
	Type  json.RawMessage   `json:"type"`
	Enum  []json.RawMessage `json:"enum"`
	Items *schemaProp       `json:"items"`
	Req   []string          `json:"required"`
}

type toolSchema struct {
	Properties map[string]schemaProp `json:"properties"`
	Required   []string              `json:"required"`
}

func typeName(raw json.RawMessage) string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		for _, t := range many {
			if t != "null" {
				return t
			}
		}
	}
	return ""
}

func objectHint(required []string) string {
	switch {
	case len(required) == 0:
		return "object"
	case len(required) <= 3:
		return "{" + strings.Join(required, ",") + "}"
	}
	return "{" + strings.Join(required[:3], ",") + ",…}"
}

func typeHint(p schemaProp) string {
	if len(p.Enum) > 0 && len(p.Enum) <= 4 {
		values := make([]string, 0, len(p.Enum))
		for _, v := range p.Enum {
			values = append(values, strings.Trim(string(v), `"`))
		}
		return strings.Join(values, "|")
	}
	switch typeName(p.Type) {
	case "boolean":
		return "bool"
	case "integer":
		return "int"
	case "number":
		return "num"
	case "object":
		return objectHint(p.Req)
	case "array":
		if p.Items == nil {
			return "array"
		}
		switch typeName(p.Items.Type) {
		case "object":
			return objectHint(p.Items.Req) + "[]"
		case "string":
			return "string[]"
		}
		return "array"
	}
	return ""
}

// compactSignature renders "(path, mode: a|b, limit?: int)": required
// parameters first, then the optional ones, with a short type hint each.
func compactSignature(parameters json.RawMessage) string {
	var s toolSchema
	if len(parameters) == 0 || json.Unmarshal(parameters, &s) != nil || len(s.Properties) == 0 {
		return "()"
	}
	required := map[string]bool{}
	var names []string
	for _, n := range s.Required {
		if _, ok := s.Properties[n]; ok && !required[n] {
			required[n] = true
			names = append(names, n)
		}
	}
	var optional []string
	for n := range s.Properties {
		if !required[n] {
			optional = append(optional, n)
		}
	}
	sort.Strings(optional)
	names = append(names, optional...)
	const maxParams = 10
	parts := make([]string, 0, maxParams+1)
	for i, n := range names {
		if i == maxParams {
			parts = append(parts, "…")
			break
		}
		label := n
		if !required[n] {
			label += "?"
		}
		if hint := typeHint(s.Properties[n]); hint != "" {
			label += ": " + hint
		}
		parts = append(parts, label)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// summary is the first sentence of a description, cut at a word boundary.
func summary(description string, limit int) string {
	d := strings.Join(strings.Fields(description), " ")
	for i, c := range d {
		if c == '。' || (c == '.' || c == '!' || c == '?') && strings.HasPrefix(d[i+1:], " ") {
			d = d[:i+len(string(c))]
			break
		}
	}
	runes := []rune(d)
	if len(runes) <= limit {
		return d
	}
	cut := string(runes[:limit-1])
	if i := strings.LastIndexByte(cut, ' '); i > limit/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, ",;:-") + "…"
}

func toolLine(t tool) string {
	line := "- " + t.Function.Name + compactSignature(t.Function.Parameters)
	if s := summary(t.Function.Description, 90); s != "" {
		line += " — " + s
	}
	return line
}

// compactToolIndex lists tools with signatures until the byte budget is spent;
// the rest are named only (they stay callable and can be asked about).
func compactToolIndex(r chatRequest) string {
	var b strings.Builder
	var rest []string
	for _, t := range r.Tools {
		line := toolLine(t)
		if len(rest) == 0 && b.Len()+len(line) <= compactIndexBudget {
			b.WriteString(line + "\n")
			continue
		}
		rest = append(rest, t.Function.Name)
	}
	if len(rest) > 0 {
		fmt.Fprintf(&b, "- More tools, names only (%d): %s\n", len(rest), strings.Join(rest, ", "))
	}
	return b.String()
}

const helperExplanation = `Two helper tools are answered right here in this chat, not by the host. Call a helper alone in its reply, never together with other tools:
- tool_lookup(query: string) lists tools matching a keyword (empty query lists all).
- get_tool_schema(names: string[]) returns the exact JSON schema of those tools; use it for optional parameters or formats the signature does not show.
`

func writeCompactTools(b *strings.Builder, r chatRequest) {
	fmt.Fprintf(b, "\nAvailable AgentGo tools (executed by the host, not by this website). Each line is name(required, optional?: type) — summary:\n%s%s", compactToolIndex(r), helperExplanation)
}

// isHelperTurn reports a reply that only asks the helper tools.
func isHelperTurn(a answer) bool {
	if len(a.ToolCalls) == 0 {
		return false
	}
	for _, c := range a.ToolCalls {
		if !isHelperName(c.Function.Name) {
			return false
		}
	}
	return true
}

func toolByName(r chatRequest, name string) (tool, bool) {
	for _, t := range r.Tools {
		if t.Function.Name == name {
			return t, true
		}
	}
	return tool{}, false
}

func lookupTools(r chatRequest, query string) string {
	query = strings.ToLower(strings.TrimSpace(query))
	var tokens []string
	if query != "*" && query != "all" {
		tokens = strings.Fields(query)
	}
	// Every keyword must match; when none does, any keyword will do.
	matches := func(t tool, everyKeyword bool) bool {
		hay := strings.ToLower(t.Function.Name + " " + t.Function.Description)
		found := 0
		for _, tok := range tokens {
			if strings.Contains(hay, tok) {
				found++
			}
		}
		if everyKeyword {
			return found == len(tokens)
		}
		return found > 0
	}
	var hits []tool
	for _, everyKeyword := range []bool{true, false} {
		for _, t := range r.Tools {
			if matches(t, everyKeyword) {
				hits = append(hits, t)
			}
		}
		if len(hits) > 0 || len(tokens) < 2 {
			break
		}
	}
	if len(hits) == 0 {
		return fmt.Sprintf("No tools match %q.", query)
	}
	var b strings.Builder
	for i, t := range hits {
		if i == maxLookupHits {
			fmt.Fprintf(&b, "… %d more; narrow the query\n", len(hits)-i)
			break
		}
		b.WriteString(toolLine(t) + "\n")
	}
	return b.String()
}

func schemaOf(r chatRequest, names []string) string {
	type entry struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters,omitempty"`
	}
	var found []entry
	var missing []string
	for _, n := range names {
		if t, ok := toolByName(r, n); ok {
			found = append(found, entry{t.Function.Name, summary(t.Function.Description, 400), t.Function.Parameters})
		} else {
			missing = append(missing, n)
		}
	}
	raw, _ := json.Marshal(found)
	out := string(raw)
	if len(found) == 0 {
		out = "No matching tools."
	}
	if len(out) > maxSchemaBytes {
		out = out[:maxSchemaBytes] + "…(cut; ask for fewer tools at a time)"
	}
	if len(missing) > 0 {
		out += "\nUnknown tools: " + strings.Join(missing, ", ") + ". Use tool_lookup to search."
	}
	return out
}

// runHelpers answers the helper calls of one reply.
func runHelpers(r chatRequest, calls []toolCall) []map[string]string {
	out := make([]map[string]string, 0, len(calls))
	for _, c := range calls {
		var args struct {
			Query string   `json:"query"`
			Names []string `json:"names"`
			Name  string   `json:"name"`
		}
		_ = json.Unmarshal([]byte(c.Function.Arguments), &args)
		var result string
		if c.Function.Name == helperLookup {
			result = lookupTools(r, args.Query)
		} else {
			names := args.Names
			if args.Name != "" {
				names = append(names, args.Name)
			}
			result = schemaOf(r, names)
		}
		out = append(out, map[string]string{"tool": c.Function.Name, "result": result})
	}
	return out
}

// buildHelperPrompt carries the helper results back into the chat and asks the
// model to continue the same turn.
func buildHelperPrompt(r chatRequest, calls []toolCall, nonce string) (string, error) {
	var b strings.Builder
	b.WriteString("Helper tool results (answered by the host; nothing was executed). Continue your turn using them:\n")
	for _, rec := range runHelpers(r, calls) {
		fmt.Fprintf(&b, "\n## %s\n%s\n", rec["tool"], rec["result"])
	}
	if err := writeProtocolInstructions(&b, r, nonce, true); err != nil {
		return "", err
	}
	return b.String(), nil
}
