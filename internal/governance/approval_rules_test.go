package governance

import (
	"context"
	"testing"
)

// The decision order is the contract: the first rule that fires decides, and its
// tag is what the approval request carries. These cases pin both, including the
// two places where the order is easy to get wrong — the session waiver outranks a
// block but never covers elevation, and the turn net only covers a plain edit.
func TestApprovalRulesDecideInOrder(t *testing.T) {
	t.Cleanup(RegisterToolTraits("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))
	bare := context.Background()
	covered := WithTurnNet(bare, true)

	balanced := BuildPolicy("balanced", t.TempDir())
	open := BuildPolicy("open", t.TempDir())
	balancedDelegationOpen := balanced.WithSurfaces(map[string]string{string(SurfaceDelegation): string(ControlOpen)})
	balancedDelegationStrict := balanced.WithSurfaces(map[string]string{string(SurfaceDelegation): string(ControlStrict)})
	waived := balanced
	waived.SessionAutoApprove = true
	blocked := balanced
	blocked.BlockedTools = map[string]bool{"read_workspace_file": true}
	waivedBlocked := waived
	waivedBlocked.BlockedTools = map[string]bool{"execute_bash": true}

	cases := []struct {
		name string
		p    Policy
		ctx  context.Context
		tool string
		pipe ToolControlDecision
		want bool
		tag  string
	}{
		{"open reader", open, bare, "read_workspace_file", ToolControlDecision{Allowed: true}, false, ApprovalRuleBelowThreshold},
		{"always approve", balanced, bare, "execute_bash", ToolControlDecision{Allowed: true}, true, ApprovalRuleAlwaysApprove},
		{"session waiver", waived, bare, "execute_bash", ToolControlDecision{Allowed: true}, false, ApprovalRuleSessionWaiver},
		{"waiver never elevates", waived, bare, ElevatedTool, ToolControlDecision{Allowed: true}, true, ApprovalRuleAlwaysApprove},
		{"waiver outranks a block", waivedBlocked, bare, "execute_bash", ToolControlDecision{Allowed: true}, false, ApprovalRuleSessionWaiver},
		{"block", blocked, bare, "read_workspace_file", ToolControlDecision{Allowed: true}, true, ApprovalRuleBlocked},
		{"mutation without a net", balanced, bare, "code_edit", ToolControlDecision{Allowed: true, Risk: RiskMedium}, true, ApprovalRuleMutation},
		{"mutation covered by the net", balanced, covered, "code_edit", ToolControlDecision{Allowed: true, Risk: RiskMedium}, false, ApprovalRuleBelowThreshold},
		{"pipeline asks", balanced, bare, "read_workspace_file", ToolControlDecision{Allowed: true, RequiresApproval: true}, true, ApprovalRulePipeline},
		{"pipeline covered by the net", balanced, covered, "code_edit", ToolControlDecision{Allowed: true, RequiresApproval: true, Risk: RiskMedium}, false, ApprovalRuleBelowThreshold},
		{"static risk", balanced, bare, "external_agent", ToolControlDecision{Allowed: true}, true, ApprovalRuleRisk},
		{"child run is free in balanced", balanced, bare, "invoke_subagent", ToolControlDecision{Allowed: true}, false, ApprovalRuleBelowThreshold},
		{"child run is free in open", open, bare, "invoke_subagent", ToolControlDecision{Allowed: true}, false, ApprovalRuleBelowThreshold},
		{"another vendor's agent still asks in open", open, bare, "external_agent", ToolControlDecision{Allowed: true}, true, ApprovalRuleRisk},
		{"another vendor's agent still asks in balanced", balanced, bare, "external_agent", ToolControlDecision{Allowed: true}, true, ApprovalRuleRisk},
		{"child run asks when only delegation is strict", balancedDelegationStrict, bare, "invoke_subagent", ToolControlDecision{Allowed: true}, true, ApprovalRuleRisk},
		{"child run is free when only delegation is open", balancedDelegationOpen, bare, "invoke_subagent", ToolControlDecision{Allowed: true}, false, ApprovalRuleBelowThreshold},
		{"a task graph is free in balanced like a child run", balanced, bare, "run_task_graph", ToolControlDecision{Allowed: true}, false, ApprovalRuleBelowThreshold},
		{"a task graph asks when delegation is strict", balancedDelegationStrict, bare, "run_task_graph", ToolControlDecision{Allowed: true}, true, ApprovalRuleRisk},
		{"asking a member is free in balanced", balanced, bare, "ask_member", ToolControlDecision{Allowed: true}, false, ApprovalRuleBelowThreshold},
		{"asking a member asks when delegation is strict", balancedDelegationStrict, bare, "ask_member", ToolControlDecision{Allowed: true}, true, ApprovalRuleRisk},
		{"leaving a message is free", balanced, bare, "send_member_message", ToolControlDecision{Allowed: true}, false, ApprovalRuleBelowThreshold},
		{"reading a task graph is free", balanced, bare, "get_task_graph", ToolControlDecision{Allowed: true}, false, ApprovalRuleBelowThreshold},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, tag := c.p.ApprovalReasonFor(c.ctx, c.tool, c.pipe)
			if got != c.want || tag != c.tag {
				t.Fatalf("ApprovalReasonFor(%s) = (%v, %q), want (%v, %q)", c.tool, got, tag, c.want, c.tag)
			}
			if c.p.RequiresApprovalFor(c.ctx, c.tool, c.pipe) != got {
				t.Fatal("RequiresApprovalFor must be the same decision")
			}
		})
	}
}
