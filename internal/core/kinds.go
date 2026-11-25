package core

import (
	"context"
	"fmt"
	"sync"

	"agentgo/internal/agent"
	"agentgo/internal/governance"
)

// A paused run used to be classified by whatever happened to be in ToolName, and the
// resume path compared that name with string literals. That worked while every pause came
// from a tool, and broke down for the two pauses that are not tool calls at all: a matrix
// decision and armor-break's "start the continuation?" question. The armor-break one was
// encoded as a fake tool name, so two files had to recognize the name and treat it
// specially, and any new non-tool pause would need a third.
//
// ResumeKind is that classification given its own field and its own registry. A kind says
// how a pause resumes; it needs no tool name, and a plugin can contribute one.

// Resumer handles one kind of paused run.
type Resumer interface {
	// Kind is the value stored in PendingRun.ResumeKind.
	Kind() string
	// NeedsCheckpoint reports whether resuming needs the agent's checkpoint. A kind that
	// starts a fresh run returns false, so recovery does not read a missing checkpoint as
	// "this can never be resumed".
	NeedsCheckpoint() bool
	// Resume continues the paused run. resume carries the person's decision.
	Resume(ctx context.Context, pr PendingRun, resume *governance.ResumePayload) (*agent.RunResult, error)
}

var (
	resumersMu sync.RWMutex
	resumers   = map[string]Resumer{}
)

// RegisterResumer makes a kind resumable.
//
// Registering the same kind twice is an error rather than a silent replacement: two
// implementations of one kind means one of them will never run, and which one wins would
// depend on registration order.
func RegisterResumer(r Resumer) error {
	if r == nil {
		return fmt.Errorf("core: nil resumer")
	}
	kind := r.Kind()
	if kind == "" {
		// The empty kind is the desktop chat default. A plugin that registers it would
		// take over every ordinary resume, which is never what it means to do.
		return fmt.Errorf("core: the empty kind is reserved for desktop chat")
	}
	resumersMu.Lock()
	defer resumersMu.Unlock()
	if _, exists := resumers[kind]; exists {
		return fmt.Errorf("core: kind %q is already registered", kind)
	}
	resumers[kind] = r
	return nil
}

// ResumerFor returns the handler for a kind. The empty kind (desktop chat) has no
// registered handler: the bridge resumes it directly, because unlike a contributed kind it
// is the ordinary path and needs no indirection.
func ResumerFor(kind string) (Resumer, bool) {
	resumersMu.RLock()
	defer resumersMu.RUnlock()
	r, ok := resumers[kind]
	return r, ok
}

// NeedsCheckpointFor reports whether resuming a kind requires the agent's checkpoint.
//
// An unknown kind is assumed to need one. That is the conservative answer: a missing
// checkpoint then reads as "cannot be resumed" instead of silently starting a fresh run,
// which would run the tool again without the conversation that asked for it.
func NeedsCheckpointFor(kind string) bool {
	if kind == "" {
		return true
	}
	if r, ok := ResumerFor(kind); ok {
		return r.NeedsCheckpoint()
	}
	return true
}

// UnregisterResumer removes a kind, for a plugin that is being stopped. It returns
// whether anything was removed. The empty kind can never be removed.
func UnregisterResumer(kind string) bool {
	if kind == "" {
		return false
	}
	resumersMu.Lock()
	defer resumersMu.Unlock()
	if _, ok := resumers[kind]; !ok {
		return false
	}
	delete(resumers, kind)
	return true
}

// RegisteredKinds lists the contributed kinds, for a status view. The empty kind is not
// listed: it is always available and is not a contribution.
func RegisteredKinds() []string {
	resumersMu.RLock()
	defer resumersMu.RUnlock()
	out := make([]string, 0, len(resumers))
	for kind := range resumers {
		out = append(out, kind)
	}
	return out
}
