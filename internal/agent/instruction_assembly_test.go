package agent

import (
	"context"
	"slices"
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

// The snapshot per mode: the standing text plus exactly the fragments whose
// condition holds for that mode. A mode cannot gain or lose a sentence without
// this expectation changing, and the fragments are derived from the same
// toolAccess decision the tool list is built from.
func TestInstructionSnapshotPerMode(t *testing.T) {
	const model = "deepseek-v4"
	names := []string{
		tools.CodeModeTool, tools.SubmitPlanTool, "read_workspace_file", "execute_bash",
		"external_agent", "session_message",
	}
	for _, profile := range allProfiles {
		for _, canvas := range allCanvases {
			sm := SessionMode{Profile: profile, Canvas: canvas}
			a := sm.toolAccess(true)
			var direct, dynamic []einotool.BaseTool
			for _, n := range names {
				switch a.visibilityOf(n) {
				case toolDirect:
					direct = append(direct, stubTool{n})
				case toolSearchable:
					dynamic = append(dynamic, stubTool{n})
				}
			}
			in := instructionInput{ctx: context.Background(), model: model, toolList: direct, dynamicTools: dynamic, withSessionHistory: true}

			var want []string
			if strings.TrimSpace(toolSearchInstructionHint(model)) != "" {
				want = append(want, "tool_search")
			}
			if a.visibilityOf(tools.CodeModeTool) == toolDirect {
				want = append(want, "code_mode")
			}
			if a.visibilityOf("external_agent") == toolSearchable || a.visibilityOf("session_message") == toolSearchable {
				want = append(want, "deferred_capabilities")
			}
			want = append(want, "session_history")
			if got := activeInstructionFragments(in); !slices.Equal(got, want) {
				t.Errorf("%s/%s fragments = %v, want %v", profile, canvas, got, want)
			}

			text := chatAgentInstruction(in.ctx, model, direct, dynamic, true)
			if !strings.HasPrefix(text, baseInstruction(model)) {
				t.Errorf("%s/%s: the standing instruction must stay first:\n%s", profile, canvas, text)
			}
			if strings.Contains(text, "  ") {
				t.Errorf("%s/%s: a switched-off fragment left a double space:\n%s", profile, canvas, text)
			}
			withoutHistory := chatAgentInstruction(in.ctx, model, direct, dynamic, false)
			if strings.Contains(withoutHistory, "read_session_history") {
				t.Errorf("%s/%s: session history leaked without a session store:\n%s", profile, canvas, withoutHistory)
			}
		}
	}
}
