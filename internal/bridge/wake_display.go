package bridge

import (
	"context"

	"agentgo/internal/engine"
)

// A wake-up turn runs on the task hub, outside the run the screen follows, so its answer reached the stored
// conversation but not an open window until the page was reloaded. This sends the answer to the screen the way a
// result written back into a conversation is sent (resumed, then done with the message), so it shows at once.
func (r *Runtime) showWakeAnswer(sessionID, answer string) {
	if sessionID == "" || answer == "" {
		return
	}
	live, finish := r.appService().subagentRun(context.Background(), sessionID)
	live.Status("resumed", nil)
	finish(engine.RunResult{
		Messages:  []engine.Message{{Role: "assistant", Type: "text", Content: answer}},
		DoneExtra: map[string]any{"resume": true},
	})
}
