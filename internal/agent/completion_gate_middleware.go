package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/config"
)

// The gate cannot ask the loop to go on: the loop ends when the model's reply has no tool call. So it gives the
// reply one. The call is to a name no tool answers to, the tool node hands unknown names to unknownToolHandler,
// and that returns the notice carried in the call's own arguments as the call's result. The model then reads the
// notice as a tool result and its next call happens as usual. No tool is added to the tool list, so no request
// gets any bigger, and the whole thing is in the messages: how many times the gate has fired this turn and what
// it said are read back from them, so there is no state to lose when a run is resumed.

const (
	runtimeCheckTool    = "runtime_check"
	gateNoticeTag       = "[gate:"
	gateNoticeIntro     = "[Runtime notice, not from the user] "
	gateKeepBudgetCalls = 2 // with fewer calls left than this the wrap-up has the run, and the gate stays out
)

type completionGateMiddleware struct {
	adk.BaseChatModelAgentMiddleware
	kinds map[gateKind]bool
	max   int
}

// NewCompletionGateMiddleware returns the middleware, or nil unless AGENTGO_COMPLETION_GATE is on.
func NewCompletionGateMiddleware() adk.ChatModelAgentMiddleware {
	if !config.CompletionGate.On() {
		return nil
	}
	kinds := map[gateKind]bool{}
	for _, k := range strings.Split(config.CompletionGateKinds.Get(), ",") {
		if k = strings.TrimSpace(k); k != "" {
			kinds[gateKind(k)] = true
		}
	}
	if len(kinds) == 0 {
		return nil
	}
	return &completionGateMiddleware{kinds: kinds, max: max(0, config.CompletionGateMax.Get())}
}

func remainingIterations(ctx context.Context) int {
	left := -1
	_ = compose.ProcessState(ctx, func(_ context.Context, st *adk.State) error {
		left = st.RemainingIterations
		return nil
	})
	return left
}

func (m *completionGateMiddleware) AfterModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if state == nil || len(state.Messages) < 2 || m.max == 0 {
		return ctx, state, nil
	}
	if left := remainingIterations(ctx); left >= 0 && left < gateKeepBudgetCalls {
		return ctx, state, nil
	}
	reply := state.Messages[len(state.Messages)-1]
	before := state.Messages[:len(state.Messages)-1]
	if reply == nil || reply.Role != schema.Assistant {
		return ctx, state, nil
	}
	turn := msgsOfThisTurn(before)
	fired := firedNotices(turn)
	if len(fired) >= m.max {
		return ctx, state, nil
	}
	ev := checkCompletion(before, reply)
	if ev == nil || !m.kinds[ev.Kind] {
		return ctx, state, nil
	}
	tag := gateNoticeTag + string(ev.Kind) + ":" + evidenceKey(ev) + "]"
	for _, text := range fired {
		if strings.Contains(text, tag) {
			return ctx, state, nil // said it already about this very thing
		}
	}
	// The gate just caught an unfinished answer before the person had to. That
	// is a correction the runtime discovered on its own, so it is worth
	// recording even though nobody complained.
	observeGate(SessionIDFromContext(ctx), string(ev.Kind), evidenceKey(ev))
	args, _ := json.Marshal(map[string]string{"notice": gateNotice(ev, tag)})
	cp := *reply
	cp.ToolCalls = []schema.ToolCall{{
		ID:       fmt.Sprintf("gate_%d", len(fired)+1),
		Function: schema.FunctionCall{Name: runtimeCheckTool, Arguments: string(args)},
	}}
	state.Messages[len(state.Messages)-1] = &cp
	return ctx, state, nil
}

// firedNotices are the results of the gate's earlier calls in this turn.
func firedNotices(turn []*schema.Message) []string {
	ids := map[string]bool{}
	var out []string
	for _, m := range turn {
		if m == nil {
			continue
		}
		for _, c := range m.ToolCalls {
			if c.Function.Name == runtimeCheckTool {
				ids[c.ID] = true
			}
		}
		if m.Role == schema.Tool && ids[m.ToolCallID] {
			out = append(out, m.Content)
		}
	}
	return out
}

func evidenceKey(ev *gateEvidence) string {
	if ev.CallID != "" {
		return ev.CallID
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(ev.Detail))
	return fmt.Sprintf("%08x", h.Sum32())
}

func gateNotice(ev *gateEvidence, tag string) string {
	var body string
	switch ev.Kind {
	case gateFailingTest:
		body = "You are about to end this turn, but the last build or test command you ran in it failed (" + ev.Detail + "), and nothing you changed afterwards has been checked again. " +
			"If that failure is yours to fix, fix it and run the check again. If it is expected, or outside what you were asked to do, say so plainly in your final reply."
	case gateUnverifiedChanges:
		body = "You are about to end this turn after changing files, but no successful build, test, or lint verification ran after the last change. Run the narrowest relevant verification now (prefer code_verify), fix any real failure, and verify again."
	case gateUnreviewedChanges:
		body = "You are about to end this turn after changing and verifying files, but you have not reviewed the final change set. Inspect it with code_file_changes or git_diff before replying, and correct any unrelated or unintended changes you find."
	case gateUnsupportedBlock:
		body = "Your reply says a rate limit or quota is stopping you (\"" + ev.Detail + "\"), but no tool result in this turn reported one. The tools are working. " +
			"Carry on with the task. If something else really is blocking you, say exactly what it is."
	default:
		body = "Your reply says part of the work is not done (\"" + ev.Detail + "\"). If you can do it with the tools you have, do it now; otherwise say exactly what is missing."
	}
	return gateNoticeIntro + body + " " + tag
}

// runtimeCheckReply is what unknownToolHandler returns for a call the gate made. A model that calls the name on its
// own gets the ordinary unknown-tool answer.
func runtimeCheckReply(input string) (string, bool) {
	var a struct {
		Notice string `json:"notice"`
	}
	if json.Unmarshal([]byte(input), &a) != nil || !strings.HasPrefix(a.Notice, gateNoticeIntro) || !strings.Contains(a.Notice, gateNoticeTag) {
		return "", false
	}
	return a.Notice, true
}
