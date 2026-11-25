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

// registerBuiltinTurnHooks installs the contributions that ship with this runtime.
//
// It goes through the same installer the plugin uses (contributeArmorBreak), so a built-in
// armor-break and a plugin-loaded one are indistinguishable once installed. One installer is what
// prevents a half-installed state: a turn hook that continues past a refusal whose model-view hook
// was never registered.
//
// It always installs, and the hooks decide per turn whether they apply. That is deliberate: the
// profile can change while the runtime is up (SetSessionMode, SetSessionModeForSession), and a
// hook installed only when the starting profile allowed it would stay absent after the person
// switched to reverse — armor-break would silently never fire, with nothing to say why. Installing
// the hooks and checking the profile on each turn costs one comparison and cannot go stale.
//
// "Optional" is therefore about the per-turn check, not about installation: a profile that does not
// enable armor-break runs no armor-break code path beyond that check.
//
// It is lazy (see ensureBuiltinTurnHooks) so a Runner built as a struct literal still gets it.
func (r *Runner) registerBuiltinTurnHooks() {
	if r == nil {
		return
	}
	// One scope for the built-in install, so both hooks share a lifetime and a name that shows up in
	// a dump. ensureBuiltinTurnHooks runs this once, so the scope is created once.
	scope := r.NewRegistrationScope("builtin:armor-break")
	if err := contributeArmorBreak(r, scope); err != nil {
		// A failed install leaves nothing: contributeArmorBreak unwinds the scope itself, and this
		// second Dispose is a no-op because the scope is idempotent. Keeping it makes the failure
		// path read the same whether or not the other function already cleaned up.
		_ = scope.Dispose()
		return
	}
	TrackScope(scope)
}

// contributeArmorBreak registers armor-break's hooks on r inside the given scope, so a failure part
// way through leaves nothing behind and a later disposal removes both.
//
// It replaces an earlier version that unregistered the turn hook by hand when the model-view
// registration failed. The scope does that job now, which is the point of having one: an unwind that
// someone has to remember to write correctly is an unwind that will eventually be written wrong.
func contributeArmorBreak(r *Runner, scope *RunnerScope) error {
	if r == nil {
		return nil
	}
	if _, err := r.RegisterTurnHookScoped(armorTurnHook{r: r}, scope); err != nil {
		return err
	}
	if _, err := r.RegisterModelViewHookScoped(&armorViewHook{}, scope); err != nil {
		// The turn hook is already in the scope; unwinding here keeps a failed install from
		// leaving a hook that continues past a refusal nothing replaces.
		_ = scope.Dispose()
		return err
	}
	return nil
}

// Unwinding goes through the registration scope (see registration.go), which removes both hooks in
// reverse order. There is deliberately no separate "unsubscribe everything" helper: two ways to
// remove the same hooks is how one of them ends up being wrong.
