package bridge

import (
	"testing"

	"agentgo/internal/plugin"
)

// The registry the agent's tool node calls must be the summarizing wrapper, not the bare browser tool.
func TestBrowserToolsInRegistryAreWrappedForSummary(t *testing.T) {
	t.Setenv("AGENTGO_BROWSER_PATH", anyExecutable(t))
	t.Setenv("AGENTGO_BROWSER_CONTROL", "")
	s, reg, _ := newCodetoolsService(t, t.TempDir())
	if pluginState(t, s, "browsercontrol") != plugin.StateRunning {
		t.Fatalf("plugins = %+v", s.ListPlugins())
	}
	for name := range browserTools {
		got, ok := reg.Get(name)
		if !ok {
			t.Fatalf("%s missing from the registry", name)
		}
		if _, wrapped := got.(*summarizingBrowserTool); !wrapped {
			t.Errorf("%s in the registry = %T, want the summarizing wrapper", name, got)
		}
	}
}
