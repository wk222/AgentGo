package tools

import "agentgo/internal/governance"

// Spec is the one declaration a plugin makes about a tool it contributes.
//
// Before Spec, the same tool had to be described in separate places that could
// drift apart: always-visible (RegisterStaticTool), file-changing and source
// (governance.RegisterToolTraits), and risk (a name list in the governance
// table). Declare writes all of them from this single record, and withdraws them
// together, so a tool is either fully described or not at all.
type Spec struct {
	Name         string
	Source       string               // contributing plugin, for audit
	Static       bool                 // always visible to the model (no tool_search needed)
	Deferred     bool                 // held behind tool_search: named on the first request, schema fetched when a task needs it (see deferred.go; Static wins)
	Mutating     bool                 // changes files in the workspace
	Risk         governance.RiskLevel // baseline risk; "" = LOW
	DefinitionID string               // connection/definition revision for approval binding
}

// Declare publishes spec into the process-wide declaration set. A Runtime that
// owns its plugins declares through its Registry instead (Registry.Declare), so
// unloading them withdraws only its own declarations.
func Declare(s Spec) (dispose func()) {
	return defaultDeclarations.Declare(s)
}
