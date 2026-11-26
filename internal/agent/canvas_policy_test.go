package agent

import (
	"context"
	"testing"
	"time"
)

func TestCanvasPolicyPresets(t *testing.T) {
	focused := CanvasPolicyFor(CanvasFocused)
	if focused.MaxIterations != 6 {
		t.Errorf("expected MaxIterations = 6 for focused, got %d", focused.MaxIterations)
	}
	if focused.LLMTimeout != 30*time.Second {
		t.Errorf("expected LLMTimeout = 30s, got %v", focused.LLMTimeout)
	}

	balanced := CanvasPolicyFor(CanvasBalanced)
	if balanced.MaxIterations != 40 {
		t.Errorf("expected MaxIterations = 40 for balanced, got %d", balanced.MaxIterations)
	}

	deep := CanvasPolicyFor(CanvasDeep)
	if deep.MaxIterations != 60 {
		t.Errorf("expected MaxIterations = 60 for deep, got %d", deep.MaxIterations)
	}
	if deep.AgentDepth != 4 {
		t.Errorf("expected AgentDepth = 4, got %d", deep.AgentDepth)
	}
}

// The task-list tools cost ~5k tokens on every model call; only deep pays for them.
func TestPlanTasksOnlyForDeepCanvas(t *testing.T) {
	for c, want := range map[ExecutionCanvas]bool{
		CanvasFocused: false, CanvasBalanced: false, CanvasDeep: true,
	} {
		if got := CanvasPolicyFor(c).PlanTasks; got != want {
			t.Errorf("canvas %s: PlanTasks = %v, want %v", c, got, want)
		}
	}
}

func TestContextCanvasPolicy(t *testing.T) {
	ctx := context.Background()

	// Default fallback
	pDefault := CanvasPolicyFromContext(ctx)
	if pDefault.MaxIterations != 40 {
		t.Errorf("expected default MaxIterations = 40, got %d", pDefault.MaxIterations)
	}

	// Manual injection
	custom := CanvasPolicy{MaxIterations: 42, AgentDepth: 99}
	ctxCustom := WithCanvasPolicy(ctx, custom)

	pCustom := CanvasPolicyFromContext(ctxCustom)
	if pCustom.MaxIterations != 42 || pCustom.AgentDepth != 99 {
		t.Errorf("expected custom policy values 42 and 99, got %d and %d", pCustom.MaxIterations, pCustom.AgentDepth)
	}

	// Mode-based fallback
	modeCtx := WithSessionMode(ctx, SessionMode{Profile: ModeAdmin, Canvas: CanvasDeep})
	pMode := CanvasPolicyFromContext(modeCtx)
	if pMode.MaxIterations != 60 || pMode.AgentDepth != 4 {
		t.Errorf("expected deep policy from session mode, got iterations=%d, depth=%d", pMode.MaxIterations, pMode.AgentDepth)
	}
}

// How much history a canvas keeps whole is its own setting. The model-call budget went from 20 to 40 for the
// balanced canvas; the 30 turns it keeps did not change with it.
func TestHistoryKeptDoesNotFollowTheIterationBudget(t *testing.T) {
	for canvas, want := range map[ExecutionCanvas]int{CanvasFocused: 20, CanvasBalanced: 30, CanvasDeep: 40} {
		ctx := WithCanvasPolicy(context.Background(), CanvasPolicyFor(canvas))
		if got := maxActiveTurnsFor(ctx); got != want {
			t.Errorf("%s keeps %d turns, want %d", canvas, got, want)
		}
		// the same canvas under any model-call budget keeps the same history
		p := CanvasPolicyFor(canvas)
		p.MaxIterations = 7
		if got := maxActiveTurnsFor(WithCanvasPolicy(context.Background(), p)); got != want {
			t.Errorf("%s with a budget of 7 keeps %d turns, want %d", canvas, got, want)
		}
		p.MaxIterations = 100
		if got := maxActiveTurnsFor(WithCanvasPolicy(context.Background(), p)); got != want {
			t.Errorf("%s with a budget of 100 keeps %d turns, want %d", canvas, got, want)
		}
	}
	// A policy written by hand, without the setting, follows its budget as it always did.
	for iterations, want := range map[int]int{6: 20, 20: 30, 25: 30, 26: 40, 60: 40} {
		ctx := WithCanvasPolicy(context.Background(), CanvasPolicy{MaxIterations: iterations})
		if got := maxActiveTurnsFor(ctx); got != want {
			t.Errorf("a hand-made policy with %d iterations keeps %d turns, want %d", iterations, got, want)
		}
	}
}
