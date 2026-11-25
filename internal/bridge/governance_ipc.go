package bridge

import (
	"context"
	"strings"

	"agentgo/internal/governance"
)

// GetGovernancePolicy returns control preset and pipeline stages for the settings UI.
func (s *AppService) GetGovernancePolicy() map[string]any {
	if s.rt == nil {
		return map[string]any{"success": false, "error": "runtime unavailable"}
	}
	gov := s.rt.GovernanceConfig()
	mode := strings.TrimSpace(gov.ControlMode)
	if mode == "" {
		mode = "balanced"
	}
	return map[string]any{
		"success":      true,
		"control_mode": mode,
		"policy":       s.rt.GovernancePolicySnapshot(),
		"attestation":  s.rt.PolicyAttestation(),
		"modes":        []string{"strict", "balanced", "open"},
		// Per-surface overrides, plus the closed list of surfaces with the tools
		// each one covers, so the settings page does not have to hard-code either.
		"surfaces":         gov.Surfaces,
		"surface_names":    governance.AllSurfaces,
		"surface_examples": governance.SurfaceExamples(),
	}
}

// SetGovernanceSurfaces replaces the per-surface overrides (empty clears them).
func (s *AppService) SetGovernanceSurfaces(surfaces map[string]string) map[string]any {
	if s.rt == nil {
		return map[string]any{"success": false, "error": "runtime unavailable"}
	}
	if err := s.rt.SetGovernanceSurfaces(surfaces); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	gov := s.rt.GovernanceConfig()
	return map[string]any{
		"success":      true,
		"surfaces":     gov.Surfaces,
		"control_mode": gov.ControlMode,
		"attestation":  s.rt.PolicyAttestation(),
	}
}

// SetGovernanceControlMode persists strict / balanced / open and hot-reloads runner policy.
func (s *AppService) SetGovernanceControlMode(mode string) map[string]any {
	if s.rt == nil {
		return map[string]any{"success": false, "error": "runtime unavailable"}
	}
	mode = strings.TrimSpace(strings.ToLower(mode))
	switch mode {
	case "strict", "balanced", "open":
	default:
		return map[string]any{"success": false, "error": "mode must be strict, balanced, or open"}
	}
	if err := s.rt.SetGovernanceControlMode(mode); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{
		"success":      true,
		"control_mode": mode,
		"policy":       s.rt.GovernancePolicySnapshot(),
	}
}

// QueryGovernanceAudit retrieves the governance audit log for a specific session.
func (s *AppService) QueryGovernanceAudit(sessionID string) ([]map[string]any, error) {
	if s.rt == nil || s.rt.Approvals() == nil {
		return nil, nil
	}
	entries, err := s.rt.Approvals().QueryAudit(context.Background(), sessionID)
	if err != nil {
		return nil, err
	}
	return auditMaps(entries), nil
}

// ListGovernanceAudit returns the newest governance audit entries of every session (newest first) for the security
// center. sinceUnix > 0 keeps only entries at or after that time (unix seconds); limit <= 0 means the default page
// and is capped (see governance.QueryAuditRecent). "truncated" says older matching entries were left out.
func (s *AppService) ListGovernanceAudit(limit int, sinceUnix int64) map[string]any {
	if s.rt == nil || s.rt.Approvals() == nil {
		return map[string]any{"success": true, "entries": []map[string]any{}, "truncated": false}
	}
	entries, truncated, err := s.rt.Approvals().QueryAuditRecent(context.Background(), sinceUnix, limit)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "entries": auditMaps(entries), "truncated": truncated}
}

// approvalFrictionResult renders a friction report as it crosses the IPC boundary.
func approvalFrictionResult(rep governance.FrictionReport) map[string]any {
	return map[string]any{
		"success":             true,
		"report":              rep,
		"text":                rep.Text(),
		"prompts":             rep.Prompts,
		"sessions":            rep.Sessions,
		"prompts_per_session": rep.PromptsPerSession(),
		"answered":            rep.AnsweredPrompts,
		"waited_ms":           rep.WaitedMS,
		"median_wait_ms":      rep.AnswerMedianWaitMS(),
	}
}

// GetApprovalFriction measures how often this runtime asked for approval and how long
// it waited, so a policy change can be judged by a number instead of a feeling.
// sinceUnix > 0 limits the window; 0 measures the whole log. Nothing here changes a
// policy: it reports.
func (s *AppService) GetApprovalFriction(sinceUnix int64) map[string]any {
	if s.rt == nil || s.rt.Approvals() == nil {
		return map[string]any{"success": false, "error": "governance is not available"}
	}
	rep, err := s.rt.Approvals().ApprovalFriction(context.Background(),
		governance.FrictionWindow{Since: sinceUnix})
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return approvalFrictionResult(rep)
}

// auditMaps is the shape audit entries have on the IPC boundary. It is never nil, so the UI always gets a list.
func auditMaps(entries []governance.AuditEntry) []map[string]any {
	out := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		out = append(out, map[string]any{
			"id":              e.ID,
			"timestamp":       e.Timestamp,
			"channel":         e.Channel,
			"session_id":      e.SessionID,
			"action":          e.Action,
			"tool_name":       e.ToolName,
			"arguments":       e.Arguments,
			"result":          e.Result,
			"risk_level":      e.RiskLevel,
			"policy_snapshot": e.PolicySnapshot,
			"user_id":         e.UserID,
			"explanation":     e.Explanation,
		})
	}
	return out
}
