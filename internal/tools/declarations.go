package tools

import (
	"context"

	"agentgo/internal/governance"
)

// Declarations is one owner's tool declarations: whether a tool is always visible
// or held behind tool_search, whether it changes files, and how risky it is.
// Declare writes and withdraws all of them together, so a tool is either fully
// described or not at all — a half-declared tool is one the approval gate and the
// visibility rules disagree about.
//
// A Registry owns one. The process-wide defaultDeclarations is what a Registry
// built by NewRegistry shares, so a single-Runtime process behaves as it always
// did; a Runtime that assembles its own plugins passes its own set instead.
type Declarations struct {
	// Traits is the governance half: the policy decides from this set, so it must
	// be the same one the visibility rules read.
	Traits *governance.TraitRegistry

	static   *staticSet
	deferred *deferredSet
}

func NewDeclarations() *Declarations {
	return newDeclarations(governance.NewTraitRegistry())
}

func newDeclarations(traits *governance.TraitRegistry) *Declarations {
	return &Declarations{
		Traits:   traits,
		static:   newStaticSet(),
		deferred: newDeferredSet(),
	}
}

// defaultDeclarations shares governance's process-wide trait set, so the
// package-level RegisterToolTraits / ToolTraitsOf and this bundle's Declare are
// two doors into one room, not two rooms.
var defaultDeclarations = newDeclarations(governance.DefaultTraitRegistry())

// DefaultDeclarations is the process-wide set, for callers with no Registry handle.
func DefaultDeclarations() *Declarations { return defaultDeclarations }

// Declare publishes spec and returns a func that withdraws everything it
// published. Call it before the tool is added to the registry so the capability
// bus grant created by the contribution already sees the declared risk.
func (d *Declarations) Declare(s Spec) (dispose func()) {
	var disposers []func()
	disposers = append(disposers, d.Traits.Register(s.Name, governance.ToolTraits{
		Source: s.Source, Mutating: s.Mutating, Risk: s.Risk, DefinitionID: s.DefinitionID,
	}))
	switch {
	case s.Static || (s.Deferred && eagerSource(s.Source)):
		disposers = append(disposers, d.static.register(s.Name, s.Mutating))
	case s.Deferred:
		disposers = append(disposers, d.deferred.register(s.Name))
	}
	return func() {
		for i := len(disposers) - 1; i >= 0; i-- {
			disposers[i]()
		}
	}
}

// IsStatic reports whether name is always visible to the model: a built-in static
// tool, or one a plugin declared static in this set.
func (d *Declarations) IsStatic(name string) bool {
	return staticToolNames[name] || d.static.has(name)
}

// IsDeferred reports whether name is held behind tool_search by this set.
func (d *Declarations) IsDeferred(name string) bool { return d.deferred.has(name) }

// PluginStatic is a copy of name -> mutating for the plugin-declared static tools.
func (d *Declarations) PluginStatic() map[string]bool { return d.static.all() }

// declarationsKey scopes the declaration set to one run, the way the workspace
// root is scoped: the mode and visibility rules are pure functions of a
// SessionMode, so the set they read travels with the call rather than with them.
type declarationsKey struct{}

// WithDeclarations binds the set this run's tools were declared in.
func WithDeclarations(ctx context.Context, d *Declarations) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if d == nil {
		return ctx
	}
	return context.WithValue(ctx, declarationsKey{}, d)
}

// DeclarationsFromContext is the run's declaration set, or the process-wide one.
func DeclarationsFromContext(ctx context.Context) *Declarations {
	if ctx != nil {
		if d, ok := ctx.Value(declarationsKey{}).(*Declarations); ok && d != nil {
			return d
		}
	}
	return defaultDeclarations
}
