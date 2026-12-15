package governance

import (
	"context"
	"testing"
)

// With a checkpoint filed for the turn, a plain workspace edit does not need its
// own prompt: the review panel shows it and RollbackToTurn can undo it.
func TestWorkspaceEditSkipsThePromptWhenTheTurnCanBeRolledBack(t *testing.T) {
	// Declares itself file-changing the way the codetools plugin's edit/write do.
	t.Cleanup(RegisterToolTraits("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))

	covered := WithTurnNet(context.Background(), true)
	for _, mode := range []string{"balanced", "open"} {
		p := BuildPolicy(mode, t.TempDir())
		if p.RequiresApprovalFor(covered, "code_edit", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
			t.Errorf("%s: a covered turn should not ask before each edit", mode)
		}
	}
}

// No checkpoint means no net: the prompt comes back, so turning checkpoints off
// never silently makes the agent write without asking.
func TestWorkspaceEditStillAsksWithoutACheckpoint(t *testing.T) {
	t.Cleanup(RegisterToolTraits("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))

	p := BuildPolicy("balanced", t.TempDir())
	bare := context.Background()
	if !p.RequiresApprovalFor(bare, "code_edit", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
		t.Fatal("without a checkpoint the edit must still be approved")
	}
	// An explicit "no checkpoint for this turn" is the same as none at all.
	if !p.RequiresApprovalFor(WithTurnNet(bare, false), "code_edit", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
		t.Fatal("a turn that reported no checkpoint must still ask")
	}
}

// Strict asked for every edit; the net does not override that.
func TestStrictAsksForEveryEditEvenWhenCovered(t *testing.T) {
	t.Cleanup(RegisterToolTraits("code_edit", ToolTraits{Source: "codetools", Mutating: true, Risk: RiskMedium}))

	p := BuildPolicy("strict", t.TempDir())
	if !p.RequiresApprovalFor(WithTurnNet(context.Background(), true), "code_edit", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
		t.Fatal("strict must keep asking for each edit")
	}
}

// A rollback cannot undo a command, an elevation or a network call, so those
// keep asking even in a covered turn.
func TestTheNetNeverCoversHostExecution(t *testing.T) {
	covered := WithTurnNet(context.Background(), true)
	for _, mode := range []string{"balanced", "open"} {
		p := BuildPolicy(mode, t.TempDir())
		for _, name := range []string{"execute_bash", "shell_start", "execute_code", ElevatedTool, "run_batch_script"} {
			if !p.RequiresApprovalFor(covered, name, ToolControlDecision{Allowed: true, Risk: RiskCritical}) {
				t.Errorf("%s/%s: the turn checkpoint must not wave host execution through", mode, name)
			}
		}
	}
}

// A tool that both edits files and reaches further (declares HIGH itself) is not
// a plain edit and keeps its prompt.
func TestTheNetDoesNotCoverAHighRiskDeclaredTool(t *testing.T) {
	t.Cleanup(RegisterToolTraits("risky_writer", ToolTraits{Source: "plugin", Mutating: true, Risk: RiskHigh}))

	p := BuildPolicy("balanced", t.TempDir())
	covered := WithTurnNet(context.Background(), true)
	if !p.RequiresApprovalFor(covered, "risky_writer", ToolControlDecision{Allowed: true, Risk: RiskHigh}) {
		t.Fatal("a HIGH-risk declared tool keeps its prompt")
	}
}

// A plugin can declare a tool Mutating for a write that a workspace rollback
// cannot undo (settings files live in the app's own data folder), so the
// declaration alone does not put a tool under the net.
func TestTheNetOnlyCoversTheCodeToolLayer(t *testing.T) {
	t.Cleanup(RegisterToolTraits("notify_preferences", ToolTraits{Source: "builtin", Mutating: true, Risk: RiskMedium}))

	p := BuildPolicy("balanced", t.TempDir())
	covered := WithTurnNet(context.Background(), true)
	if !p.RequiresApprovalFor(covered, "notify_preferences", ToolControlDecision{Allowed: true, Risk: RiskMedium}) {
		t.Fatal("a non-workspace write must keep its prompt")
	}
}

// Creating a tool changes what the agent can do later, which no file rollback
// covers.
func TestTheNetDoesNotCoverToolMutation(t *testing.T) {
	p := BuildPolicy("balanced", t.TempDir())
	covered := WithTurnNet(context.Background(), true)
	for _, name := range []string{"create_tool", "define_workflow_node", "execute_dynamic_tool"} {
		if !p.RequiresApprovalFor(covered, name, ToolControlDecision{Allowed: true, Risk: RiskHigh}) {
			t.Errorf("%s: tool mutation must keep asking", name)
		}
	}
}
