package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// After a turn finishes, more than one mechanism may decide it is not finished and run the
// model once more: an answer cut off mid-sentence, a refusal that armor-break turns into a
// continuation, a turn that promised an action and never took it, and a mid-turn steer the
// person sent while the model was working. All four have the same shape — look at the
// result, maybe run one more turn, merge what came back — and all four were private methods
// called in a fixed order inside maybeContinue.
//
// TurnHook is that shape as an interface, so a continuation can be contributed rather than
// compiled into the loop. Armor-break is the first one that is a policy rather than a
// repair, and it should not have to live beside the truncated-answer repair.
//
// The chain belongs to a Runner, not to the package. A hook holds the runner it continues,
// so a process-wide chain would hand one runner's hooks to another; tests build several
// runners and that would quietly make them share behaviour.

// TurnHook may continue a finished turn.
type TurnHook interface {
	// Name identifies the hook in status views and audit. It must be stable.
	Name() string
	// Order places the hook in the chain; lower runs first. Built-in repairs use 1000 and
	// below, so a contributed policy can run after them without competing for a number.
	Order() int
	// AfterTurn returns the result to carry on with. It must return res unchanged when it
	// decides not to act, and must not mutate res in place: a hook that fails leaves the
	// turn exactly as it was.
	AfterTurn(ctx context.Context, in TurnInput) (*RunResult, error)
}

// TurnInput is everything a hook may look at. It deliberately does not expose the Runner: a
// hook that could call any method would make it impossible to state what a contributed hook
// is allowed to do.
type TurnInput struct {
	// Cfg is the model configuration of the turn.
	Cfg LLMSettings
	// SessionID is the conversation the turn belongs to.
	SessionID string
	// Res is what the turn produced. A hook must not continue past a pending decision.
	Res *RunResult
	// Emit shows text to the person as it arrives. It may be nil.
	Emit func(string)
	// Continue runs one more turn on the same session. This is the only way a hook reaches
	// the model, so the recursion guard and the merge rules stay in one place.
	Continue func(ctx context.Context, prompt string) (*RunResult, error)
}

// turnHookChain is one runner's ordered hooks.
type turnHookChain struct {
	mu    sync.RWMutex
	hooks []TurnHook
}

// RegisterTurnHook adds a hook to this runner's chain. Registering the same name twice is an
// error: the chain is a sequence, and two hooks with one name would make the order
// ambiguous.
func (r *Runner) RegisterTurnHook(h TurnHook) error {
	if r == nil {
		return fmt.Errorf("agent: nil runner")
	}
	if h == nil {
		return fmt.Errorf("agent: nil turn hook")
	}
	name := strings.TrimSpace(h.Name())
	if name == "" {
		return fmt.Errorf("agent: turn hook name is required")
	}
	r.turnHooks.mu.Lock()
	defer r.turnHooks.mu.Unlock()
	for _, existing := range r.turnHooks.hooks {
		if existing.Name() == name {
			return fmt.Errorf("agent: turn hook %q is already registered", name)
		}
	}
	r.turnHooks.hooks = append(r.turnHooks.hooks, h)
	// Lowest order first; equal orders keep registration order, so a chain assembled in two
	// steps still runs predictably.
	sort.SliceStable(r.turnHooks.hooks, func(i, j int) bool {
		return r.turnHooks.hooks[i].Order() < r.turnHooks.hooks[j].Order()
	})
	return nil
}

// UnregisterTurnHook removes a hook by name. It returns whether anything was removed.
func (r *Runner) UnregisterTurnHook(name string) bool {
	if r == nil {
		return false
	}
	r.turnHooks.mu.Lock()
	defer r.turnHooks.mu.Unlock()
	for i, h := range r.turnHooks.hooks {
		if h.Name() == name {
			r.turnHooks.hooks = append(r.turnHooks.hooks[:i], r.turnHooks.hooks[i+1:]...)
			return true
		}
	}
	return false
}

// TurnHooks lists this runner's chain in the order it runs, for a status view.
func (r *Runner) TurnHooks() []string {
	if r == nil {
		return nil
	}
	r.turnHooks.mu.RLock()
	defer r.turnHooks.mu.RUnlock()
	out := make([]string, 0, len(r.turnHooks.hooks))
	for _, h := range r.turnHooks.hooks {
		out = append(out, h.Name())
	}
	return out
}

// applyTurnHooks runs this runner's contributed chain.
//
// A hook that errors stops the chain and the error is returned: a continuation is either
// safe to run or it is not, and carrying on after one failed would merge results the person
// cannot reason about.
func (r *Runner) applyTurnHooks(ctx context.Context, in TurnInput) (*RunResult, error) {
	if r == nil {
		return in.Res, nil
	}
	r.ensureBuiltinTurnHooks()
	r.turnHooks.mu.RLock()
	chain := append([]TurnHook(nil), r.turnHooks.hooks...)
	r.turnHooks.mu.RUnlock()
	res := in.Res
	for _, h := range chain {
		if res == nil || res.PendingApproval != nil {
			// A decision is pending: nothing may continue past it. The chain is skipped rather
			// than each hook checking the same condition.
			return res, nil
		}
		next, err := h.AfterTurn(ctx, TurnInput{
			Cfg: in.Cfg, SessionID: in.SessionID, Res: res, Emit: in.Emit, Continue: in.Continue,
		})
		if err != nil {
			return next, fmt.Errorf("agent: turn hook %s: %w", h.Name(), err)
		}
		if next != nil {
			res = next
		}
	}
	return res, nil
}

// ensureBuiltinTurnHooks installs the hooks that ship with the runtime if they are not there
// yet.
//
// NewRunner calls this, so a normal runner has its chain from construction. This is called
// again on the first turn because a Runner built as a struct literal — every test does
// that — would otherwise run with an empty chain and silently lose armor-break. Losing it is
// silent: the turn just ends, and nothing says a hook was expected. Making the chain lazy
// costs one lock check per turn and removes a whole class of "works in production, does
// nothing in this rig" bugs.
func (r *Runner) ensureBuiltinTurnHooks() {
	if r == nil {
		return
	}
	r.turnHookOnce.Do(func() {
		r.registerBuiltinTurnHooks()
	})
}
