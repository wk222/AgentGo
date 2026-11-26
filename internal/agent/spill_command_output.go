package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"regexp"
	"strings"
	"sync"

	"agentgo/internal/spill"
)

// commandOutputFields are the text fields of a command's JSON result that hold its bulk: execute_bash, the
// Python runner, the elevated runner and the skill runner answer {"stdout": "...", "stderr": "...",
// "exit_code": N}; the shell-session and code-mode tools put theirs in "output".
//
// Such a result is ONE physical line however many lines of output it carries (the newlines are escaped), so the
// line-based test in spillWouldShrink took it for a file read and left it whole. A failing `go test ./...` of
// 660 KB then sat in the conversation until the spine cut it, and the summary middleware, which runs before the
// spine, counted 223 000 tokens and sent the whole thing to the summary model (a 676 KB request, ten seconds,
// result discarded). The fix is to look inside the object: only these fields, so that file reads and other JSON
// answers keep the behaviour they were measured with.
var commandOutputFields = map[string]bool{"stdout": true, "stderr": true, "output": true}

const (
	commandHeadLines     = 5   // how the command started
	commandTailLines     = 20  // how it ended: the summary, the last error
	commandSignalLines   = 20  // lines of the omitted part that look like a failure, at most
	commandSignalContext = 2   // lines shown after each of them: the failing test's own message, the stack
	commandSignalWidth   = 200 // characters kept of each line shown
)

// signalLine picks the lines of a log a reader looks for first. The generic preview (the first 12 and the last 5
// lines) leaves them out: a test run of 8 500 lines whose three failures are in the middle came to "ok ... [no
// test files]" and a lone "FAIL", which tells the model less than the 12 KB cut the spine makes of the same
// output, and a tool result it cannot act on is worse than a large one.
var signalLine = regexp.MustCompile(`(?i)(fail|panic|fatal|error|exception|traceback|assert|segmentation fault|undefined|cannot |denied|npm err|\bE\s{2,}\S)`)

// zeroReport is a line that mentions a failure only to say there was none ("0 errors", "failures: 0").
var zeroReport = regexp.MustCompile(`(?i)(\b0\s+(errors?|failures?|failed)\b|\b(errors?|failures?|failed)\s*[:=]\s*0\b|\bno\s+(errors?|failures?)\b)`)

// offloadCommandFields moves the bulky text fields of a command tool's JSON result to the spill store and leaves
// a preview and a locator in their place. The rest of the object (exit_code, message, the order of the keys, the
// other fields byte for byte) is kept as it was. It reports false when there is nothing to move: the content is
// not a JSON object, or none of the command fields is big enough for the preview to save anything.
func (m *SpillMiddleware) offloadCommandFields(ctx context.Context, sessionID, toolCallID, toolName, content string) (string, bool) {
	if !strings.HasPrefix(strings.TrimSpace(content), "{") {
		return "", false
	}
	fields, ok := splitJSONObject(content)
	if !ok {
		return "", false
	}
	moved := false
	for i, f := range fields {
		if !commandOutputFields[f.key] || len(f.value) == 0 || f.value[0] != '"' {
			continue
		}
		var text string
		if json.Unmarshal(f.value, &text) != nil {
			continue
		}
		if m.small("", text) || !commandPreviewWouldShrink(text) {
			continue
		}
		record, err := m.store.Save(ctx, sessionID, toolCallID, toolName+"."+f.key, []byte(text))
		if err != nil {
			warnSpillFailure(toolName, err)
			continue
		}
		encoded, err := marshalPlain(formatCommandPreview(text, record))
		if err != nil {
			continue
		}
		fields[i].value = encoded
		moved = true
	}
	if !moved {
		return "", false
	}
	return joinJSONObject(fields), true
}

// commandPreviewWouldShrink is spillWouldShrink for a command's text: it builds the real preview, with an id of
// the real length, and asks whether it saves enough to be worth a file.
func commandPreviewWouldShrink(text string) bool {
	if logLineCount(text) <= commandHeadLines+commandTailLines {
		return false
	}
	probe := formatCommandPreview(text, &spill.SpillRecord{
		ID: "spill_00000000000", TotalLines: logLineCount(text), TotalBytes: int64(len(text)),
	})
	return len(text)-len(probe) >= minSpillSaving
}

// logLineCount counts lines the way spill.Save does, so that the line numbers in a preview are the ones
// fetch_spill_content uses.
func logLineCount(text string) int {
	n := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		n++
	}
	return n
}

// formatCommandPreview shows how a command started, every line of the omitted part that looks like a failure
// (with its line number, which is the offset_line to read it in context), and how it ended.
func formatCommandPreview(text string, record *spill.SpillRecord) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	total := len(lines)
	if total <= commandHeadLines+commandTailLines {
		return text
	}
	clean := func(s string) string { return strings.TrimRight(s, "\r") }

	var sb strings.Builder
	for _, l := range lines[:commandHeadLines] {
		sb.WriteString(clean(l))
		sb.WriteByte('\n')
	}
	fmt.Fprintf(&sb, "\n... [Offloaded to spill store: %s | %d lines, %s total] ...\n",
		record.ID, record.TotalLines, formatByteSize(record.TotalBytes))

	// A failure line says which test or file; the lines after it say why (list_test.go:21: want [a b c],
	// got [a b b]), so they are shown with it.
	end := total - commandTailLines
	show := map[int]bool{}
	matched, kept := 0, 0
	for i := commandHeadLines; i < end; i++ {
		l := clean(lines[i])
		if !signalLine.MatchString(l) || zeroReport.MatchString(l) {
			continue
		}
		matched++
		if kept == commandSignalLines {
			continue
		}
		kept++
		for j := i; j <= i+commandSignalContext && j < end; j++ {
			show[j] = true
		}
	}
	if matched > 0 {
		fmt.Fprintf(&sb, "Lines of the omitted part that look like failures (%d", matched)
		if matched > kept {
			fmt.Fprintf(&sb, ", the first %d shown", kept)
		}
		fmt.Fprintf(&sb, "), each with the %d lines after it:\n", commandSignalContext)
		previous := -1
		for i := commandHeadLines; i < end; i++ {
			if !show[i] {
				continue
			}
			if previous >= 0 && i != previous+1 {
				sb.WriteString("       ...\n")
			}
			fmt.Fprintf(&sb, "%6d | %s\n", i+1, clipRunes(clean(lines[i]), commandSignalWidth))
			previous = i
		}
	}
	fmt.Fprintf(&sb, "To read the lines around one of them, call fetch_spill_content(spill_id=%q, offset_line=<its number>, limit_lines=40); to search, give regex_filter=\"<regular expression>\".\n\n", record.ID)

	for i, l := range lines[total-commandTailLines:] {
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(clean(l))
	}
	return sb.String()
}

type jsonField struct {
	key   string
	value json.RawMessage
}

// splitJSONObject reads one JSON object into its fields, in the order they were written. Anything else (an
// array, a scalar, text after the object, damaged JSON) is reported as false.
func splitJSONObject(s string) ([]jsonField, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	var fields []jsonField
	for dec.More() {
		tok, err := dec.Token()
		key, isString := tok.(string)
		if err != nil || !isString {
			return nil, false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, false
		}
		fields = append(fields, jsonField{key: key, value: value})
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return fields, true
}

func joinJSONObject(fields []jsonField) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := marshalPlain(f.key)
		b.Write(key)
		b.WriteByte(':')
		b.Write(f.value)
	}
	b.WriteByte('}')
	return b.String()
}

// marshalPlain encodes v as JSON without turning <, > and & into \u003c-style escapes: the preview is read by
// the model, and a stack trace full of generics or HTML is hard enough as it is.
func marshalPlain(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

var spillFailuresSeen sync.Map

// warnSpillFailure says once per distinct reason that an output could not be offloaded. The output then goes to
// the model whole, which is what the spill exists to prevent, and until now nothing said so.
func warnSpillFailure(toolName string, err error) {
	reason := err.Error()
	if _, seen := spillFailuresSeen.LoadOrStore(reason, struct{}{}); seen {
		return
	}
	log.Printf("[spill] cannot offload the output of %s, it stays in the conversation whole: %s", toolName, reason)
}
