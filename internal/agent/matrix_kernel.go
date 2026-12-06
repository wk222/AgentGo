package agent

import (
	"time"

	"agentgo/internal/config"
	"agentgo/internal/matrixcore"
)

// Matrix kernel wiring.
//
// The coordinator is a role: it reads an event, decides what to delegate and
// writes a summary. It does not decide whether it may run, how many generations
// of follow-ups its own output may start, or what gets recorded. Those belong to
// matrixcore, which holds no model and no editable surface, so the loop is
// bounded by something the loop cannot change.
//
// Admission happens once per capability event, in the bridge that receives it,
// and covers every tier (supervisor, compose, legacy). Bounding only the
// supervisor would let a refused event fall through to the tiers below it and
// run anyway.
//
// The kernel lives on the runtime, not in a package variable: two runtimes in one
// process (tests, an embedded CLI) must not share one gate's memory of what has
// already run.

// MatrixKernelConfig reads the kernel limits at call time, not at wiring time,
// so an operator changing an env var before starting the runtime is enough.
// The run and token caps are per chain; <= 0 means unlimited.
func MatrixKernelConfig() matrixcore.KernelConfig {
	secs := config.MatrixDedupSecs.Get()
	if secs <= 0 {
		secs = 600
	}
	return matrixcore.KernelConfig{
		MaxDepth:          config.MatrixMaxDepth.Get(),
		DedupWindow:       time.Duration(secs) * time.Second,
		MaxRunsPerChain:   config.MatrixMaxRunsPerChain.Get(),
		MaxTokensPerChain: config.MatrixMaxTokensPerChain.Get(),
	}
}

// MatrixEventOrigin is the origin of a capability event nobody in the matrix
// produced: depth 0, identity from its content.
func MatrixEventOrigin(evType, source, sessionID string, payload map[string]string) matrixcore.Origin {
	id := matrixcore.Identity(matrixcore.Event{
		Type: evType, Source: source, SessionID: sessionID, Payload: payload,
	})
	return matrixcore.Origin{EventID: id, RootID: id, Depth: 0}
}
