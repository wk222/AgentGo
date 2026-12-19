package bridge

import "testing"

// governance.max_calls_per_tool in config.json replaces the preset's per-run cap on one tool,
// survives a save and a cold reload, and leaves the preset alone when unset.
func TestMaxCallsPerToolComesFromTheConfig(t *testing.T) {
	rt := boot(t)
	preset := rt.buildGovernancePolicyLocked().Control.MaxCallsPerTool
	if preset <= 0 {
		t.Fatalf("the preset should cap calls, got %d", preset)
	}

	if err := saveAppConfig(rt.dataDir, rt.llm, GovernanceConfig{ControlMode: "open", MaxCallsPerTool: 120}, WorkspaceConfig{Root: rt.workspace}); err != nil {
		t.Fatalf("saveAppConfig: %v", err)
	}
	_, loaded, _ := loadAppConfig(rt.dataDir)
	if loaded.MaxCallsPerTool != 120 {
		t.Fatalf("loaded max_calls_per_tool = %d, want 120", loaded.MaxCallsPerTool)
	}

	rt.governanceCfg = loaded
	if got := rt.buildGovernancePolicyLocked().Control.MaxCallsPerTool; got != 120 {
		t.Fatalf("policy cap = %d, want 120", got)
	}

	rt.governanceCfg.MaxCallsPerTool = 0
	if got := rt.buildGovernancePolicyLocked().Control.MaxCallsPerTool; got == 120 {
		t.Fatalf("an unset cap should fall back to the preset, got %d", got)
	}
}
