package bridge

import (
	"agentgo/internal/core"
	"context"

	"agentgo/internal/agent"
	"agentgo/internal/capability"
)

func matrixTraceContext(ctx context.Context, sessionID string) context.Context {
	if !eventsOn() {
		return ctx
	}
	return agent.WithTraceEmitter(ctx, agent.TraceEmitterFromWails(func(p map[string]any) {
		p["session_id"] = sessionID
		p["matrix"] = true
		emitEvent("agent:trace", p)
	}))
}

func (h *matrixHost) matrixRegisterPause(res *agent.RunResult, ev capability.Event, prompt string) {
	if res == nil || res.PendingApproval == nil {
		return
	}
	p := res.PendingApproval
	approvalID := p.ApprovalID
	if approvalID == "" {
		approvalID = p.InterruptID
	}
	interruptID := p.InterruptID
	if interruptID == "" {
		interruptID = approvalID
	}
	h.dep().Pending().Set(core.PendingRun{
		SessionID:   agent.MatrixCoordinatorSession,
		UserText:    prompt,
		ToolName:    p.ToolName,
		Arguments:   p.Arguments,
		ApprovalID:  approvalID,
		InterruptID: interruptID,
		ResumeKind:  "matrix",
		MatrixEvent: ev.Type + ":" + ev.Source,
	})
	h.dep().RouteAttention(AttentionEvent{
		Source:     "approval",
		Category:   "approval_policy",
		Title:      "后台矩阵等待确认：" + p.ToolName,
		Body:       prompt,
		SessionID:  ev.SessionID,
		Priority:   "high",
		ApprovalID: approvalID,
		ToolName:   p.ToolName,
		Arguments:  p.Arguments,
	})
	if !eventsOn() {
		return
	}
	payload := map[string]any{
		"approval_id":  approvalID,
		"interrupt_id": interruptID,
		"tool_name":    p.ToolName,
		"arguments":    p.Arguments,
		"event_type":   ev.Type,
		"source":       ev.Source,
		"session_id":   ev.SessionID,
	}
	emitEvent("approval:pending", payload)
	emitEvent("matrix:paused", payload)
}
