package agent

import (
	"context"

	"github.com/cloudwego/eino/adk"

	"agentgo/internal/tools"
)

// A tool the model makes with create_tool (or a member makes for itself) during a run is registered at once, but
// the agent was assembled before it existed: the tool_search middleware holds the list of searchable tools it was
// built with, so a search for the new name finds nothing, and the model's tool list never carries its schema. The
// tool node already runs such a tool when it is called by name (see unknownToolHandler); what was missing was any
// way for the model to be told it exists. This middleware tells it: before each model call, a tool registered
// since the agent was built, and that the mode lets the model reach, is added to the tool list with its schema.
// Nothing is searched for; the model that has just written the tool already knows its name.

// lateToolsMiddleware adds the tools registered after the agent was built to the model's tool list.
type lateToolsMiddleware struct {
	adk.BaseChatModelAgentMiddleware
	reg   *tools.Registry
	mode  SessionMode
	built map[string]bool // generated tools the agent was built with
}

// newLateToolsMiddleware remembers which generated tools exist now; any that appear later are the late ones.
func newLateToolsMiddleware(reg *tools.Registry, sm SessionMode) *lateToolsMiddleware {
	if reg == nil {
		return nil
	}
	built := map[string]bool{}
	for _, name := range reg.DynamicCompiledNames() {
		built[name] = true
	}
	return &lateToolsMiddleware{reg: reg, mode: sm, built: built}
}

func (m *lateToolsMiddleware) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	if state == nil {
		return ctx, state, nil
	}
	var late []string
	for _, name := range m.reg.DynamicCompiledNames() {
		if !m.built[name] {
			late = append(late, name)
		}
	}
	// A team member's mail tools are deferred like any other, which leaves them one tool_search away; members
	// forgot that step and wrote about the mail instead of sending it. They are in the member's list from the start.
	if _, member := memberFrom(ctx); member && MemberMailEnabled() {
		late = append(late, memberMailToolNames...)
	}
	if len(late) == 0 {
		return ctx, state, nil
	}
	have := make(map[string]bool, len(state.ToolInfos))
	kept := state.ToolInfos[:0:0]
	for _, ti := range state.ToolInfos {
		// tool_search may add a tool this middleware already offered; a list may name a tool only once.
		if ti != nil && have[ti.Name] {
			continue
		}
		if ti != nil {
			have[ti.Name] = true
		}
		kept = append(kept, ti)
	}
	state.ToolInfos = kept
	access := m.mode.toolAccessIn(true, m.reg.Declarations())
	for _, name := range late {
		if have[name] || !access.reachable(name) {
			continue
		}
		t, ok := m.reg.Get(name)
		if !ok {
			continue
		}
		info, err := t.Info(ctx)
		if err != nil || info == nil {
			continue
		}
		state.ToolInfos = append(state.ToolInfos, info)
	}
	return ctx, state, nil
}
