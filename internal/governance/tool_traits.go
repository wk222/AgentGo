package governance

import "sync"

// ToolTraits is what a tool declares about itself, so the policy does not have
// to know tool names. Plugins register traits for the tools they contribute
// and withdraw them when unloaded; the policy consults them at decision time,
// so a tool added later is covered without editing any name list here.
type ToolTraits struct {
	Source       string    // contributing plugin or subsystem, for audit
	Mutating     bool      // changes files in the workspace
	Risk         RiskLevel // baseline risk the tool declares; "" = no declaration (LOW)
	DefinitionID string    // nonempty definitions cannot reuse another revision's approval
}

// TraitRegistry is one owner's tool declarations. A Runtime that assembles its
// own plugins owns one, so unloading a plugin withdraws that Runtime's
// declarations and nobody else's. The package-level RegisterToolTraits /
// ToolTraitsOf are the single-owner compatibility wrappers over defaultTraits.
type TraitRegistry struct {
	mu     sync.RWMutex
	traits map[string]ToolTraits
	gen    map[string]int64
	seq    int64
}

func NewTraitRegistry() *TraitRegistry {
	return &TraitRegistry{traits: map[string]ToolTraits{}, gen: map[string]int64{}}
}

// Register declares traits for name. The returned func withdraws them, unless a
// later registration of the same name has replaced them.
func (r *TraitRegistry) Register(name string, t ToolTraits) (dispose func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	seq := r.seq
	r.traits[name] = t
	r.gen[name] = seq
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.gen[name] == seq {
			delete(r.traits, name)
			delete(r.gen, name)
		}
	}
}

// Of returns the declared traits of a tool, if any.
func (r *TraitRegistry) Of(name string) (ToolTraits, bool) {
	if r == nil {
		return ToolTraits{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.traits[name]
	return t, ok
}

// All is a copy of every declaration, for callers that enumerate the set.
func (r *TraitRegistry) All() map[string]ToolTraits {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]ToolTraits, len(r.traits))
	for n, t := range r.traits {
		out[n] = t
	}
	return out
}

// defaultTraits is the process-wide declaration set. It stays for the callers
// that have no Runtime handle yet (tools.Declare's readers, the capability bus);
// a Policy with Traits == nil reads it too.
var defaultTraits = NewTraitRegistry()

func RegisterToolTraits(name string, t ToolTraits) (dispose func()) {
	return defaultTraits.Register(name, t)
}

func ToolTraitsOf(name string) (ToolTraits, bool) {
	return defaultTraits.Of(name)
}

// DefaultTraitRegistry is the process-wide set, for an owner that bundles it with
// its other declarations (tools.Declarations) so both halves stay one set.
func DefaultTraitRegistry() *TraitRegistry { return defaultTraits }

// registry is the declaration set this policy decides from.
func (p Policy) registry() *TraitRegistry {
	if p.Traits != nil {
		return p.Traits
	}
	return defaultTraits
}

func (p Policy) traitsOf(name string) (ToolTraits, bool) { return p.registry().Of(name) }

// declaredMutating reports a tool that declared itself file-changing.
func (p Policy) declaredMutating(name string) bool {
	t, ok := p.traitsOf(name)
	return ok && t.Mutating
}

// declaredRisk is the risk a tool declared for itself, or "".
func (p Policy) declaredRisk(name string) RiskLevel {
	t, ok := p.traitsOf(name)
	if !ok {
		return ""
	}
	return t.Risk
}

// StaticRisk is the baseline risk of a tool, independent of the control mode and
// of per-call analysis. It is the ONE answer to "how risky is this tool" that
// the policy table, the plugin declarations and the capability bus all agree on:
// the highest of
//
//   - the built-in table (defaultRiskTable),
//   - the risk the tool declared through RegisterToolTraits,
//   - CRITICAL for the always-approve host-execution tools,
//   - MEDIUM for any file-changing tool (built-in workspace mutation or declared).
//
// Unknown tools are LOW.
func StaticRisk(name string) RiskLevel {
	return staticRiskIn(defaultTraits, name)
}

// StaticRiskIn is StaticRisk read from a specific declaration set, for callers
// that hold the set but not a policy (the tool snapshot, the capability bus).
func StaticRiskIn(reg *TraitRegistry, name string) RiskLevel { return staticRiskIn(reg, name) }

// StaticRiskOf is StaticRisk read from this policy's declaration set.
func (p Policy) StaticRiskOf(name string) RiskLevel {
	return staticRiskIn(p.registry(), name)
}

func staticRiskIn(reg *TraitRegistry, name string) RiskLevel {
	risk := RiskLow
	if lvl, ok := defaultRiskTable()[name]; ok {
		risk = maxRisk(risk, lvl)
	}
	if t, ok := reg.Of(name); ok {
		if t.Risk != "" {
			risk = maxRisk(risk, t.Risk)
		}
		if t.Mutating {
			risk = maxRisk(risk, RiskMedium)
		}
	}
	if contains(alwaysApproveTools, name) {
		risk = maxRisk(risk, RiskCritical)
	}
	if contains(workspaceMutationTools, name) {
		risk = maxRisk(risk, RiskMedium)
	}
	return risk
}

// mutationNeedsApproval: every mode except open holds declared file-changing
// tools for approval, matching the built-in workspace mutation tools. The mode is
// read per surface, so "fileEdit: open" relaxes edits without touching commands.
func (p Policy) mutationNeedsApproval(name string) bool {
	return p.declaredMutating(name) && p.Control.ModeFor(p.surfaceOf(name)) != ControlOpen
}
