package agent

import (
	"context"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"

	"agentgo/internal/tools"
)

// The ordered list is the contract: standing instruction, tool-search reminder,
// code mode, deferred capabilities, session history. A condition that is off
// contributes nothing and leaves no double space.
func TestChatAgentInstructionAssembly(t *testing.T) {
	ctx := context.Background()
	dynamic := []einotool.BaseTool{stubTool{"external_agent"}}
	direct := []einotool.BaseTool{stubTool{tools.CodeModeTool}}
	got := chatAgentInstruction(ctx, "deepseek-v4", direct, dynamic, true)

	ordered := []string{
		"Respond in the user’s language.",
		"tool_search",
		"execute_code",
		"external_agent",
		"read_session_history",
	}
	at := -1
	for _, want := range ordered {
		i := strings.Index(got, want)
		if i < 0 {
			t.Fatalf("instruction lacks %q:\n%s", want, got)
		}
		if i <= at {
			t.Errorf("%q is out of order (previous index %d):\n%s", want, at, got)
		}
		at = i
	}
	if strings.Contains(got, "  ") {
		t.Errorf("conditional fragments left a double space:\n%s", got)
	}

	plain := chatAgentInstruction(ctx, "gpt-6-luna", nil, nil, false)
	if strings.Contains(plain, "read_session_history") || strings.Contains(plain, "execute_code") ||
		strings.Contains(plain, "external_agent") || strings.Contains(plain, "tool_search") {
		t.Errorf("switched-off fragments leaked into the instruction:\n%s", plain)
	}
	if !strings.HasPrefix(plain, baseInstruction("gpt-6-luna")) {
		t.Error("the standing instruction must stay first and unchanged")
	}
}

func TestJoinInstructionBlocksOmitsEmptyBlocks(t *testing.T) {
	if got := joinInstructionBlocks(" a ", "", "  ", "b"); got != "a b" {
		t.Fatalf("join = %q, want %q", got, "a b")
	}
}
