package agent

import (
	"context"
	"time"
)

// ExecutionCanvas mirrors PyBot focused | balanced | deep.
type ExecutionCanvas string

const (
	CanvasFocused  ExecutionCanvas = "focused"
	CanvasBalanced ExecutionCanvas = "balanced"
	CanvasDeep     ExecutionCanvas = "deep"
)

// CanvasPolicy encapsulates all runtime strategies and resource thresholds
// associated with an ExecutionCanvas, unifying limits across LLMs, tools, memory, and agents.
type CanvasPolicy struct {
	// Eino Middleware thresholds
	SummarizationTokens  int
	ReductionClearTokens int
	// MaxIterations is the number of model calls one run may make. It is not the number of tool calls: a reply
	// may ask for several at once, and a run that goes through an approval spends more. See the presets.
	MaxIterations int
	// ActiveTurns is how many of the latest turns the session keeps whole in what the model reads; older ones
	// are compacted. It is a field of its own so that the iteration budget can change without changing how much
	// history a canvas keeps.
	ActiveTurns          int
	DistillIntervalHours int

	// Timeout and budget strategies
	LLMTimeout           time.Duration
	ToolBudgetPerSession float64
	MaxConcurrentTools   int
	StuckLoopThreshold   int
	AgentDepth           int
	MemoryRecallTopK     int
	ContextTokenBudget   int

	// PlanTasks mounts the TaskCreate/Update task-list tools. Their schemas and
	// guidance add ~5k tokens to every model call's fixed prefix, so only the deep
	// canvas (long multi-step work) pays for them. See docs/spill-and-round-trips.md.
	PlanTasks bool
}

type canvasPolicyCtxKey struct{}

// CanvasPolicies maps each ExecutionCanvas to its preset policy (Single Source of Truth).
//
// The model-call budgets of the balanced and deep canvases (40 and 60) were 20 and 30. The coding task of the
// live evaluation - three bugs planted in a library of a hundred packages, each to be found, fixed and checked -
// took 7 to 28 model calls in 23 of 24 runs on three models (the 24th stopped after 5, see text_tool_call.go).
// Of the 18 runs made under the old budget, 4 used every one of the 20 calls: two of them with a bug still
// unfixed, the fix already named in the final message. The six runs made with a budget of 40 all ended on their
// own; the longest used 28. Six more, with 40 as the default, did too; the longest used 30. A run that does not
// need more does not use more: the budget only decides how far a long run may go before the person has to say
// "continue". AGENTGO_MAX_ITERATIONS replaces it for one process.
var CanvasPolicies = map[ExecutionCanvas]CanvasPolicy{
	CanvasFocused: {
		SummarizationTokens:  12_000,
		ReductionClearTokens: 80_000,
		MaxIterations:        6,
		ActiveTurns:          20,
		DistillIntervalHours: 48,
		LLMTimeout:           30 * time.Second,
		ToolBudgetPerSession: 5.0,
		MaxConcurrentTools:   1,
		StuckLoopThreshold:   3,
		AgentDepth:           1,
		MemoryRecallTopK:     3,
		ContextTokenBudget:   16_384,
	},
	CanvasBalanced: {
		SummarizationTokens:  24_000,
		ReductionClearTokens: 120_000,
		MaxIterations:        40,
		ActiveTurns:          30,
		DistillIntervalHours: 24,
		LLMTimeout:           60 * time.Second,
		ToolBudgetPerSession: 20.0,
		MaxConcurrentTools:   3,
		StuckLoopThreshold:   5,
		AgentDepth:           2,
		MemoryRecallTopK:     5,
		ContextTokenBudget:   32_768,
	},
	CanvasDeep: {
		SummarizationTokens:  48_000,
		ReductionClearTokens: 160_000,
		MaxIterations:        60,
		ActiveTurns:          40,
		DistillIntervalHours: 6,
		LLMTimeout:           120 * time.Second,
		ToolBudgetPerSession: 100.0,
		MaxConcurrentTools:   5,
		StuckLoopThreshold:   8,
		AgentDepth:           4,
		MemoryRecallTopK:     10,
		ContextTokenBudget:   65_536,
		PlanTasks:            true,
	},
}

// CanvasPolicyFor returns the policy associated with the given ExecutionCanvas.
func CanvasPolicyFor(c ExecutionCanvas) CanvasPolicy {
	normalized := CanvasBalanced
	if c == CanvasFocused || c == CanvasDeep {
		normalized = c
	}
	return CanvasPolicies[normalized]
}

// WithCanvasPolicy injects a CanvasPolicy into the context.
func WithCanvasPolicy(ctx context.Context, p CanvasPolicy) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, canvasPolicyCtxKey{}, p)
}

// CanvasPolicyFromContext extracts a CanvasPolicy from the context, falling back to SessionMode Canvas, then Balanced.
func CanvasPolicyFromContext(ctx context.Context) CanvasPolicy {
	if ctx == nil {
		return CanvasPolicyFor(CanvasBalanced)
	}
	if p, ok := ctx.Value(canvasPolicyCtxKey{}).(CanvasPolicy); ok {
		return constrainPolicyToModel(ctx, p)
	}
	sm := SessionModeFromContext(ctx)
	if sm.Canvas != "" {
		return constrainPolicyToModel(ctx, CanvasPolicyFor(sm.Canvas))
	}
	return constrainPolicyToModel(ctx, CanvasPolicyFor(CanvasBalanced))
}
