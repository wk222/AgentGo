package agent

import (
	"context"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/tools"
)

var allProfiles = []ModeProfile{ModeAssistant, ModeAppMatrix, ModeReverse, ModeAdmin, ModeRedTeam}
var allCanvases = []ExecutionCanvas{CanvasFocused, CanvasBalanced, CanvasDeep}

// Only the assistant on the read-only canvas is the planning mode: it alone is offered submit_plan and told how to use it.
// A profile that is not available (red_team without its switch) falls back to the assistant, so what counts is the mode
// as the engine normalizes it.
func TestOnlyThePlanningCanvasOffersSubmitPlan(t *testing.T) {
	for _, p := range allProfiles {
		for _, c := range allCanvases {
			m := SessionMode{Profile: p, Canvas: c}
			np, nc := m.normalized()
			want := np == ModeAssistant && nc == CanvasFocused
			if got := m.StaticToolAllowlist()[tools.SubmitPlanTool]; got != want {
				t.Errorf("%s/%s: submit_plan offered = %v, want %v", p, c, got, want)
			}
			if got := strings.Contains(m.ModeHints(), tools.SubmitPlanTool); got != want {
				t.Errorf("%s/%s: hints mention submit_plan = %v, want %v", p, c, got, want)
			}
		}
	}
}

// The model's tool list is filtered twice more after the allowlist: tools that are not static are treated as deferred and
// judged by AllowsDynamicTool, so a plan tool that is not static is hidden even in the planning canvas.
func TestSubmitPlanIsStaticSoItIsNotJudgedAsADeferredTool(t *testing.T) {
	if !tools.IsStaticTool(tools.SubmitPlanTool) {
		t.Fatal("submit_plan is not a static tool: the model's tool list drops it in every mode")
	}
}

type namedTool struct{ name string }

func (n namedTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: n.name}, nil
}

func hasInfo(infos []*schema.ToolInfo, name string) bool {
	for _, ti := range infos {
		if ti.Name == name {
			return true
		}
	}
	return false
}

func hasTool(list []einotool.BaseTool, name string) bool {
	for _, t := range list {
		if info, err := t.Info(context.Background()); err == nil && info.Name == name {
			return true
		}
	}
	return false
}

// What the model is finally handed: submit_plan only in the planning canvas, in both ways a tool list is built, also in
// the modes that list every static tool (admin, red team) and so cannot be kept out by an allowlist.
func TestOnlyThePlanningCanvasShowsSubmitPlanToTheModel(t *testing.T) {
	for _, p := range allProfiles {
		for _, c := range allCanvases {
			m := SessionMode{Profile: p, Canvas: c}
			np, nc := m.normalized()
			want := np == ModeAssistant && nc == CanvasFocused

			infos := filterToolInfos([]*schema.ToolInfo{{Name: tools.SubmitPlanTool}, {Name: "ask_user"}}, m, nil)
			if got := hasInfo(infos, tools.SubmitPlanTool); got != want {
				t.Errorf("%s/%s: filterToolInfos keeps submit_plan = %v, want %v", p, c, got, want)
			}
			if !hasInfo(infos, "ask_user") {
				t.Errorf("%s/%s: filterToolInfos dropped ask_user too", p, c)
			}

			list := withoutUnofferedPlanTool([]einotool.BaseTool{namedTool{tools.SubmitPlanTool}, namedTool{"ask_user"}}, m)
			if got := hasTool(list, tools.SubmitPlanTool); got != want {
				t.Errorf("%s/%s: the tool list keeps submit_plan = %v, want %v", p, c, got, want)
			}
			if !hasTool(list, "ask_user") {
				t.Errorf("%s/%s: the tool list dropped ask_user too", p, c)
			}
		}
	}
}

// The planning canvas stays read-only: handing over a plan is the only thing added to it.
func TestThePlanningCanvasStillCannotChangeAnything(t *testing.T) {
	allow := SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}.StaticToolAllowlist()
	for _, name := range []string{"create_workspace_file", "replace_workspace_text", "execute_bash", "run_batch_script", "run_elevated"} {
		if allow[name] {
			t.Errorf("the planning canvas offers %s", name)
		}
	}
	if !allow["ask_user"] {
		t.Error("the planning canvas cannot ask the user, so it cannot clear up what is unclear")
	}
}
