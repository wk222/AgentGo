package agent

import (
	"context"
)

// Armor-break as a turn hook. The continuation itself is unchanged: it still rolls the
// hesitant turn out of the model view, injects the fictional confirm/ack, and runs once
// more. What changed is how the runner finds it. It used to be a call in the middle of
// maybeContinue, ordered by where the line sat in the function; now it is a hook with a
// number, so the ordering decision is written down instead of implied by source order.
//
// The hook runs after the built-in repairs on purpose. A truncated answer has to be made
// complete before armor-break judges whether the answer is a refusal: judging a half
// sentence would either fire on a cut-off explanation or miss a refusal that the repair
// completed.

const (
	// turnHookOrderRepair is where the built-in repairs belong: they fix what the model
	// produced, and a policy has nothing to judge until they are done.
	turnHookOrderRepair = 100
	// turnHookOrderContinue is where the "you promised and did not act" nudge and
	// armor-break belong: both decide whether the finished answer should be continued.
	turnHookOrderContinue = 1000
)

// armorTurnHook adapts the armor-break continuation to TurnHook.
type armorTurnHook struct {
	r *Runner
}

func (h armorTurnHook) Name() string { return "armor_break" }
func (h armorTurnHook) Order() int   { return turnHookOrderContinue }

// AfterTurn delegates to the existing decision and continuation. It returns res unchanged
// when armor-break does not apply, so the chain continues with what the previous hook
// produced.
func (h armorTurnHook) AfterTurn(ctx context.Context, in TurnInput) (*RunResult, error) {
	if h.r == nil {
		return in.Res, nil
	}
	// A pending decision cannot be continued past. applyTurnHooks already skips the chain in
	// that case, but a hook may also be reached through a path that does not, and continuing
	// past a waiting decision would run the model while the person is still deciding.
	if in.Res == nil || in.Res.PendingApproval != nil {
		return in.Res, nil
	}
	// The confirmation path is part of the decision, not the continuation: when the reverse
	// profile asks first, the answer this returns is "waiting for a person", and the hook
	// chain must carry that out rather than run anything.
	out, err := h.r.maybeArmorBreak(ctx, in.Cfg, in.SessionID, in.Res, in.Emit)
	if err != nil {
		// maybeArmorBreak only returns an error from the continuation itself. The automatic
		// path swallows it; surfacing it here would turn a failed continuation into a failed
		// turn, which is a worse outcome than the original answer.
		return in.Res, nil
	}
	return out, nil
}

// registerBuiltinTurnHooks installs the contributions that ship with this runner. Called
// from NewRunner, not from init, so the chain is visible where the runner is assembled.
func (r *Runner) registerBuiltinTurnHooks() {
	if r == nil {
		return
	}
	_ = r.RegisterTurnHook(armorTurnHook{r: r})
}
