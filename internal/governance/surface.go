package governance

import "strings"

// Per-surface control: one global preset answered "how careful should the agent
// be" for everything at once, which forces a bad compromise. Command execution
// deserves strict even when file edits inside a checkpointed turn can be relaxed,
// and computer use should stay careful whatever the rest is set to. Grok Bot's
// auto-review has the same shape (hostShell / boxShell / mcp / computer /
// subagentLaunch configured separately).
//
// What a surface override may do, and what it may not:
//   - It may change whether a call needs a human click (the approval gate).
//   - It may NOT make a blocked tool runnable. Blocking is the preset's floor and
//     every surface inherits it; otherwise "computer: open" would be a way to
//     disable a rule that was set for a reason.
//
// The default surface for a tool is derived from what the tool does, so a new tool
// lands in the right group without anyone maintaining a second list.

// Surface is one group of tools that shares an approval posture.
type Surface string

const (
	// SurfaceHostShell runs programs on the machine: shell, code execution,
	// elevation. A rollback cannot undo what a command does.
	SurfaceHostShell Surface = "hostShell"
	// SurfaceFileEdit changes files inside the workspace, which a turn checkpoint
	// can put back.
	SurfaceFileEdit Surface = "fileEdit"
	// SurfaceComputer drives the real mouse and keyboard.
	SurfaceComputer Surface = "computer"
	// SurfaceMCP is any tool a connector contributed (its name carries "mcp:" or
	// the source is an MCP server); its effects are the server's, not ours.
	SurfaceMCP Surface = "mcp"
	// SurfaceToolMutation changes what the agent can do later: new tools, new
	// workflow nodes.
	SurfaceToolMutation Surface = "toolMutation"
	// SurfaceDelegation hands work to another agent or another vendor's program.
	SurfaceDelegation Surface = "delegation"
	// SurfaceOther is everything else: reads, searches, memory, documents.
	SurfaceOther Surface = "other"
)

// AllSurfaces is the closed list, in display order.
var AllSurfaces = []Surface{
	SurfaceHostShell, SurfaceFileEdit, SurfaceComputer,
	SurfaceMCP, SurfaceToolMutation, SurfaceDelegation, SurfaceOther,
}

// ValidSurface reports whether s names a known surface.
func ValidSurface(s Surface) bool {
	for _, known := range AllSurfaces {
		if known == s {
			return true
		}
	}
	return false
}

// SurfaceOf classifies a tool by what calling it can do. Traits (declared by the
// plugin) win over the built-in name lists, so a plugin tool is classified by its
// own declaration rather than by a guess from its name.
func SurfaceOf(toolName string) Surface {
	return surfaceOfIn(defaultTraits, toolName)
}

// SurfaceOfIn is SurfaceOf read from a specific declaration set.
func SurfaceOfIn(reg *TraitRegistry, toolName string) Surface { return surfaceOfIn(reg, toolName) }

// surfaceOf is SurfaceOf read from this policy's declaration set.
func (p Policy) surfaceOf(toolName string) Surface {
	return surfaceOfIn(p.registry(), toolName)
}

func surfaceOfIn(reg *TraitRegistry, toolName string) Surface {
	name := strings.TrimSpace(toolName)
	if name == "" {
		return SurfaceOther
	}
	// Delegation is checked before host execution: external_agent hands work to
	// another vendor's program, and a person configuring surfaces is thinking
	// "who is doing this", not "does it run a process".
	if contains(delegationTools, name) {
		return SurfaceDelegation
	}
	if contains(hostExecutionTools, name) {
		return SurfaceHostShell
	}
	if contains(toolMutationTools, name) {
		return SurfaceToolMutation
	}
	if name == "computer_use" {
		return SurfaceComputer
	}
	if traits, ok := reg.Of(name); ok {
		if strings.HasPrefix(traits.Source, "mcp:") {
			return SurfaceMCP
		}
		if traits.Mutating {
			return SurfaceFileEdit
		}
	}
	if contains(workspaceMutationTools, name) {
		return SurfaceFileEdit
	}
	return SurfaceOther
}

// ModeFor returns the control mode that governs one surface: its override when
// one is configured, else the policy's own mode.
//
// A surface may only ever be as permissive as the preset allows, never more: see
// the note at the top of the file about blocked tools. Approvals are the axis a
// surface can move.
func (c ControlPolicy) ModeFor(s Surface) ControlMode {
	if mode, ok := c.Surfaces[string(s)]; ok {
		if m := ControlMode(strings.TrimSpace(strings.ToLower(mode))); m == ControlStrict || m == ControlBalanced || m == ControlOpen {
			return m
		}
	}
	return c.Mode
}

// SurfaceExamples returns, for each surface, a few tool names it covers, so a
// settings page can say what a setting will affect without hard-coding the lists
// (which would drift the moment a tool moves).
func SurfaceExamples() map[string][]string {
	out := make(map[string][]string, len(AllSurfaces))
	for _, s := range AllSurfaces {
		out[string(s)] = examplesForSurface(s)
	}
	return out
}

func examplesForSurface(s Surface) []string {
	switch s {
	case SurfaceHostShell:
		return firstN(hostExecutionTools, 3)
	case SurfaceFileEdit:
		return firstN(workspaceMutationTools, 2)
	case SurfaceComputer:
		return []string{"computer_use"}
	case SurfaceToolMutation:
		return firstN(toolMutationTools, 2)
	case SurfaceDelegation:
		return firstN(delegationTools, 2)
	case SurfaceMCP:
		return []string{"mcp:<server>__<tool>"}
	default:
		return []string{"read_workspace_file", "search_workspace"}
	}
}

func firstN(in []string, n int) []string {
	if len(in) <= n {
		return append([]string(nil), in...)
	}
	return append([]string(nil), in[:n]...)
}

// approvalSetFor returns the approval set that applies to one surface: the
// surface's own mode preset, unioned with the base policy so a surface override
// can add prompts but never remove one the main preset requires for a tool in that
// surface's own lists.
func (c ControlPolicy) approvalSetFor(s Surface, toolName string) map[string]bool {
	base := c.approvalSet()
	out := make(map[string]bool, len(base))
	for k, v := range base {
		out[k] = v
	}
	mode := c.ModeFor(s)
	if mode == c.Mode {
		return out
	}
	surfacePreset := ControlPolicyFromMode(string(mode))
	for k := range surfacePreset.approvalSet() {
		out[k] = true
	}
	// A surface set to open stops the prompt for the tools that only the base
	// preset's mode (not this surface's) was holding. Tools the surface's own
	// preset holds stay held.
	if mode == ControlOpen {
		for _, n := range hostExecutionTools {
			if !contains(alwaysApproveTools, n) {
				delete(out, n)
			}
		}
	}
	return out
}
