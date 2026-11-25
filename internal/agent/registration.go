package agent

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"agentgo/internal/plugin"
)

// Registering something on a runner used to mean the caller had to remember to unregister it, and
// to unwind by hand when a later registration failed. That is how armor-break's installer ended up
// with an explicit UnregisterTurnHook inside its error path: two contributions, and the only thing
// keeping a failure from leaving half of them behind was a line someone had to write correctly.
//
// The rule is the one Cordis states and dsh enforces: a registry's register returns its disposer,
// and a plugin's contributions go into one scope that unwinds them in reverse order. The scope
// already existed (plugin.Scope); what was missing was that Runner's own registries did not go
// through one.
//
// Registration therefore has two doors. RegisterXxx returns a dispose func for one thing, which is
// what a one-line contribution needs. NewRegistrationScope gives a name and a Scope for a group, so
// a plugin that adds several things unwinds them together and does not have to write the unwind.

// RunnerScope is one named group of registrations on a runner. Disposing it removes everything
// registered through it, last first, exactly once, and reports a panicking disposer instead of
// stopping the rest.
type RunnerScope struct {
	name  string
	scope *plugin.Scope
}

// NewRegistrationScope starts a named group. The name appears in diagnostics; it is not used as a
// key, so two scopes may share one.
func (r *Runner) NewRegistrationScope(name string) *RunnerScope {
	return &RunnerScope{name: strings.TrimSpace(name), scope: plugin.NewScope(name)}
}

// Name is the label the group was created with.
func (s *RunnerScope) Name() string {
	if s == nil {
		return ""
	}
	return s.name
}

// Add registers one cleanup. It runs when the scope is disposed, or immediately if the scope is
// already disposed, so a late registration cannot leak.
func (s *RunnerScope) Add(label string, dispose func()) {
	if s == nil || s.scope == nil {
		if dispose != nil {
			dispose()
		}
		return
	}
	s.scope.Effect(label, dispose)
}

// Len reports how many cleanups are still pending.
func (s *RunnerScope) Len() int {
	if s == nil || s.scope == nil {
		return 0
	}
	return s.scope.Len()
}

// Dispose unwinds the group. It is idempotent and reports the disposers that panicked.
func (s *RunnerScope) Dispose() error {
	if s == nil || s.scope == nil {
		return nil
	}
	return s.scope.Dispose()
}

// RegisterTurnHookScoped adds a turn hook and returns the function that removes it.
//
// The dispose function is correct even if it is called twice, and even if it is called after the
// runner has been replaced by another value: it removes by name, which is the identity the chain
// uses.
func (r *Runner) RegisterTurnHookScoped(h TurnHook, scope *RunnerScope) (dispose func(), err error) {
	if err := r.RegisterTurnHook(h); err != nil {
		return nil, err
	}
	name := h.Name()
	dispose = func() { r.UnregisterTurnHook(name) }
	if scope != nil {
		scope.Add("turn_hook:"+name, dispose)
	}
	return dispose, nil
}

// RegisterModelViewHookScoped adds a model-view hook and returns the function that removes it.
func (r *Runner) RegisterModelViewHookScoped(h ModelViewHook, scope *RunnerScope) (dispose func(), err error) {
	if err := r.RegisterModelViewHook(h); err != nil {
		return nil, err
	}
	name := h.Name()
	dispose = func() { r.UnregisterModelViewHook(name) }
	if scope != nil {
		scope.Add("model_view_hook:"+name, dispose)
	}
	return dispose, nil
}

// Registration describes one thing a scope registered, for a status view or a dump. It answers
// "who added this and why is it here", which a list of names cannot.
type Registration struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Scope string `json:"scope,omitempty"`
}

// registrationsMu guards the registry of live scopes. It is package-level because a Runner may be
// rebuilt while an old scope is still being disposed, and the list has to outlive one runner.
var (
	registrationsMu sync.RWMutex
	scopeRegistry   []*RunnerScope
)

// TrackScope records a scope so Registrations can report it. A plugin host calls this for the
// scopes it hands out; the returned function stops tracking.
func TrackScope(s *RunnerScope) (untrack func()) {
	if s == nil {
		return func() {}
	}
	registrationsMu.Lock()
	scopeRegistry = append(scopeRegistry, s)
	registrationsMu.Unlock()
	return func() {
		registrationsMu.Lock()
		defer registrationsMu.Unlock()
		for i, existing := range scopeRegistry {
			if existing == s {
				scopeRegistry = append(scopeRegistry[:i], scopeRegistry[i+1:]...)
				return
			}
		}
	}
}

// Scopes lists the tracked scopes with their pending counts, for a status view. Sorted by name so a
// dump is stable.
func Scopes() []Registration {
	registrationsMu.RLock()
	cp := append([]*RunnerScope(nil), scopeRegistry...)
	registrationsMu.RUnlock()
	out := make([]Registration, 0, len(cp))
	for _, s := range cp {
		out = append(out, Registration{Kind: "scope", Name: s.Name(), Scope: s.Name()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// scopeLabel renders a scope for an error message without printing a pointer.
func scopeLabel(s *RunnerScope) string {
	if s == nil || s.name == "" {
		return "(unnamed)"
	}
	return fmt.Sprintf("%q", s.name)
}
