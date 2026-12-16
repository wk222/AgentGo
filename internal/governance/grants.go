package governance

// Grants is what the person has already agreed to, and what the runtime knows
// about the programs it may call: the approvals remembered for a conversation,
// the saved command rules, what an app declared about its actions, and the hooks
// a plugin put around execution.
//
// They travel together because they answer one question — "may this call go
// through without asking again" — and a policy that read one owner's memory
// against another owner's rules would let a call through that nobody approved
// here. A Runtime owns a set; the package-level functions are the single-owner
// door into the process-wide one.
type Grants struct {
	remembered *rememberedStore
	patterns   *patternStore
	hooks      hookSet
	facts      appFactsHolder
}

func NewGrants() *Grants {
	return &Grants{remembered: newRememberedStore(), patterns: &patternStore{}}
}

var defaultGrants = NewGrants()

// DefaultGrants is the process-wide set, for a caller that has no runtime of its
// own (tests, the CLI, a policy built without an owner).
func DefaultGrants() *Grants { return defaultGrants }

func (g *Grants) orDefault() *Grants {
	if g != nil {
		return g
	}
	return defaultGrants
}

// grants is the set this policy decides from.
func (p Policy) grants() *Grants { return p.Grants.orDefault() }

// RememberApproval records an "always allow this" decision in this set.
func (g *Grants) RememberApproval(sessionID, toolName, argumentsJSON string, scope RememberScope) error {
	return g.orDefault().remembered.remember(sessionID, toolName, argumentsJSON, scope)
}

// IsRemembered reports whether this set already holds an approval for the call.
func (g *Grants) IsRemembered(sessionID, toolName, argumentsJSON string) bool {
	return g.orDefault().remembered.isRemembered(sessionID, toolName, argumentsJSON)
}

// ForgetRemembered drops what this set remembers for a session.
func (g *Grants) ForgetRemembered(sessionID string) {
	g.orDefault().remembered.forget(sessionID)
}

// RememberedTools lists the tools this set allows session-wide.
func (g *Grants) RememberedTools(sessionID string) []string {
	return g.orDefault().remembered.toolNames(sessionID)
}

// SetPatternRulesFile points this set's saved command rules at their file.
func (g *Grants) SetPatternRulesFile(path string) { g.orDefault().patterns.setFile(path) }

// AddPatternRule saves a rule in this set.
func (g *Grants) AddPatternRule(toolName, workspace, argumentsJSON string) (PatternRule, error) {
	return g.orDefault().patterns.add(toolName, workspace, argumentsJSON)
}

// MatchesPatternRule reports whether a rule in this set covers the call.
func (g *Grants) MatchesPatternRule(toolName, workspace, argumentsJSON string) bool {
	return g.orDefault().patterns.matches(toolName, workspace, argumentsJSON)
}

// ListPatternRules returns this set's saved rules.
func (g *Grants) ListPatternRules(workspace string) []PatternRule {
	return g.orDefault().patterns.list(workspace)
}

// RemovePatternRule deletes one rule from this set.
func (g *Grants) RemovePatternRule(toolName, workspace, prefix string) bool {
	return g.orDefault().patterns.remove(toolName, workspace, prefix)
}

// SetAppFacts installs where this set learns what an app declared, and returns a
// func that puts back what was there.
func (g *Grants) SetAppFacts(f AppFacts) (restore func()) { return g.orDefault().facts.set(f) }

// RegisterToolHook adds h to this set; the returned func removes it.
func (g *Grants) RegisterToolHook(h ToolHook) (dispose func()) {
	return g.orDefault().hooks.register(h)
}
