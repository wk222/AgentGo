package agent

import (
	"strings"

	"agentgo/internal/tools"
)

// toolVisibility is how a session can reach one tool.
type toolVisibility uint8

const (
	// toolHidden: the mode does not offer the tool at all. It must not be sent
	// to the model, found by tool_search, called from execute_code or retried
	// by the unknown-tool fallback.
	toolHidden toolVisibility = iota
	// toolDirect: the tool is in the agent's initial tool list.
	toolDirect
	// toolSearchable: the tool exists but its schema is fetched on demand
	// (tool_search), or it is callable from an execute_code script.
	toolSearchable
)

// toolAccess is the mode's answer for every tool name, computed once per list.
//
// This is the ONLY place that combines the static allowlist, the dynamic-tool
// filter, the submit_plan exception and whether this agent has tool_search.
// Before it, the ADK list, the first-turn schema, the code-mode host and the
// unknown-tool fallback each reimplemented a slightly different version.
type toolAccess struct {
	mode        SessionMode
	allowStatic map[string]bool // nil = every registered static tool
	withSearch  bool
	decl        *tools.Declarations // the set this run's tools were declared in
	denied      map[string]bool     // tools this run must not see (SessionMode.Deny); nil = none
}

func (m SessionMode) toolAccess(withSearch bool) toolAccess {
	return m.toolAccessIn(withSearch, nil)
}

// toolAccessIn is toolAccess reading a specific declaration set. nil means the
// process-wide one, which is what a caller with no Registry or run context has.
func (m SessionMode) toolAccessIn(withSearch bool, decl *tools.Declarations) toolAccess {
	if decl == nil {
		decl = tools.DefaultDeclarations()
	}
	return toolAccess{mode: m.Normalized(), allowStatic: m.StaticToolAllowlistIn(decl), withSearch: withSearch, decl: decl, denied: m.deniedSet()}
}

// visibilityOf classifies name. The order matters:
//
//  1. submit_plan is offered by the planning canvas only, even in profiles
//     whose allowlist is nil ("all static").
//  2. a static tool follows the profile's allowlist.
//  3. any other tool follows AllowsDynamicTool; the agents without tool_search
//     only receive the deferred pack up front, while the chat agent can search
//     for all of them.
func (a toolAccess) visibilityOf(name string) toolVisibility {
	if name == "" || a.denied[strings.ToLower(name)] {
		return toolHidden
	}
	if name == tools.SubmitPlanTool && !a.mode.offersPlanTool() {
		return toolHidden
	}
	if a.decl.IsStatic(name) {
		if a.allowStatic == nil || a.allowStatic[name] {
			return toolDirect
		}
		return toolHidden
	}
	if !a.mode.AllowsDynamicToolIn(name, a.decl) {
		return toolHidden
	}
	// A name explicitly present in a non-nil allowlist was traditionally added
	// to the static list even when no static declaration backs it. It still has
	// to pass the dynamic filter above, exactly as filterToolInfos enforced.
	if a.allowStatic != nil && a.allowStatic[name] {
		return toolDirect
	}
	if a.withSearch {
		return toolSearchable
	}
	if a.decl.IsDeferred(name) {
		return toolDirect
	}
	return toolHidden
}

// reachable reports whether the model may call the tool at all, directly or
// after searching for it.
func (a toolAccess) reachable(name string) bool {
	return a.visibilityOf(name) != toolHidden
}
