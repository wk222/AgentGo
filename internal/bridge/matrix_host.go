package bridge

import (
	"context"
	"sync"

	"agentgo/internal/agent"
	"agentgo/internal/apps"
	"agentgo/internal/capability"
	"agentgo/internal/core"
	"agentgo/internal/matrixcore"
)

// matrixHost is the matrix (capability-bus follow-up) subsystem: its own state plus the narrow view
// of the runtime it needs (deps). Runtime embeds it. deps must be bound (Runtime.bindHosts).
type matrixHost struct {
	deps matrixDeps

	// matrixKernel bounds and records capability-bus follow-ups. Built on first use; nil means
	// this runtime never wired it (tests, CLI).
	matrixKernel     *matrixcore.Kernel
	matrixKernelOnce sync.Once
}

// matrixDeps is everything the matrix subsystem reads from the rest of the runtime.
type matrixDeps interface {
	DataDir() string
	AgentRunner() *agent.Runner
	CapabilityBus() *capability.Bus
	LLMConfig() LLMConfig
	AgentLLMSettings() agent.LLMSettings
	InvokeInnerApp(ctx context.Context, name, input, capability, action, payloadJSON string) apps.InvokeResult
	RouteAttention(ev AttentionEvent)
	Pending() *core.PendingStore
	WorkflowExec() func(ctx context.Context, workflowID, input string) (string, error)
}

// dep returns the bound runtime view and fails loudly when the Runtime was assembled without it.
func (h *matrixHost) dep() matrixDeps {
	if h.deps == nil {
		panic("bridge: matrix subsystem used before Runtime.bindHosts")
	}
	return h.deps
}
