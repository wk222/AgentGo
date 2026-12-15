package governance

import (
	"context"
)

// Turn safety net: the answer to "may this file edit skip the per-call prompt".
//
// An edit inside the workspace can be undone: internal/bridge files the whole
// workspace under every user turn before it starts (workspace.CheckpointStore)
// and writes every AI change into a review the person accepts or rejects. When
// that net is up, asking again before each individual edit buys little and
// costs a lot: a refactor across eight files is eight prompts for a decision the
// person already made by typing the request.
//
// So the control preset decides the baseline, and a turn that actually has a
// checkpoint may skip the per-call prompt for plain workspace edits. The net is
// checked, not assumed: with AGENTGO_CHECKPOINTS off, or for a run that began
// before the checkpoint was filed, the prompt stays. Everything that a rollback
// cannot undo — command execution, elevation, network egress, writes outside the
// workspace, tool creation — keeps asking regardless (see RequiresApprovalFor).
type turnNetKey struct{}

// codeEditToolSource is the source the code-tool plugin (and whatever else
// presents its edit/write tools) declares for a tool that only writes workspace
// files or reads the workspace. It matches agentgo/internal/codetools.
const codeEditToolSource = "codetools"

// WithTurnNet marks the run as covered by a workspace checkpoint taken for this
// turn. bridge.runEngineTurn calls it once the checkpoint id is known.
func WithTurnNet(ctx context.Context, covered bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, turnNetKey{}, covered)
}

// TurnNetCovered reports whether the current turn can roll its file edits back.
func TurnNetCovered(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(turnNetKey{}).(bool)
	return v
}

// workspaceEditTool reports a tool that only changes files inside the workspace,
// which is exactly what a turn checkpoint can put back. Tools that can do more
// (run commands, install packages, publish a node with Python in it) are not
// included even when they also touch files.
//
// A declared-mutating tool is only covered when it comes from the code-tool
// layer: a plugin can declare Mutating for a write that a workspace rollback
// cannot undo (notify_preferences writes the app's own settings, not workspace
// files), so the declaration alone is not enough.
func workspaceEditTool(name string) bool {
	return workspaceEditToolIn(defaultTraits, name)
}

func (p Policy) workspaceEditTool(name string) bool {
	return workspaceEditToolIn(p.registry(), name)
}

func workspaceEditToolIn(reg *TraitRegistry, name string) bool {
	if contains(workspaceMutationTools, name) {
		return true
	}
	t, ok := reg.Of(name)
	return ok && t.Mutating && t.Source == codeEditToolSource
}

// editCoveredByTurnNet reports whether the per-call approval for this tool can be
// skipped because the turn can undo the edit. Only plain workspace edits qualify
// and only while the net is up.
func (p Policy) editCoveredByTurnNet(ctx context.Context, toolName string) bool {
	if !p.workspaceEditTool(toolName) {
		return false
	}
	// A tool that declared a risk of its own above MEDIUM is not a plain edit
	// (for example something that also reaches the network); keep asking.
	if lvl := p.declaredRisk(toolName); lvl == RiskHigh || lvl == RiskCritical {
		return false
	}
	if contains(toolMutationTools, toolName) || contains(hostExecutionTools, toolName) {
		return false
	}
	if !TurnNetCovered(ctx) {
		return false
	}
	// The file-edit surface decides this, not the global mode: a person who set
	// fileEdit to strict wants every edit confirmed even where commands are open.
	if p.Control.ModeFor(SurfaceFileEdit) == ControlStrict {
		return false // strict asked for every edit; honour it
	}
	return true
}
