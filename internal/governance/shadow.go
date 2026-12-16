package governance

import (
	"context"
	"fmt"
)

// Shadow mode: run a relaxation policy without applying it.
//
// The problem this solves: turning down approval prompts is a change whose cost
// shows up later — a wrong edit, a command that ran when it should not have. The
// choice is between being slow (keep asking) and being sorry (stop asking and
// hope). Grok Bot's auto-review resolves that with three states rather than two:
// `off`, `shadow` (decide, but do not act on the decision) and `enforce`.
//
// Here shadow does the same for the turn net (turn_net.go): every call still goes
// through the normal approval gate exactly as it would with the mode unchanged,
// and the shadow layer additionally records what the relaxed decision WOULD have
// been, on the audit row. After some real work the person can look at those rows
// and see "of 40 prompts, 37 would have been skipped and 3 were the kind you want
// to keep" before switching anything on.
//
// What shadow is not:
//   - It never changes an outcome. A call that would be refused is still refused,
//     and one that would be approved still waits for the click.
//   - It is not a control mode. Strict/balanced/open say what the policy is;
//     shadow only observes what a different policy would have said. Keeping them
//     separate is why a shadow record cannot be mistaken for an enforcement
//     decision in the audit trail.

// ShadowMode is the observation setting, orthogonal to ControlMode.
type ShadowMode string

const (
	// ShadowOff records nothing extra.
	ShadowOff ShadowMode = "off"
	// ShadowTurnNet records, for every held call, whether the turn net would have
	// skipped the prompt.
	ShadowTurnNet ShadowMode = "shadow_turn_net"
)

// shadowKey is the context key for the per-run shadow setting.
type shadowKey struct{}

// WithShadow attaches the shadow setting to a run.
func WithShadow(ctx context.Context, mode ShadowMode) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, shadowKey{}, mode)
}

// ShadowFrom returns the run's shadow setting (ShadowOff when unset).
func ShadowFrom(ctx context.Context) ShadowMode {
	if ctx == nil {
		return ShadowOff
	}
	m, _ := ctx.Value(shadowKey{}).(ShadowMode)
	if m == "" {
		return ShadowOff
	}
	return m
}

// ShadowVerdict is what the shadow layer observed for one call.
type ShadowVerdict struct {
	// WouldSkip is true when the relaxed policy would not have asked.
	WouldSkip bool
	// Tool is the call it applies to.
	Tool string
	// Reason says why the relaxed policy would have skipped (or not).
	Reason string
}

// ObserveShadow reports what the turn-net relaxation would have decided for this
// call, without changing anything. It returns ok=false when shadow is off, so a
// caller can skip the work entirely.
//
// The verdict is computed from the same helpers enforcement uses, so the record
// cannot drift from the rule it claims to describe.
func (p Policy) ObserveShadow(ctx context.Context, toolName string) (ShadowVerdict, bool) {
	if ShadowFrom(ctx) != ShadowTurnNet {
		return ShadowVerdict{}, false
	}
	covered := p.editCoveredByTurnNet(ctx, toolName)
	if covered {
		return ShadowVerdict{
			WouldSkip: true,
			Tool:      toolName,
			Reason:    "a plain workspace edit, and this turn has a checkpoint that can undo it",
		}, true
	}
	return ShadowVerdict{
		WouldSkip: false,
		Tool:      toolName,
		Reason:    shadowWhyNot(ctx, toolName),
	}, true
}

// shadowWhyNot explains, in the same terms the audit uses, why the relaxed
// policy would still have asked.
func shadowWhyNot(ctx context.Context, toolName string) string {
	switch {
	case contains(alwaysApproveTools, toolName):
		return "host execution: a rollback cannot undo a command's side effects"
	case contains(toolMutationTools, toolName):
		return "tool mutation: changes what the agent can do later, which no file rollback covers"
	case !workspaceEditTool(toolName):
		return "not a plain workspace edit, so the turn net does not apply"
	case !TurnNetCovered(ctx):
		return "a plain edit, but this turn has no checkpoint to undo it"
	default:
		return "the relaxed policy would still ask"
	}
}

// shadowSnapshot renders a verdict as audit fields.
func (v ShadowVerdict) shadowSnapshot() map[string]string {
	out := map[string]string{
		"shadow_mode":       string(ShadowTurnNet),
		"shadow_tool":       v.Tool,
		"shadow_would_skip": fmt.Sprintf("%t", v.WouldSkip),
	}
	if v.Reason != "" {
		out["shadow_reason"] = v.Reason
	}
	return out
}
