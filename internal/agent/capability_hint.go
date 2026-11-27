package agent

import (
	"context"
	"strings"

	einotool "github.com/cloudwego/eino/components/tool"
)

// A tool kept behind tool_search is only found when the model decides to search.
// For "look at my other conversation" or "let Claude Code do this" the model's prior
// is "I cannot", and it answers that without searching (measured: qwen3.7-max, both
// requests, no tool_search call at all). These capabilities are named in the
// system instruction instead, only when the tool is really offered in this mode.
//
// The packs a plugin holds back to keep the first request small (Office files, browser
// control, document search) are named by the word to search, not by their tool names: the
// reminder already lists the names, and a model that is handed a name whose schema it has
// not fetched calls it blind (DeepSeek's relays answer a bare name list that way).
//
// A capability is named when any one of its tools is offered, so a mode that can only read
// (the plan canvas) still hears about the readers.
var deferredCapabilities = []struct {
	tools []string
	what  string
}{
	{[]string{"session_message"}, "session_message (read, or send a message to, another conversation of this user)"},
	{[]string{"conversation_create"}, "conversation_create (open a new conversation, optionally as one of the experts that list_experts names)"},
	{[]string{"external_agent"}, "external_agent (hand a task to an installed coding agent such as Claude Code, Codex or Gemini CLI)"},
	{[]string{"create_docx", "create_xlsx", "create_pptx", "read_xlsx", "inspect_pptx", "analyze_xlsx"},
		`Word, Excel and PowerPoint files, native, no Office install (tool_search "docx", "xlsx" or "pptx")`},
	{[]string{"browser_open", "browser_snapshot", "browser_inspect"},
		`a real web page you can open, read, click and fill (tool_search "browser")`},
	{[]string{"search_documents", "index_documents", "learn_document"},
		`searching, citing or learning from long documents (tool_search "document")`},
}

// deferredCapabilityHint is the sentence appended to the system instruction, or ""
// when none of the capabilities is available.
func deferredCapabilityHint(ctx context.Context, dynamic []einotool.BaseTool) string {
	have := make(map[string]bool, len(dynamic))
	for _, t := range dynamic {
		if info, err := t.Info(ctx); err == nil && info != nil {
			have[info.Name] = true
		}
	}
	var parts []string
	for _, c := range deferredCapabilities {
		for _, name := range c.tools {
			if have[name] {
				parts = append(parts, c.what)
				break
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " These exist but sit behind tool_search; search for them instead of saying you cannot: " + strings.Join(parts, "; ") + "."
}
