package agent

import (
	"context"
	"sort"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/tools"
)

// RegistryToolsForMode returns ADK-visible tools for the active session mode.
func RegistryToolsForMode(reg *tools.Registry, sm SessionMode) []einotool.BaseTool {
	if reg == nil {
		return nil
	}
	return withoutUnofferedPlanTool(reg.ToolsForMode(sm.StaticToolAllowlist(), sm.AllowsDynamicTool), sm)
}

// RegistryToolsWithoutSearch is RegistryToolsForMode for an agent that has no tool_search (the admin deep and
// plan-execute agents). The tools a plugin holds behind tool_search are listed up front there, because nothing
// else would offer them.
func RegistryToolsWithoutSearch(reg *tools.Registry, sm SessionMode) []einotool.BaseTool {
	if reg == nil {
		return nil
	}
	return withoutUnofferedPlanTool(reg.ToolsWithoutSearchForMode(sm.StaticToolAllowlist(), sm.AllowsDynamicTool), sm)
}

// withoutUnofferedPlanTool drops submit_plan from a tool list unless the mode is the planning one. The allowlists
// already keep it out of every mode that has one; admin and red team list every static tool, and a plan with no card
// to land on would only be noise there.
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

// RegistryDynamicToolsForMode returns toolsearch dynamic tools for the active mode.
func RegistryDynamicToolsForMode(reg *tools.Registry, sm SessionMode) []einotool.BaseTool {
	if reg == nil {
		return nil
	}
	return reg.GetDynamicToolsForMode(sm.AllowsDynamicTool)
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
	return filterToolInfos(infos, sm)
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

func filterToolInfos(infos []*schema.ToolInfo, sm SessionMode) []*schema.ToolInfo {
	if len(infos) == 0 {
		return infos
	}
	allowStatic := sm.StaticToolAllowlist()
	out := make([]*schema.ToolInfo, 0, len(infos))
	for _, ti := range infos {
		if ti == nil {
			continue
		}
		name := ti.Name
		if name == tools.SubmitPlanTool && !sm.offersPlanTool() {
			continue
		}
		if tools.IsStaticTool(name) {
			if allowStatic != nil && !allowStatic[name] {
				continue
			}
		} else if !sm.AllowsDynamicTool(name) {
			continue
		}
		out = append(out, ti)
	}
	return out
}
