package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"agentgo/internal/agent"
	"agentgo/internal/sessions"
)

// Summarizing the conversation is a model call of its own, up to twenty seconds long, and what it replaces is gone
// from the model's view. It is meant for a conversation that has grown, so the count it works from has to be the
// conversation's. The tools are sent on every call and are not part of the context budget the thresholds are
// written against (a canvas's budget is the conversation's, see ContextBudgetReport.ConversationTokens); a count
// that added them put the default canvas's threshold of 24 000 tokens below what the tool list alone weighs, and
// the summary was tried again and again from the third call of every run (live runs of a coding task: 2 to 12
// attempts per run, each either discarded for saving nothing or cut off at its time limit).

// aWorkingConversation reads like a run partway through a coding task: a system prompt, the task, and rounds of a
// tool call and a file's worth of result, until the messages alone are counted at `tokens`.
func aWorkingConversation(policy agent.CanvasPolicy, tokens int) []*schema.Message {
	msgs := []*schema.Message{
		schema.SystemMessage(strings.Repeat("You are a coding agent working in the user's workspace. ", 120)),
		schema.UserMessage("Several tests in this library fail. Find out why and fix the code, not the tests."),
	}
	for i := 0; ; i++ {
		if n, _ := agent.SummaryCount(policy, msgs, nil); n >= tokens {
			return msgs
		}
		id := fmt.Sprintf("call_%d", i)
		msgs = append(msgs,
			schema.AssistantMessage("", []schema.ToolCall{{ID: id, Function: schema.FunctionCall{Name: "code_view", Arguments: fmt.Sprintf(`{"path":"pkg/file%d.go"}`, i)}}}),
			schema.ToolMessage(strings.Repeat(fmt.Sprintf("func f%d(x int) int { return x + %d }\n", i, i), 90), id))
	}
}

func TestTheToolListIsNotWhatTriggersTheSummary(t *testing.T) {
	rt := bootWithFirstPartyPlugins(t)
	for _, c := range []agent.ExecutionCanvas{agent.CanvasBalanced, agent.CanvasDeep} {
		sm := agent.SessionMode{Profile: agent.ModeAssistant, Canvas: c}
		policy := agent.CanvasPolicyFor(c)
		infos := agent.FirstTurnToolInfos(rt.toolReg, sm)

		// A third of the threshold: a run that has read a few files. Nothing to summarize yet.
		_, trigger := agent.SummaryCount(policy, nil, nil)
		msgs := aWorkingConversation(policy, trigger/3)
		bare, _ := agent.SummaryCount(policy, msgs, nil)
		with, _ := agent.SummaryCount(policy, msgs, infos)
		t.Logf("%s: %d tools; conversation counted %d, counted with the tools %d, summary triggers above %d", c, len(infos), bare, with, trigger)
		if with > trigger {
			t.Errorf("%s: a conversation counted at %d (a third of the %d trigger) is summarized once the %d tools are added to the count (%d)",
				c, bare, trigger, len(infos), with)
		}
		if with != bare {
			t.Errorf("%s: the tools change the count (%d without, %d with); the threshold is written against the conversation", c, bare, with)
		}
	}
}

// What the tool list is counted at has to include the parameters. A ToolInfo marshals its parameters as {} (the
// field has no exported members), and the count was made by marshaling the ToolInfo: 11 000 tokens for a list the
// provider counted at 20 000 (a 22 700-token first request for a 200-token task). Both the context report and the
// window check read this number.
func TestTheToolListIsCountedWithItsParameters(t *testing.T) {
	rt := bootWithFirstPartyPlugins(t)
	infos := agent.FirstTurnToolInfos(rt.toolReg, agent.SessionMode{Profile: agent.ModeAssistant, Canvas: agent.CanvasBalanced})
	report := agent.InspectContextBudget(context.Background(), "s", &sessions.ProjectedRuntimeView{}, 1, infos)
	counted := 0
	for _, s := range report.Segments {
		if s.Source == "tool_schemas" {
			counted = s.TokenCount
		}
	}
	wire := 0 // bytes of what the provider is sent for these tools: name, description, parameters as JSON schema
	for _, info := range infos {
		w := map[string]any{"name": info.Name, "description": info.Desc}
		if info.ParamsOneOf != nil {
			if js, err := info.ParamsOneOf.ToJSONSchema(); err == nil && js != nil {
				w["parameters"] = js
			}
		}
		b, err := json.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		wire += len(b)
	}
	t.Logf("%d tools: %d bytes on the wire, counted at %d tokens", len(infos), wire, counted)
	// The estimate takes three bytes for a token, and the provider's tokenizer measured about four on this list;
	// a count under a third of the wire bytes has left the parameters out.
	if counted*3 < wire*9/10 {
		t.Errorf("the tool list is counted at %d tokens, under a third of its %d bytes: the parameters are not counted", counted, wire)
	}
}

// The other half: a conversation that has really grown is still summarized.
func TestALongConversationIsStillSummarized(t *testing.T) {
	rt := bootWithFirstPartyPlugins(t)
	for _, c := range []agent.ExecutionCanvas{agent.CanvasBalanced, agent.CanvasDeep} {
		sm := agent.SessionMode{Profile: agent.ModeAssistant, Canvas: c}
		policy := agent.CanvasPolicyFor(c)
		infos := agent.FirstTurnToolInfos(rt.toolReg, sm)
		_, trigger := agent.SummaryCount(policy, nil, nil)
		msgs := aWorkingConversation(policy, trigger+2000)
		if with, _ := agent.SummaryCount(policy, msgs, infos); with <= trigger {
			t.Errorf("%s: a conversation counted at %d is not summarized (trigger %d)", c, with, trigger)
		}
	}
}
