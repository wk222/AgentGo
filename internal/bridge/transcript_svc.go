package bridge

import (
	"path/filepath"

	"agentgo/internal/core"
)

// transcript returns the session transcript service (see core.Transcript).
func (s *AppService) transcript() *core.Transcript {
	return transcriptOf(s.rt)
}

// transcriptOf builds the transcript service for a runtime; persistence is
// disabled when the runtime has no session store.
func transcriptOf(rt *Runtime) *core.Transcript {
	if rt == nil || rt.Sessions() == nil {
		return core.NewTranscript(nil)
	}
	tr := core.NewTranscript(rt.Sessions())
	// Host lines (rollback notes, watchdog and background task notices) must
	// reach the conversation the model replays, not only the UI transcript.
	if runner := rt.AgentRunner(); runner != nil {
		tr.WithModelLog(runner)
	}
	if dir := rt.DataDir(); dir != "" {
		tr.WithArtifactDir(filepath.Join(dir, "attachments"))
	}
	return tr
}
