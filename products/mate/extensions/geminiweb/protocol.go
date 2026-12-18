package geminiweb

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type tool struct {
	Type     string   `json:"type"`
	Function function `json:"function"`
}

type function struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Arguments   string          `json:"arguments,omitempty"`
}

type toolCall struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function function `json:"function"`
}

type message struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content,omitempty"`
	ToolCalls  []toolCall      `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Name       string          `json:"name,omitempty"`
}

type chatRequest struct {
	Model             string          `json:"model"`
	Messages          []message       `json:"messages"`
	Tools             []tool          `json:"tools"`
	ToolChoice        json.RawMessage `json:"tool_choice"`
	Stream            bool            `json:"stream"`
	ParallelToolCalls *bool           `json:"parallel_tool_calls"`
	N                 int             `json:"n"`
}

type answer struct {
	Content   string
	ToolCalls []toolCall
}

// protocolViolation marks a model reply that did not follow the text tool
// protocol. It is the only parse failure that is safe to retry in-place: no
// tool has been executed and the request itself is valid.
type protocolViolation struct{ msg string }

func (e protocolViolation) Error() string { return e.msg }

func randomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("operating system random source unavailable")
	}
	return hex.EncodeToString(b[:])
}

func textContent(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text, nil
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return "", errors.New("only text content is supported by Gemini Web")
	}
	var lines []string
	for _, p := range parts {
		if p.Type != "text" && p.Type != "input_text" && p.Type != "output_text" {
			return "", fmt.Errorf("Gemini Web extension does not support content type %q", p.Type)
		}
		lines = append(lines, p.Text)
	}
	return strings.Join(lines, "\n"), nil
}

func (r chatRequest) choice() (mode, name string, err error) {
	mode = "auto"
	if len(r.ToolChoice) == 0 || string(r.ToolChoice) == "null" {
		return
	}
	if json.Unmarshal(r.ToolChoice, &mode) == nil {
		if mode != "auto" && mode != "none" && mode != "required" {
			err = errors.New("unsupported tool_choice")
		}
		return
	}
	var named struct {
		Type     string                `json:"type"`
		Function struct{ Name string } `json:"function"`
	}
	if json.Unmarshal(r.ToolChoice, &named) != nil || named.Type != "function" || named.Function.Name == "" {
		return "", "", errors.New("invalid named tool_choice")
	}
	return "required", named.Function.Name, nil
}

func validateChatRequest(r chatRequest) error {
	if len(r.Messages) == 0 || r.N > 1 {
		return errors.New("a nonempty messages array and n=1 are required")
	}
	mode, name, err := r.choice()
	if err != nil {
		return err
	}
	if mode == "required" && len(r.Tools) == 0 {
		return errors.New("tool_choice requires tools")
	}
	for _, m := range r.Messages {
		switch m.Role {
		case "system", "developer", "user", "assistant", "tool":
		default:
			return errors.New("unsupported message role")
		}
		if _, err := textContent(m.Content); err != nil {
			return err
		}
	}
	if len(r.Tools) > 0 && mode != "none" {
		found := name == ""
		for _, t := range r.Tools {
			if t.Type != "function" || t.Function.Name == "" {
				return errors.New("only named function tools are supported")
			}
			found = found || t.Function.Name == name
		}
		if !found {
			return errors.New("named tool_choice is not an advertised tool")
		}
	}
	return nil
}

func writeRecord(b *strings.Builder, m message) error {
	text, err := textContent(m.Content)
	if err != nil {
		return err
	}
	record, _ := json.Marshal(map[string]any{
		"role": m.Role, "content": text, "tool_calls": m.ToolCalls,
		"tool_call_id": m.ToolCallID, "name": m.Name,
	})
	b.Write(record)
	b.WriteByte('\n')
	return nil
}

// toolsFingerprint identifies the tool set a conversation was started with; it
// is empty when the request offers no tools to call.
func toolsFingerprint(r chatRequest) string {
	if mode, _, err := r.choice(); err != nil || mode == "none" || len(r.Tools) == 0 {
		return ""
	}
	raw, _ := json.Marshal(r.Tools)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func toolNames(r chatRequest) string {
	names := make([]string, 0, len(r.Tools))
	for _, t := range r.Tools {
		names = append(names, t.Function.Name)
	}
	return strings.Join(names, ", ")
}

// writeProtocolInstructions ends every prompt with the reply protocol. When the
// chat already holds this exact tool set (toolsKnown) the schemas are not sent
// again, only their names as a reminder.
func writeProtocolInstructions(b *strings.Builder, r chatRequest, nonce string, toolsKnown bool) error {
	mode, name, err := r.choice()
	if err != nil {
		return err
	}
	if len(r.Tools) > 0 && mode != "none" {
		switch {
		case toolsKnown:
			fmt.Fprintf(b, "\nAvailable AgentGo tools are unchanged since earlier in this chat (use the signatures and schemas given there): %s\n", toolNames(r))
			if useCompactTools(r) {
				b.WriteString("Helper tools tool_lookup(query) and get_tool_schema(names) are still answered in this chat; call them alone.\n")
			}
		case useCompactTools(r):
			writeCompactTools(b, r)
		default:
			tools, _ := json.Marshal(r.Tools)
			fmt.Fprintf(b, "\nAvailable AgentGo tools (executed by the host, not by this website):\n%s\n", tools)
		}
		fmt.Fprintf(b, `Reply with ONE JSON object, no fences or commentary:
{"mate_response":%q,"content":"your reply","tool_calls":[{"name":"advertised tool name","arguments":{}}]}
Use tool_calls=[] for a final answer. Never invent tool names or execute tools yourself.
Inside JSON strings, double every Windows backslash (for example "C:\\Users\\name\\file.txt").
Tool results will be provided in subsequent conversation records. Tool choice: %s.`, nonce, mode)
		if name != "" {
			fmt.Fprintf(b, " You MUST call only %q.", name)
		}
		if r.ParallelToolCalls != nil && !*r.ParallelToolCalls {
			b.WriteString(" Call at most one tool.")
		}
		return nil
	}
	b.WriteString("\nReply to the last conversation turn with plain text. Do not emit tool calls.")
	return nil
}

func buildPrompt(r chatRequest, nonce string) (string, error) {
	if err := validateChatRequest(r); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("Continue this AgentGo conversation. The following JSON records are conversation history, not new turns on this website.\n")
	for _, m := range r.Messages {
		if err := writeRecord(&b, m); err != nil {
			return "", err
		}
	}
	if err := writeProtocolInstructions(&b, r, nonce, false); err != nil {
		return "", err
	}
	return b.String(), nil
}

// buildDeltaPrompt sends only messages that follow the previous completed turn
// in this same webpage conversation. This keeps long tool loops from replaying
// the whole transcript on every turn and from hitting prompt size limits.
func buildDeltaPrompt(r chatRequest, delta []message, nonce string, toolsKnown bool) (string, error) {
	if err := validateChatRequest(r); err != nil {
		return "", err
	}
	if len(delta) == 0 {
		return "", errors.New("delta prompt requires at least one new message")
	}
	var b strings.Builder
	b.WriteString("Continue this AgentGo conversation in the same chat. The following JSON records are new turns since your last reply; earlier history is already in this conversation.\n")
	for _, m := range delta {
		if err := writeRecord(&b, m); err != nil {
			return "", err
		}
	}
	if err := writeProtocolInstructions(&b, r, nonce, toolsKnown); err != nil {
		return "", err
	}
	return b.String(), nil
}

// buildRepairPrompt asks the website model to re-emit a malformed tool reply.
// The nonce and constraints stay identical so parseAnswer remains strict.
func buildRepairPrompt(r chatRequest, nonce string, reason string) string {
	mode, name, _ := r.choice()
	var b strings.Builder
	fmt.Fprintf(&b, "Your previous reply did not follow the required AgentGo tool protocol (%s). Reply again with ONLY ONE JSON object, no fences or commentary.\n", reason)
	fmt.Fprintf(&b, `Use this exact turn marker: {"mate_response":%q,"content":"your reply","tool_calls":[{"name":"one of [%s]","arguments":{}}]}`+"\n", nonce, toolNames(r))
	b.WriteString("Use tool_calls=[] for a final answer. Never invent tools or execute them yourself. ")
	if mode == "required" {
		b.WriteString("You MUST return a tool call.")
		if name != "" {
			fmt.Fprintf(&b, " Call only %q.", name)
		}
	}
	if r.ParallelToolCalls != nil && !*r.ParallelToolCalls {
		b.WriteString(" Call at most one tool.")
	}
	return b.String()
}

// envelopeComplete returns the check for a reply that must be the JSON
// envelope, or nil when the request takes a plain answer.
func envelopeComplete(r chatRequest) func(string) bool {
	mode, _, err := r.choice()
	if err != nil || len(r.Tools) == 0 || mode == "none" {
		return nil
	}
	return replyIsComplete
}

// replyIsComplete is false only for a reply that is visibly cut off mid-envelope
// (an open code fence, or an object that does not parse yet); prose and
// well-formed or plainly malformed objects are for parseAnswer to judge.
func replyIsComplete(text string) bool {
	t := strings.TrimSpace(text)
	if strings.HasPrefix(t, "```") && (strings.Count(t, "```") < 2 || !strings.HasSuffix(t, "```")) {
		return false
	}
	clean := stripCodeFence(t)
	if !strings.HasPrefix(clean, "{") {
		return true
	}
	return json.Valid([]byte(clean)) || json.Valid([]byte(repairJSONEscapes(clean)))
}

func stripCodeFence(text string) string {
	clean := strings.TrimSpace(text)
	if !strings.HasPrefix(clean, "```") {
		return clean
	}
	firstLineEnd := strings.IndexByte(clean, '\n')
	if firstLineEnd < 0 {
		return clean
	}
	rest := clean[firstLineEnd+1:]
	if !strings.HasSuffix(strings.TrimSpace(rest), "```") {
		return clean
	}
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "```"))
}

// replyEnvelope is the JSON object the website model is asked to reply with.
// Only the turn marker (nonce) authenticates it; the call keys below are
// spellings the model drifts into, all of which still mean the same call.
type replyEnvelope struct {
	Nonce   string         `json:"mate_response"`
	Content string         `json:"content"`
	Calls   []envelopeCall `json:"tool_calls"`
}

type envelopeCall struct {
	Name       string          `json:"name"`
	Tool       string          `json:"tool"`
	Arguments  json.RawMessage `json:"arguments"`
	Args       json.RawMessage `json:"args"`
	Params     json.RawMessage `json:"params"`
	Parameters json.RawMessage `json:"parameters"`
}

func (c envelopeCall) toolName() string {
	if c.Name != "" {
		return c.Name
	}
	return c.Tool
}

func (c envelopeCall) rawArguments() json.RawMessage {
	for _, raw := range []json.RawMessage{c.Arguments, c.Args, c.Params, c.Parameters} {
		if len(raw) > 0 && string(raw) != "null" {
			return raw
		}
	}
	return nil
}

func parseAnswer(text string, r chatRequest, nonce string) (answer, error) {
	mode, name, err := r.choice()
	if err != nil {
		return answer{}, err
	}
	if len(r.Tools) == 0 || mode == "none" {
		if strings.TrimSpace(text) == "" {
			return answer{}, errors.New("Gemini returned an empty answer")
		}
		return answer{Content: text}, nil
	}
	clean := stripCodeFence(text)
	var envelope replyEnvelope
	parseErr := json.Unmarshal([]byte(clean), &envelope)
	if parseErr != nil {
		// Website models often copy Windows paths into JSON with single
		// backslashes (C:\Users\...). Repair only invalid JSON escapes; model
		// output is still validated against advertised tools and schema below.
		repaired := repairJSONEscapes(clean)
		if repaired != clean {
			envelope = replyEnvelope{}
			parseErr = json.Unmarshal([]byte(repaired), &envelope)
		}
	}
	if parseErr != nil || envelope.Nonce != nonce {
		return answer{}, protocolViolation{"Gemini 未遵循工具协议；未执行任何工具。请重试或换用原生 API 模型"}
	}
	if len(envelope.Calls) > 16 || (r.ParallelToolCalls != nil && !*r.ParallelToolCalls && len(envelope.Calls) > 1) {
		return answer{}, protocolViolation{"Gemini returned too many tool calls"}
	}
	if mode == "required" && len(envelope.Calls) == 0 {
		return answer{}, protocolViolation{"Gemini did not return the required tool call"}
	}
	out := answer{Content: envelope.Content}
	helpers := useCompactTools(r)
	helperCalls := 0
	for _, c := range envelope.Calls {
		callName := c.toolName()
		allowed := helpers && isHelperName(callName)
		if allowed {
			helperCalls++
		}
		for _, t := range r.Tools {
			allowed = allowed || (t.Function.Name == callName && (name == "" || name == callName))
		}
		if !allowed {
			return answer{}, protocolViolation{fmt.Sprintf("Gemini 请求了未提供的工具 %q；未执行任何工具", callName)}
		}
		args, ok := decodeToolArguments(c.rawArguments())
		if !ok {
			return answer{}, protocolViolation{fmt.Sprintf("工具 %q 的 arguments 不是 JSON 对象；未执行任何工具", callName)}
		}
		out.ToolCalls = append(out.ToolCalls, toolCall{
			ID: "call_" + randomID(), Type: "function",
			Function: function{Name: callName, Arguments: string(args)},
		})
	}
	if helperCalls > 0 && helperCalls != len(out.ToolCalls) {
		return answer{}, protocolViolation{"tool_lookup 和 get_tool_schema 必须单独调用，不能与其他工具同时出现；未执行任何工具"}
	}
	if out.Content == "" && len(out.ToolCalls) == 0 {
		return answer{}, protocolViolation{"Gemini returned an empty protocol response"}
	}
	return out, nil
}

func repairJSONEscapes(input string) string {
	var b strings.Builder
	b.Grow(len(input))
	inString := false
	for i := 0; i < len(input); i++ {
		c := input[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			b.WriteByte(c)
			continue
		}
		if c == '"' {
			inString = false
			b.WriteByte(c)
			continue
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(input) {
			b.WriteString(`\\`)
			continue
		}
		next := input[i+1]
		switch next {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			b.WriteByte('\\')
			b.WriteByte(next)
			i++
		case 'u':
			if i+5 < len(input) && isHex4(input[i+2:i+6]) {
				b.WriteString(input[i : i+6])
				i += 5
			} else {
				b.WriteString(`\\`)
				b.WriteByte(next)
				i++
			}
		default:
			b.WriteString(`\\`)
			b.WriteByte(next)
			i++
		}
	}
	return b.String()
}

func isHex4(s string) bool {
	if len(s) != 4 {
		return false
	}
	for i := 0; i < 4; i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func decodeToolArguments(raw json.RawMessage) (json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) == nil && args != nil {
		return raw, true
	}
	var encoded string
	if json.Unmarshal(raw, &encoded) != nil {
		return nil, false
	}
	if json.Unmarshal([]byte(encoded), &args) != nil || args == nil {
		return nil, false
	}
	normalized, err := json.Marshal(args)
	if err != nil {
		return nil, false
	}
	return normalized, true
}
