package agent

import (
	"context"
	"encoding/json"
	"strings"

	"agentgo/internal/governance"
)

// auditModelViewRecorder writes one governance audit row per applied model-view change.
//
// The row exists because a plugin can make the model believe a turn happened. That is a real
// capability — armor-break needs exactly it — and the answer to a powerful capability is not a
// ban but a record: what was injected, verbatim, by whom, and on which conversation. Reading
// the row later is how a person tells "the model was oriented" from "the model was fed a
// completion that never occurred".
type auditModelViewRecorder struct {
	queue *governance.ApprovalQueue
}

// NewAuditModelViewRecorder adapts the approval queue's audit log. A nil queue yields a nil
// recorder, so a runtime without governance stays silent instead of panicking.
func NewAuditModelViewRecorder(q *governance.ApprovalQueue) ModelViewAuditor {
	if q == nil {
		return nil
	}
	return &auditModelViewRecorder{queue: q}
}

// RecordModelViewChange writes the row. A failure to write is dropped: the model call is
// already in flight, and failing it because the audit could not be written would turn a
// logging problem into a broken turn. The absence of a row is itself visible in the audit.
func (a *auditModelViewRecorder) RecordModelViewChange(ctx context.Context, plugin, sessionID, why, dropped string, injected []SyntheticMessage) {
	if a == nil || a.queue == nil {
		return
	}
	payload := map[string]any{
		"plugin":      plugin,
		"why":         why,
		"dropped":     dropped,
		"injected":    injected,
		"injected_n":  len(injected),
		"view_source": "synthetic: the model saw these messages, the durable transcript did not",
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	sid := strings.TrimPrefix(sessionID, "agentic:")
	_ = a.queue.RecordAudit(ctx, governance.AuditEntry{
		Channel: "governance", SessionID: sid, Action: "model_view_injected",
		RiskLevel: "MEDIUM",
		Arguments: string(b),
		// Name the plugin in the tool column so an audit filter can find one plugin's rows
		// without parsing JSON.
		ToolName: "plugin:" + plugin,
		Result:   "applied",
		Explanation: "插件改写了模型视图（只影响模型看到的内容，持久会话记录不变）。" +
			"injected 里是逐字原文；请与 tool_invoke 记录对照，不要把注入内容当作已执行证据。",
	})
}
