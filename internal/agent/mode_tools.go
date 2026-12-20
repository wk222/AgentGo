package agent

import (
	"context"
	"sort"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/tools"
)

// RegistryToolsForMode returns the tools the chat agent is given on the first
// turn: the static tools the mode allows, without submit_plan where it does not
// belong. Tools behind tool_search are supplied by that middleware instead.
func RegistryToolsForMode(reg *tools.Registry, sm SessionMode) []einotool.BaseTool {
	if reg == nil {
		return nil
	}
	a := sm.toolAccessIn(true, reg.Declarations())
	list := reg.GetStaticToolsForMode(a.allowStatic)
	if len(list) == 0 {
		// Registry.ToolsForMode historically fell back to every registered tool
		// when the allowed static set was empty (bare test registries, or a mode
		// whose tools were registered dynamically). Keep that assembly behavior
		// here; submit_plan is still removed outside its own canvas.
		return withoutDeniedTools(withoutUnofferedPlanTool(reg.GetAllTools(), sm), a)
	}
	return filterByAccess(list, a)
}

// RegistryToolsWithoutSearch is for agents that have no tool_search (admin
// deep, plan-execute): the same first-turn tools plus the deferred pack, which
// would otherwise be unreachable there.
func RegistryToolsWithoutSearch(reg *tools.Registry, sm SessionMode) []einotool.BaseTool {
	if reg == nil {
		return nil
	}
	a := sm.toolAccessIn(false, reg.Declarations())
	list := RegistryToolsForMode(reg, sm)
	have := make(map[string]bool, len(list))
	for _, t := range list {
		if info, err := t.Info(context.Background()); err == nil && info != nil {
			have[info.Name] = true
		}
	}
	for _, t := range reg.GetDeferredToolsForMode(func(name string) bool { return sm.AllowsDynamicToolIn(name, reg.Declarations()) }) {
		info, err := t.Info(context.Background())
		if err != nil || info == nil || have[info.Name] || a.visibilityOf(info.Name) != toolDirect {
			continue
		}
		have[info.Name] = true
		list = append(list, t)
	}
	return list
}

// withoutUnofferedPlanTool drops submit_plan unless this is the planning
// canvas. It remains as a small helper for callers that already have a list;
// the rule itself lives in SessionMode.offersPlanTool.
func withoutUnofferedPlanTool(list []einotool.BaseTool, sm SessionMode) []einotool.BaseTool {
	if sm.offersPlanTool() {
		return list
	}
	out := make([]einotool.BaseTool, 0, len(list))
	for _, t := range list {
		if info, err := t.Info(context.Background()); err == nil && info != nil && info.Name == tools.SubmitPlanTool {
			continue
		}
		out = append(out, t)
	}
	return out
}

// RegistryDynamicToolsForMode returns the tools tool_search may surface for
// this mode: every non-static tool the mode does not hide.
func RegistryDynamicToolsForMode(reg *tools.Registry, sm SessionMode) []einotool.BaseTool {
	if reg == nil {
		return nil
	}
	a := sm.toolAccessIn(true, reg.Declarations())
	var out []einotool.BaseTool
	for _, t := range reg.GetAllTools() {
		info, err := t.Info(context.Background())
		if err != nil || info == nil || info.Name == "" || reg.IsStaticTool(info.Name) {
			continue
		}
		if a.reachable(info.Name) {
			out = append(out, t)
		}
	}
	return out
}

// FirstTurnToolInfos is what the model is sent as its tools on its first call of a run, before it has searched for
// anything. It takes the same three steps the run takes: the tools the mode lists, without the ones tool_search
// holds back (every tool the mode lets be searched for), then the mode filter. The tools that middleware adds to a
// run (task_output, tool_search and the like) are not in the registry and so not in this list.
func FirstTurnToolInfos(reg *tools.Registry, sm SessionMode) []*schema.ToolInfo {
	if reg == nil {
		return nil
	}
	ctx := context.Background()
	held := map[string]bool{}
	for _, t := range RegistryDynamicToolsForMode(reg, sm) {
		if info, err := t.Info(ctx); err == nil && info != nil {
			held[info.Name] = true
		}
	}
	var infos []*schema.ToolInfo
	for _, t := range RegistryToolsForMode(reg, sm) {
		if info, err := t.Info(ctx); err == nil && info != nil && !held[info.Name] {
			infos = append(infos, info)
		}
	}
	return filterToolInfos(infos, sm, reg.Declarations())
}

// FirstTurnToolNames lists the names of FirstTurnToolInfos, sorted. A tool the mode allows but this list does not
// carry is one the model only finds by searching, and a model does not search for what it does not know exists.
func FirstTurnToolNames(reg *tools.Registry, sm SessionMode) []string {
	var names []string
	for _, info := range FirstTurnToolInfos(reg, sm) {
		names = append(names, info.Name)
	}
	sort.Strings(names)
	return names
}

// filterToolInfos applies the single visibility rule to tool schemas already
// in model state. It keeps reachable tools, including ones fetched by an
// earlier tool_search: this runs before every model call, so dropping every
// non-direct tool here would remove a searched-for schema on the next turn.
func filterToolInfos(infos []*schema.ToolInfo, sm SessionMode, decl *tools.Declarations) []*schema.ToolInfo {
	if len(infos) == 0 {
		return infos
	}
	a := sm.toolAccessIn(true, decl)
	out := make([]*schema.ToolInfo, 0, len(infos))
	for _, ti := range infos {
		if ti == nil || !a.reachable(ti.Name) {
			continue
		}
		out = append(out, ti)
	}
	return out
}

// filterByAccess drops hidden tools from an already assembled registry list.
func filterByAccess(list []einotool.BaseTool, a toolAccess) []einotool.BaseTool {
	out := make([]einotool.BaseTool, 0, len(list))
	for _, t := range list {
		info, err := t.Info(context.Background())
		if err != nil || info == nil || !a.reachable(info.Name) {
			continue
		}
		out = append(out, t)
	}
	return out
}
