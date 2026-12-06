package agent

import "sync"

// GateObservers let the host record that the completion gate caught an
// unfinished answer, without the agent package importing the host.
//
// The gate is one of the few places in the runtime that knows an answer was
// wrong before a person had to say so. That makes it a strong signal for
// anything that learns from corrections — but the gate lives here, holds no
// runtime, and must stay usable in a test with nothing wired. A callback is
// the smallest thing that keeps both true.
//
// Callbacks run synchronously inside the model-turn middleware, so an observer
// must not block: record and return.

type GateObserver func(sessionID, kind, evidence string)

var (
	gateObsMu    sync.RWMutex
	gateObserver GateObserver
)

// SetGateObserver installs the callback. Passing nil removes it.
func SetGateObserver(fn GateObserver) {
	gateObsMu.Lock()
	defer gateObsMu.Unlock()
	gateObserver = fn
}

// observeGate reports a fired gate to whoever is listening. A nil observer is
// the normal case (the feature is off) and costs one read lock.
func observeGate(sessionID, kind, evidence string) {
	gateObsMu.RLock()
	fn := gateObserver
	gateObsMu.RUnlock()
	if fn != nil {
		fn(sessionID, kind, evidence)
	}
}
