package bridge

import (
	"context"
	"sync"
	"sync/atomic"

	"agentgo/internal/proactive"
	"agentgo/internal/workspace"
)

// proactiveHost is the state only the proactive subsystem touches. Runtime embeds it, so the
// fields stay reachable as rt.proactive, rt.observerMu and so on.
type proactiveHost struct {
	// proactive collects the corrections this runtime already records and, in shadow mode, turns
	// repeats into candidates. Nil when the feature is off.
	proactive          *proactiveLoop
	proactiveOnce      sync.Once
	proactiveMu        sync.RWMutex
	onProactiveUpdated func()
	proactiveForks     *workspace.ForkRegistry
	proactiveForksOnce sync.Once
	worldEngine        *proactive.WorldEngine
	worldOnce          sync.Once
	userModel          *proactive.UserModelStore
	userModelOnce      sync.Once
	observerMu         sync.Mutex
	observerStop       context.CancelFunc
	observerRunning    atomic.Bool
}
