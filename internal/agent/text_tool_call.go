package agent

import (
	"encoding/json"
	"regexp"
	"strings"
)

// A model that has been calling tools properly sometimes writes the next call out as text instead:
//
//	Let me look at the test files:
//
//	[Tool call: code_view]
//	{"file_path":"…\\arraylist_test.go","offset":190,"limit":30}
//
// The reply has no tool call in it, so the loop takes it for the final answer and the run ends there, with
// nothing wrong reported and the work half done. It was seen once in 123 live runs, on the fifth reply of a
// run that had been calling tools correctly; the person would have read a pasted call where the result of
// the fix should have been.
//
// The text is the model's own, so the runtime does not run it. It tells the model once that nothing ran and
// asks for a real call, the way it already does when a run ends on a promise (see promise_nudge.go).

// textToolCallMarker finds the "[Tool call: name]" header such a reply puts above its arguments.
var textToolCallMarker = regexp.MustCompile(`(?i)\[\s*tool[ _-]?call\s*:\s*([A-Za-z0-9_.:/-]{1,80})\s*\]`)

// endsWithTextToolCall reports whether content ends on a tool call that was written as text, and which tool it
// names. Only the end counts: a call quoted in the middle of an explanation, or shown inside a code block, is
// followed by more words or by a closing fence, so what comes after the last header is not a bare JSON object.
func endsWithTextToolCall(content string) (name string, ok bool) {
	locs := textToolCallMarker.FindAllStringSubmatchIndex(content, -1)
	if len(locs) == 0 {
		return "", false
	}
	last := locs[len(locs)-1]
	args := strings.TrimSpace(content[last[1]:])
	if !strings.HasPrefix(args, "{") || !json.Valid([]byte(args)) {
		return "", false
	}
	return content[last[2]:last[3]], true
}

func textToolCallNudgePrompt(name string) string {
	return "[系统续接] 你上一条把对 " + name + " 的工具调用写成了普通文字（“[Tool call: " + name + "]”加参数），" +
		"文字不会被执行，这一步没有发生。请通过正常的工具调用方式真正调用该工具，不要把调用写在回复正文里；" +
		"如果其实已经不需要这次调用，用一句话说明原因即可。"
}
