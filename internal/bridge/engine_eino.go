package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/engine"
	"agentgo/internal/governance"
)

// EinoEngine adapts Runtime's native chat operation to engine.AgentEngine.
// The outer Runtime turn boundary owns transcript persistence and completion.
type EinoEngine struct {
	svc chatBackend
}

const EinoEngineID = "eino"

func NewEinoEngine(svc chatBackend) *EinoEngine { return &EinoEngine{svc: svc} }

func (e *EinoEngine) ID() string { return EinoEngineID }

func (e *EinoEngine) Run(ctx context.Context, req engine.RunRequest, em engine.Emitter) (engine.RunResult, error) {
	// Surface tool calls (id/args/output) and reasoning as engine events, not only text deltas.
	ctx = bindEngineObservers(ctx, em)
	res := e.svc.sendMessageCore(ctx, req.SessionID, req.Input, req.Images, em.Token)
	return sendResultToEngine(res, em), nil
}

func bindEngineObservers(ctx context.Context, em engine.Emitter) context.Context {
	ctx = agent.WithToolObserver(ctx, toolEvents{em})
	ctx = agent.WithReasoningObserver(ctx, reasoningEvents{em})
	ctx = agent.WithRetryObserver(ctx, retryEvents{em})
	return agent.WithTextEmitter(ctx, em.Token)
}

// retryEvents adapts the agent's per-run RetryObserver to notice events.
type retryEvents struct{ em engine.Emitter }

func (r retryEvents) ModelRetrying(attempt, of int, wait time.Duration, reason string) {
	engine.EmitNotice(r.em, "model_retry", retryNoticeText(attempt, of, wait, reason), map[string]any{
		"attempt": attempt, "max_attempts": of, "wait_seconds": int(wait.Round(time.Second) / time.Second), "reason": reason,
	})
}

func retryNoticeText(attempt, of int, wait time.Duration, reason string) string {
	what := "model service error"
	if reason == "rate_limited" {
		what = "model rate-limited"
	}
	if wait <= 0 {
		return fmt.Sprintf("%s; retrying (%d of %d)", what, attempt, of)
	}
	return fmt.Sprintf("%s; retrying in %ds (%d of %d)", what, int(wait.Round(time.Second)/time.Second), attempt, of)
}

// reasoningEvents adapts the agent's per-run ReasoningObserver to engine events.
type reasoningEvents struct{ em engine.Emitter }

func (r reasoningEvents) ReasoningDelta(delta string) { r.em.Reasoning(delta) }

// toolEvents adapts the agent's per-run ToolObserver to engine events.
type toolEvents struct{ em engine.Emitter }

// The summary extension is found by a type assertion at run time, so a slip in the method's signature would not fail
// to build: it would quietly turn the summaries off. These lines make it fail to build instead.
var (
	_ agent.ToolObserver        = toolEvents{}
	_ agent.SummaryToolObserver = toolEvents{}
)

func (t toolEvents) ToolStarted(id, name, args string) { t.em.ToolCall(id, name, args) }
func (t toolEvents) ToolFinished(id, name, output string, isErr bool) {
	t.em.ToolResult(id, name, output, isErr)
}

// ToolFinishedWithSummary is ToolFinished for a call that left a one-line summary (agent.SummaryToolObserver).
func (t toolEvents) ToolFinishedWithSummary(id, name, output, summary string, isErr bool) {
	engine.EmitToolResult(t.em, id, name, output, summary, isErr)
}

// sendResultToEngine converts the legacy result into the unified shape and
// emits approval requests for any pending approval/question messages.
func sendResultToEngine(res SendMessageResult, em engine.Emitter) engine.RunResult {
	out := engine.RunResult{Error: res.Error, Degraded: res.Degraded}
	for _, m := range res.Messages {
		t := m.Type
		if t == "" {
			t = "text"
		}
		out.Messages = append(out.Messages, engine.Message{
			Role: m.Role, Type: t, Content: m.Content,
			ApprovalID: m.ApprovalID, ToolName: m.ToolName,
			Arguments: m.Arguments, Status: m.Status,
			Patch: m.Patch, Component: m.Component, DataJSON: m.DataJSON, InteractID: m.InteractID,
		})
		if (t == "approval" || t == "question") && m.Status == "pending" {
			out.Pending = true
			em.ApprovalRequest(m.ApprovalID, m.ToolName, m.Arguments, m.Content)
		}
	}
	return out
}

func sendResultFromEngine(res engine.RunResult) SendMessageResult {
	out := SendMessageResult{Error: res.Error, Degraded: res.Degraded}
	for _, m := range res.Messages {
		out.Messages = append(out.Messages, ChatMessageDTO{
			Role: m.Role, Type: m.Type, Content: m.Content, ApprovalID: m.ApprovalID,
			ToolName: m.ToolName, Arguments: m.Arguments, Status: m.Status,
			Patch: filePatchOf(m.Patch), Component: m.Component, DataJSON: m.DataJSON, InteractID: m.InteractID,
		})
	}
	return out
}

// filePatchOf reads the file patch an engine message carries. A patch that
// travelled as JSON (after a round trip through another transport) is accepted
// too, so a message never loses it on the way back.
func filePatchOf(v any) *governance.FilePatchIntent {
	switch p := v.(type) {
	case nil:
		return nil
	case *governance.FilePatchIntent:
		return p
	case governance.FilePatchIntent:
		return &p
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out governance.FilePatchIntent
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return &out
}
