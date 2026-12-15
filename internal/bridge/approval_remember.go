package bridge

import (
	"context"
	"fmt"
	"strings"

	"agentgo/internal/governance"
)

// ApproveAndRemember approves a pending tool approval and remembers the
// decision for the rest of this conversation, so the same kind of call is not
// asked about again. scope is "call" (this exact call) or "tool" (every call of
// the tool); tools that are too broad to allow wholesale refuse "tool".
func (s *AppService) ApproveAndRemember(approvalID, scope, note string) map[string]any {
	fail := func(msg string) map[string]any { return map[string]any{"success": false, "error": msg} }

	pattern := strings.EqualFold(strings.TrimSpace(scope), "pattern")
	var sc governance.RememberScope
	if !pattern {
		var err error
		if sc, err = governance.ParseRememberScope(scope); err != nil {
			return fail(err.Error())
		}
	}
	q := s.rt.Approvals()
	if q == nil {
		return fail("approval queue unavailable")
	}
	ctx := context.Background()
	req, err := q.GetRequest(ctx, approvalID)
	if err != nil || req == nil {
		return fail(fmt.Sprintf("approval %q not found", approvalID))
	}
	meta := req.Metadata
	toolName, _ := meta["tool_name"].(string)
	args, _ := meta["arguments"].(string)
	sessionID, _ := meta["session_id"].(string)
	if strings.TrimSpace(toolName) == "" {
		return fail("this approval is not a tool call, so there is nothing to remember")
	}
	if pattern {
		// A saved rule when the command may be covered by one; otherwise this call is approved once and nothing is saved.
		workspace, _ := meta["workspace"].(string)
		rule, err := s.rt.grants().AddPatternRule(toolName, workspace, args)
		out := s.resolveApproval(ctx, approvalID, true, note, "desktop_user", "")
		if out != nil {
			if err != nil {
				out["remembered"] = ""
				out["remember_note"] = "这条命令不适合记成规则，已只批准本次"
			} else {
				out["remembered"] = "pattern"
				out["pattern"] = rule.Prefix
			}
		}
		return out
	}
	if err := s.rt.grants().RememberApproval(sessionID, toolName, args, sc); err != nil {
		return fail(err.Error())
	}
	out := s.resolveApproval(ctx, approvalID, true, note, "desktop_user", "")
	if out != nil {
		out["remembered"] = string(sc)
	}
	return out
}

// ListPatternRules lists the saved "allow this kind of command" rules of the current workspace.
func (s *AppService) ListPatternRules() []governance.PatternRule {
	return s.rt.grants().ListPatternRules(s.rt.WorkspaceRoot())
}

// RemovePatternRule deletes one saved rule of the current workspace.
func (s *AppService) RemovePatternRule(tool, prefix string) map[string]any {
	if !s.rt.grants().RemovePatternRule(tool, s.rt.WorkspaceRoot(), prefix) {
		return map[string]any{"success": false, "error": "rule not found"}
	}
	return map[string]any{"success": true}
}

// ForgetRememberedApprovals drops every remembered approval of a session.
func (s *AppService) ForgetRememberedApprovals(sessionID string) map[string]any {
	s.rt.grants().ForgetRemembered(sessionID)
	return map[string]any{"success": true}
}

// ListRememberedTools lists the tools a session allows without asking.
func (s *AppService) ListRememberedTools(sessionID string) []string {
	return s.rt.grants().RememberedTools(sessionID)
}
