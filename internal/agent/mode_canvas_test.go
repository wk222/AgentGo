package agent

import "testing"

func TestCanvasEinoTriggers(t *testing.T) {
	if CanvasPolicies[CanvasFocused].SummarizationTokens >= CanvasPolicies[CanvasDeep].SummarizationTokens {
		t.Fatal("focused should summarize earlier than deep")
	}
	m := SessionMode{Canvas: CanvasFocused}
	if m.SummarizationTokenTrigger() != 12_000 {
		t.Fatalf("got %d", m.SummarizationTokenTrigger())
	}
	if m.MaxIterations() != 6 {
		t.Fatalf("iterations=%d", m.MaxIterations())
	}
}

// A run's model-call budget is the canvas's unless AGENTGO_MAX_ITERATIONS says otherwise; a value that is not a
// positive number leaves the canvas in charge.
func TestTheModelCallBudgetCanBeSetByTheEnvironment(t *testing.T) {
	m := SessionMode{Profile: ModeAssistant, Canvas: CanvasBalanced}
	if got := m.MaxIterations(); got != CanvasPolicies[CanvasBalanced].MaxIterations {
		t.Fatalf("without the variable the budget is %d, the canvas says %d", got, CanvasPolicies[CanvasBalanced].MaxIterations)
	}
	t.Setenv("AGENTGO_MAX_ITERATIONS", "45")
	if got := m.MaxIterations(); got != 45 {
		t.Fatalf("AGENTGO_MAX_ITERATIONS=45 gives a budget of %d", got)
	}
	for _, v := range []string{"0", "-3", "many", ""} {
		t.Setenv("AGENTGO_MAX_ITERATIONS", v)
		if got := m.MaxIterations(); got != CanvasPolicies[CanvasBalanced].MaxIterations {
			t.Errorf("AGENTGO_MAX_ITERATIONS=%q gives a budget of %d, want the canvas's %d", v, got, CanvasPolicies[CanvasBalanced].MaxIterations)
		}
	}
}
