package tools

import (
	"context"
	"testing"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
)

// A bulky tool is held behind tool_search: the first request names it but does not carry its schema. The
// plugins that ship such tools declare them Deferred; AGENTGO_EAGER_TOOLS puts a plugin's tools back on every
// request (a provider with a prompt cache pays for the schema once; an A/B run needs both settings without a
// rebuild).

func deferredTestTool(t *testing.T, name string) einotool.BaseTool {
	t.Helper()
	tl, err := utils.InferTool(name, "test tool "+name, func(_ context.Context, _ struct{}) (string, error) { return "ok", nil })
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

func toolNames(t *testing.T, list []einotool.BaseTool) map[string]bool {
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

func TestADeferredToolIsHeldBehindSearchUnlessItsPluginIsEager(t *testing.T) {
	cases := []struct {
		eager  string
		source string
		static bool
	}{
		{"", "zz-pack", false},
		{"other-pack", "zz-pack", false},
		{"zz-pack", "zz-pack", true},
		{"Other, ZZ-Pack ", "zz-pack", true}, // a comma list; case and spaces do not matter
		{"all", "zz-pack", true},
	}
	for i, c := range cases {
		t.Setenv("AGENTGO_EAGER_TOOLS", c.eager)
		name := "zz_deferred_tool"
		dispose := Declare(Spec{Name: name, Source: c.source, Deferred: true, Mutating: true})
		if got := IsStaticTool(name); got != c.static {
			t.Errorf("case %d (%q for %s): static = %v, want %v", i, c.eager, c.source, got, c.static)
		}
		if got := IsDeferredTool(name); got == c.static {
			t.Errorf("case %d (%q for %s): deferred = %v, want %v", i, c.eager, c.source, got, !c.static)
		}
		dispose()
		if IsStaticTool(name) || IsDeferredTool(name) {
			t.Errorf("case %d: the declaration outlived its dispose", i)
		}
	}
}

func TestAStaticToolStaysStaticWhateverEagerSays(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "")
	defer Declare(Spec{Name: "zz_always_tool", Source: "zz-pack", Static: true, Deferred: true})()
	if !IsStaticTool("zz_always_tool") || IsDeferredTool("zz_always_tool") {
		t.Fatal("Static is a promise to show the tool on every request")
	}
}

// An agent that has no tool_search (the admin deep and plan-execute agents) cannot fetch what is held behind it,
// so it is handed those tools up front; the chat agent, which has tool_search, is not.
func TestAnAgentWithoutSearchIsHandedTheDeferredTools(t *testing.T) {
	t.Setenv("AGENTGO_EAGER_TOOLS", "")
	r := NewRegistry()
	defer Declare(Spec{Name: "zz_core_tool", Source: "zz-pack", Static: true})()
	defer Declare(Spec{Name: "zz_bulky_tool", Source: "zz-pack", Deferred: true})()
	defer Declare(Spec{Name: "zz_found_tool", Source: "zz-pack"})()
	for _, n := range []string{"zz_core_tool", "zz_bulky_tool", "zz_found_tool"} {
		r.AddTool(deferredTestTool(t, n))
	}

	withSearch := toolNames(t, r.ToolsForMode(nil, nil))
	if !withSearch["zz_core_tool"] || withSearch["zz_bulky_tool"] || withSearch["zz_found_tool"] {
		t.Errorf("an agent with tool_search starts from the static tools only: %v", withSearch)
	}
	without := toolNames(t, r.ToolsWithoutSearchForMode(nil, nil))
	if !without["zz_core_tool"] || !without["zz_bulky_tool"] {
		t.Errorf("an agent without tool_search must be given the deferred tools: %v", without)
	}
	if without["zz_found_tool"] {
		t.Errorf("a tool that was never deferred stays out of the list, as it always did: %v", without)
	}
	denied := toolNames(t, r.ToolsWithoutSearchForMode(nil, func(n string) bool { return n != "zz_bulky_tool" }))
	if denied["zz_bulky_tool"] {
		t.Errorf("the mode's filter still applies to the deferred tools: %v", denied)
	}
}
