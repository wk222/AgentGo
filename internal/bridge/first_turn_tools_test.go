package bridge

import (
	"slices"
	"testing"

	"agentgo/internal/agent"
)

// What the model is offered before it has searched for anything decides how it works. A coding task whose
// command tool sits behind tool_search gets edited first and run last: the model has not seen the failing test
// and does not know it may run one. These tests read the list the model really starts from
// (agent.FirstTurnToolNames), not the name tables that are meant to produce it; the tables had agreed with each
// other while the list lacked the tool (docs/kernel-plugin-consensus.md §9 has the same lesson for risk tables).

// bootWithFirstPartyPlugins is the runtime as the app runs it: the built-in tools of the toolset plugin plus
// what the first-party plugins (code tools, browser, office, ...) add to the same registry.
func bootWithFirstPartyPlugins(t *testing.T) *Runtime {
	t.Helper()
	rt := boot(t)
	s := NewAppService(rt)
	t.Cleanup(s.Close)
	return rt
}

// The loop of a coding task: look around, read, change, run. (task_output and task_stop, which collect or end a
// command left running, are added to the agent by the background-task middleware, not by the registry.)
var codingLoopTools = []string{
	"list_workspace_dir", "code_glob", "code_grep", "code_view", // look around and read
	"code_edit", "code_multiedit", "code_write", // change
	"execute_bash", // run
}

func TestTheCodingLoopIsOfferedOnTheFirstTurn(t *testing.T) {
	rt := bootWithFirstPartyPlugins(t)
	for _, p := range []agent.ModeProfile{agent.ModeAssistant, agent.ModeAppMatrix, agent.ModeReverse, agent.ModeAdmin} {
		for _, c := range []agent.ExecutionCanvas{agent.CanvasBalanced, agent.CanvasDeep} {
			got := agent.FirstTurnToolNames(rt.toolReg, agent.SessionMode{Profile: p, Canvas: c})
			for _, name := range codingLoopTools {
				if !slices.Contains(got, name) {
					t.Errorf("%s/%s: %s is not offered on the first turn (only found by searching, if at all)", p, c, name)
				}
			}
		}
	}
}

// The plan canvas only reads. Showing the command tool there would offer what policy refuses.
func TestThePlanCanvasOffersNoCommandToolOnTheFirstTurn(t *testing.T) {
	rt := bootWithFirstPartyPlugins(t)
	for _, p := range []agent.ModeProfile{agent.ModeAssistant, agent.ModeAppMatrix, agent.ModeReverse} {
		got := agent.FirstTurnToolNames(rt.toolReg, agent.SessionMode{Profile: p, Canvas: agent.CanvasFocused})
		for _, name := range []string{"execute_bash", "code_edit", "code_multiedit", "code_write"} {
			if slices.Contains(got, name) {
				t.Errorf("%s/focused: the read-only canvas is offered %s", p, name)
			}
		}
		if !slices.Contains(got, "code_view") {
			t.Errorf("%s/focused: the read-only canvas lost code_view", p)
		}
	}
}

// Everything the model is offered at the start is paid for on every call of a run, so the list must not grow
// without anyone noticing. The bound sits above today's size on purpose: it is a tripwire for one more plugin
// adding a dozen tools, not a target; raise it with a reason when a tool really belongs on the first turn.
func TestTheFirstTurnListStaysBounded(t *testing.T) {
	rt := bootWithFirstPartyPlugins(t)
	got := agent.FirstTurnToolNames(rt.toolReg, agent.SessionMode{Profile: agent.ModeAssistant, Canvas: agent.CanvasBalanced})
	const bound = 80
	if len(got) > bound {
		t.Errorf("%d tools are offered on the first turn of the default mode (bound %d): %v", len(got), bound, got)
	}
	t.Logf("%d tools on the first turn of assistant/balanced: %v", len(got), got)
}
