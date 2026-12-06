package studio

import (
	"testing"

	"agentgo/internal/plugin"
	"agentgo/internal/workflow"
)

func TestMuseSizeUsesPixelsForNineSixteen(t *testing.T) {
	if got := museSize("9:16"); got != "720x1280" {
		t.Errorf("9:16 -> %q", got)
	}
	if got := museSize("1:1"); got != "1:1" {
		t.Errorf("unmeasured ratios pass through, got %q", got)
	}
}

// The studio nodes exist exactly while the plugin runs, and the plugin can be stopped and started again.
func TestPluginContributesAndWithdrawsNodes(t *testing.T) {
	h := plugin.NewHost(plugin.Hooks{})
	if err := h.Register(Plugin(Deps{Cfg: testCfg(t)})); err != nil {
		t.Fatal(err)
	}
	if err := h.Start(); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.Status("studio"); st.State != plugin.StateRunning {
		t.Fatalf("plugin state = %s (%s)", st.State, st.Error)
	}
	if _, err := workflow.RegisterNodeExecutor(NodeVideo, nodeFunc(nil)); err == nil {
		t.Fatal("the studio node type should be taken while the plugin runs")
	}
	if err := h.Stop("studio"); err != nil {
		t.Fatal(err)
	}
	dispose, err := workflow.RegisterNodeExecutor(NodeVideo, nodeFunc(nil))
	if err != nil {
		t.Fatalf("the node type must be free after the plugin stops: %v", err)
	}
	dispose()
	if err := h.Reload("studio"); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if st, _ := h.Status("studio"); st.State != plugin.StateRunning {
		t.Fatalf("after reload: %s (%s)", st.State, st.Error)
	}
	_ = h.Shutdown()
}
