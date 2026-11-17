package agent

import (
	"context"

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
