package agent

import "context"

// restore merges lists read back from storage into the in-memory ones.
func (d *sessionDenials) restore(saved map[string][]string) {
	for id, names := range saved {
		d.remember(id, names)
	}
}

// persistDenials writes names the session was newly started without, so a restart does not hand the tools back.
func (r *Runner) persistDenials(sessionID string, added []string) {
	if len(added) == 0 || r.sessStore == nil {
		return
	}
	_ = r.sessStore.AddDenials(context.Background(), sessionID, added)
}

// loadPersistedDenials restores every conversation's denied tools from the sessions DB.
func (r *Runner) loadPersistedDenials() {
	if r.sessStore == nil {
		return
	}
	if saved, err := r.sessStore.LoadDenials(context.Background()); err == nil {
		r.denials.restore(saved)
	}
}
