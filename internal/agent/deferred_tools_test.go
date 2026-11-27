package agent

import (
	"context"
	"strings"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/tools"
)

// Tools a plugin holds behind tool_search (Spec.Deferred) were always-visible tools before. Three things used to
// follow from "always visible" without anyone writing them down; each of them is pinned here.

func deferredTestTool(t *testing.T, name string) einotool.BaseTool {
	t.Helper()
	tl, err := utils.InferTool(name, "test tool "+name, func(_ context.Context, _ struct{}) (string, error) { return "ok", nil })
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

func namesOf(t *testing.T, list []einotool.BaseTool) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, bt := range list {
		info, err := bt.Info(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		out[info.Name] = true
	}
	return out
}

// 1. A static plugin tool was kept out of the read-only canvas by its declared file-changing flag. A deferred one
// is judged by the name-based rule for searched-for tools, which knows nothing of "make a report": a document
// writer found through tool_search would have been callable where nothing may be written.
func TestAReadOnlyCanvasCannotSearchUpAFileChangingDeferredTool(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "")
	defer tools.Declare(tools.Spec{Name: "zz_make_report", Source: "zz-pack", Deferred: true, Mutating: true})()
	defer tools.Declare(tools.Spec{Name: "zz_show_report", Source: "zz-pack", Deferred: true})()

	focused := SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}
	if focused.AllowsDynamicTool("zz_make_report") {
		t.Error("the read-only canvas may search up a tool that changes files")
	}
	if !focused.AllowsDynamicTool("zz_show_report") {
		t.Error("the read-only canvas lost a tool that only reads")
	}
	for _, c := range []ExecutionCanvas{CanvasBalanced, CanvasDeep} {
		sm := SessionMode{Profile: ModeAssistant, Canvas: c}
		if !sm.AllowsDynamicTool("zz_make_report") || !sm.AllowsDynamicTool("zz_show_report") {
			t.Errorf("%s: a deferred tool cannot be searched for", c)
		}
	}
}

// 2. The admin deep and plan-execute agents have no tool_search, so a tool held behind it was reachable there only
// because it was static. They are handed the deferred tools up front instead.
func TestTheAgentsWithoutToolSearchAreStillOfferedTheDeferredTools(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "")
	reg := tools.NewRegistry()
	defer tools.Declare(tools.Spec{Name: "zz_core_tool", Source: "zz-pack", Static: true})()
	defer tools.Declare(tools.Spec{Name: "zz_bulky_tool", Source: "zz-pack", Deferred: true, Mutating: true})()
	reg.AddTool(deferredTestTool(t, "zz_core_tool"))
	reg.AddTool(deferredTestTool(t, "zz_bulky_tool"))

	admin := SessionMode{Profile: ModeAdmin, Canvas: CanvasDeep}
	if got := namesOf(t, RegistryToolsForMode(reg, admin)); got["zz_bulky_tool"] {
		t.Errorf("the chat agent starts without the deferred tool (tool_search finds it): %v", got)
	}
	if got := namesOf(t, RegistryToolsWithoutSearch(reg, admin)); !got["zz_core_tool"] || !got["zz_bulky_tool"] {
		t.Errorf("an agent without tool_search is missing a tool it had before the tool was deferred: %v", got)
	}
	focused := SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}
	if got := namesOf(t, RegistryToolsWithoutSearch(reg, focused)); got["zz_bulky_tool"] {
		t.Errorf("the read-only canvas is handed a tool that changes files: %v", got)
	}
}

// 3. A model does not search for what it has no reason to think exists. The reminder lists the deferred names,
// but not every model is shown it (DeepSeek's relays answer a bare name list by calling the names), and a model's
// first guess for "make a Word file" is a script. The instruction names each held-back pack by the word to search.
func TestEachDeferredPackIsNamedByItsSearchWord(t *testing.T) {
	for _, c := range []struct{ tool, word string }{
		{"create_pptx", `"pptx"`},
		{"browser_open", `"browser"`},
		{"search_documents", `"document"`},
	} {
		reg := tools.NewRegistry()
		defer tools.Declare(tools.Spec{Name: c.tool, Source: "zz-pack", Deferred: true})()
		reg.AddTool(deferredTestTool(t, c.tool))
		got := deferredCapabilityHint(context.Background(), reg.GetDynamicTools())
		if !strings.Contains(got, c.word) || !strings.Contains(got, "tool_search") {
			t.Errorf("%s is deferred but the instruction does not say to search %s: %q", c.tool, c.word, got)
		}
		if strings.Contains(got, c.tool) {
			t.Errorf("the hint names %s itself; a model that cannot see its schema would call it blind: %q", c.tool, got)
		}
	}
}
