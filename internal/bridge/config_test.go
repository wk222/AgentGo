package bridge

import "testing"

func TestAgentSettingsInfersEffectiveProvider(t *testing.T) {
	cfg := LLMConfig{APIBase: "https://api.deepseek.com/v1"}
	if got := cfg.agentSettings().Provider; got != "deepseek" {
		t.Fatalf("provider=%q", got)
	}
	cfg.Provider = "corp-relay"
	if got := cfg.agentSettings().Provider; got != "corp-relay" {
		t.Fatalf("explicit provider=%q", got)
	}
}
