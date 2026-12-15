package agent

import (
	"context"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/config"
	"agentgo/internal/sessions"
)

// A run that uses up its model calls ends with a notice, and with nothing else if the model spent its last call on
// another tool call. In the live runs of the app-creation task that was one run in two: the work was done by the
// twentieth call, the twenty-first would have been the report, and the person got "step limit reached" and had to
// ask what had happened.
//
// So the last call a run is allowed is spent on the report. The model is told, in that call, that no tool will run
// after it and what to say; the run then ends on its own words, with the usual notice appended so that the person
// knows how to go on. A model that still asks for tools while saying something has the calls dropped, because they
// would run after it had already summed up. A model that says nothing and only asks for tools is left to run into
// the limit exactly as before.

// wrapUpInstruction is what the model reads on its last call. It is not from the user and says so: a model that
// took it for the user's own words would answer it.
const wrapUpInstruction = "[Runtime notice, not from the user] This is your last reply in this turn: the step budget is used up, so no tool will run after this message. " +
	"Do not call any tool. In plain words tell the user what is finished, what is not finished yet and why, and what to say to continue from here; the work done so far is kept. " +
	"Reply in the language the user has been writing in."

type iterationWrapUpMiddleware struct {
	adk.BaseChatModelAgentMiddleware
}

// NewIterationWrapUpMiddleware returns the middleware, or nil when AGENTGO_ITERATION_WRAPUP=0.
func NewIterationWrapUpMiddleware() adk.ChatModelAgentMiddleware {
	if !config.IterationWrapUp.On() {
		return nil
	}
	return &iterationWrapUpMiddleware{}
}

// onLastModelCall reports whether the model call about to be made is the last one the run may make. The framework
// takes a call off the budget before it makes it, so on the last one nothing is left.
func onLastModelCall(ctx context.Context) bool {
	left := -1
	err := compose.ProcessState(ctx, func(_ context.Context, st *adk.State) error {
		left = st.RemainingIterations
		return nil
	})
	return err == nil && left == 0
}

// partwayThroughWork reports whether the conversation ends in a tool's result, which is what a run that has been
// working looks like. The host can add its own messages after the last result (the run's context note, system
// reminders about tools). They do not count: the first live check of this middleware found a last call whose final
// message was the context note, and a test that looked only at the final message never asked that call to wrap up.
func partwayThroughWork(msgs []*schema.Message) bool {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m == nil || m.Role == schema.System || sessions.IsContextMessage(m) {
			continue
		}
		return m.Role == schema.Tool
	}
	return false
}

func (m *iterationWrapUpMiddleware) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if state == nil || len(state.Messages) == 0 || !onLastModelCall(ctx) {
		return ctx, state, nil
	}
	// Only a run that is partway through its work has something to wrap up. A run whose first and only call
	// this is has just been asked a question and should answer it.
	if !partwayThroughWork(state.Messages) {
		return ctx, state, nil
	}
	state.Messages = append(state.Messages, schema.UserMessage(wrapUpInstruction))
	markWrappedUp(ctx)
	return ctx, state, nil
}

func (m *iterationWrapUpMiddleware) AfterModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if state == nil || len(state.Messages) < 2 {
		return ctx, state, nil
	}
	reply := state.Messages[len(state.Messages)-1]
	asked := state.Messages[len(state.Messages)-2]
	if reply == nil || asked == nil || asked.Role != schema.User || asked.Content != wrapUpInstruction {
		return ctx, state, nil // not the call that was asked to wrap up
	}
	if reply.Role != schema.Assistant || len(reply.ToolCalls) == 0 || strings.TrimSpace(reply.Content) == "" {
		return ctx, state, nil
	}
	// It said something and still asked for tools. What it said is the report; the calls would run after it.
	for _, c := range reply.ToolCalls {
		barrierRegistry.take(barrierKey(ctx, c.ID))
	}
	cp := *reply
	cp.ToolCalls = nil
	state.Messages[len(state.Messages)-1] = &cp
	return ctx, state, nil
}
