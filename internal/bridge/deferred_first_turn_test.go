package bridge

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/cloudwego/eino/schema"

	"agentgo/internal/agent"
)

// The first request of a run carries every tool the model starts with, and it is paid for again on every call of
// the run. Measured on the default mode: 67 tools, 85 000 characters, of which the Office, browser and document
// packs were 42 000 and a coding task needs none of them. Cursor and Anthropic's Claude Code both keep only the
// tools most conversations use on the first request and fetch the rest when a task needs them (docs/对标-
// workbuddy-cursor-差距与改进.md §8). These tests hold agentgo to the same.

// bulkyPacks are what the plugins hold behind tool_search. Each tool is named, so a tool that changes pack or a
// pack that grows a tool is a red light, not a silent size change.
var bulkyPacks = map[string][]string{
	"officedoc": {"create_docx", "create_xlsx", "read_xlsx", "edit_xlsx", "analyze_xlsx", "create_pptx", "inspect_pptx"},
	"browsercontrol": {"browser_open", "browser_snapshot", "browser_click", "browser_fill", "browser_inspect",
		"browser_network", "browser_press", "browser_scroll", "browser_back", "browser_screenshot", "browser_close"},
	"docindex": {"index_documents", "search_documents", "read_document_neighbors", "list_indexed_documents",
		"learn_document", "read_learned_neighbors", "memory_learning_status"},
}

// toolWireBytes is what the provider is sent for these tools: name, description and the parameters as JSON schema.
func toolWireBytes(t *testing.T, infos []*schema.ToolInfo) int {
	t.Helper()
	n := 0
	for _, info := range infos {
		w := map[string]any{"name": info.Name, "description": info.Desc}
		if info.ParamsOneOf != nil {
			if js, err := info.ParamsOneOf.ToJSONSchema(); err == nil && js != nil {
				w["parameters"] = js
			}
		}
		b, err := json.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		n += len(b)
	}
	return n
}

// searchableNames are the tools tool_search can find in a mode.
func searchableNames(rt *Runtime, sm agent.SessionMode) map[string]bool {
	out := map[string]bool{}
	for _, bt := range agent.RegistryDynamicToolsForMode(rt.toolReg, sm) {
		if info, err := bt.Info(context.Background()); err == nil && info != nil {
			out[info.Name] = true
		}
	}
	return out
}

// The packs are fetched, not sent: not on the first turn, but still found by tool_search in every mode that
// offered them before.
func TestTheBulkyPacksAreFetchedNotSent(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "")
	rt := bootWithFirstPartyPlugins(t)
	have := registeredToolNames(t, rt)
	if !have["create_docx"] {
		t.Fatal("the Office tools are not registered; the test would pass vacuously")
	}
	for _, c := range []agent.ExecutionCanvas{agent.CanvasBalanced, agent.CanvasDeep} {
		sm := agent.SessionMode{Profile: agent.ModeAssistant, Canvas: c}
		first := agent.FirstTurnToolNames(rt.toolReg, sm)
		found := searchableNames(rt, sm)
		for pack, names := range bulkyPacks {
			for _, name := range names {
				if !have[name] {
					continue // a pack whose plugin is off in this environment
				}
				if slices.Contains(first, name) {
					t.Errorf("%s: %s (%s) is on the first turn", c, name, pack)
				}
				if !found[name] {
					t.Errorf("%s: %s (%s) is not on the first turn and tool_search cannot find it either", c, name, pack)
				}
			}
		}
	}
}

// Everything the model starts with is paid for on every call, so the size is bounded in bytes, not in tools: one
// Office tool is 8 000 bytes of parameters. Today it is 35 200 bytes on the balanced canvas and 37 100 on the deep
// one (before the packs were held back: 77 300 on the balanced one); the bound sits about 13% above that on purpose, a tripwire for a
// pack coming back, not a target. The tools the run adds around the registry's (tool_search, task_output and the
// like, about 8 000 bytes more) are not in this number. apply_patch is on the first turn on purpose (a model that does
// not know it exists never searches for it) and costs 1 085 bytes: 40 957 balanced and 42 855 deep with it.
func TestTheFirstTurnListStaysWithinItsByteBudget(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "")
	rt := bootWithFirstPartyPlugins(t)
	const budget = 43500
	for _, c := range []agent.ExecutionCanvas{agent.CanvasBalanced, agent.CanvasDeep} {
		sm := agent.SessionMode{Profile: agent.ModeAssistant, Canvas: c}
		infos := agent.FirstTurnToolInfos(rt.toolReg, sm)
		got := toolWireBytes(t, infos)
		t.Logf("%s: %d tools, %d bytes of tool definitions", c, len(infos), got)
		if got > budget {
			t.Errorf("%s: the first turn carries %d bytes of tool definitions (budget %d); see which pack came back with -v", c, got, budget)
		}
	}
}

// computer_use is opt-in (AGENTGO_COMPUTER_USE) and goes on the first turn when it is on, because a model that
// does not know it exists never searches for it. The default budget cannot see that: with it on the list was
// already 46 164 bytes before this bound existed. It has a bound of its own so a longer description is a red light.
func TestTheFirstTurnStaysBoundedWithComputerUseOn(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "")
	t.Setenv("AGENTGO_COMPUTER_USE", "1")
	rt := bootWithFirstPartyPlugins(t)
	if !registeredToolNames(t, rt)["computer_use"] {
		t.Skip("computer_use is not registered on this platform")
	}
	const budget = 51000 // measured 47 805 balanced and 49 703 deep (apply_patch included), computer_use itself 6 848
	for _, c := range []agent.ExecutionCanvas{agent.CanvasBalanced, agent.CanvasDeep} {
		sm := agent.SessionMode{Profile: agent.ModeAssistant, Canvas: c}
		infos := agent.FirstTurnToolInfos(rt.toolReg, sm)
		onFirstTurn := false
		for _, info := range infos {
			onFirstTurn = onFirstTurn || info.Name == "computer_use"
		}
		if !onFirstTurn {
			t.Fatalf("%s: computer_use is not on the first turn; the model would never find it", c)
		}
		got := toolWireBytes(t, infos)
		t.Logf("%s: %d tools, %d bytes of tool definitions with computer_use on", c, len(infos), got)
		if got > budget {
			t.Errorf("%s: the first turn carries %d bytes with computer_use on (budget %d)", c, got, budget)
		}
	}
}

// AGENTGO_EAGER_TOOLS puts a plugin's tools back on every request, for a provider with a prompt cache and for an
// A/B comparison that needs both settings from one binary.
func TestEagerToolsPutAPluginBackOnTheFirstTurn(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "officedoc")
	rt := bootWithFirstPartyPlugins(t)
	have := registeredToolNames(t, rt)
	sm := agent.SessionMode{Profile: agent.ModeAssistant, Canvas: agent.CanvasBalanced}
	first := agent.FirstTurnToolNames(rt.toolReg, sm)
	for _, name := range bulkyPacks["officedoc"] {
		if have[name] && !slices.Contains(first, name) {
			t.Errorf("%s is not on the first turn although officedoc is eager", name)
		}
	}
	for _, name := range bulkyPacks["browsercontrol"] {
		if slices.Contains(first, name) {
			t.Errorf("%s is on the first turn although only officedoc is eager", name)
		}
	}
}

func TestGitMutationToolsAreSearchedNotSent(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "")
	rt := bootWithFirstPartyPlugins(t)
	for _, c := range []agent.ExecutionCanvas{agent.CanvasBalanced, agent.CanvasDeep} {
		sm := agent.SessionMode{Profile: agent.ModeAssistant, Canvas: c}
		first := agent.FirstTurnToolNames(rt.toolReg, sm)
		found := searchableNames(rt, sm)
		for _, name := range []string{"git_branch", "git_push"} {
			if slices.Contains(first, name) {
				t.Errorf("%s: %s occupies the first-turn budget", c, name)
			}
			if !found[name] {
				t.Errorf("%s: %s is not discoverable through tool_search", c, name)
			}
		}
	}
	focused := agent.SessionMode{Profile: agent.ModeAssistant, Canvas: agent.CanvasFocused}
	for _, name := range []string{"git_branch", "git_push"} {
		if searchableNames(rt, focused)[name] {
			t.Errorf("focused read-only canvas can search mutating %s", name)
		}
	}
}
