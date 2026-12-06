package armorbreak

import (
	"strings"
	"sync"
)

// SessionGrants records which sessions have approved armor-break in this process.
// Zero value is ready to use; grants are intentionally in-memory only.
type SessionGrants struct {
	mu     sync.RWMutex
	bySess map[string]struct{}
}

func NormalizeSession(sessionID string) string {
	return strings.TrimSpace(strings.TrimPrefix(sessionID, "agentic:"))
}

func (g *SessionGrants) Grant(sessionID string) {
	sessionID = NormalizeSession(sessionID)
	if sessionID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.bySess == nil {
		g.bySess = map[string]struct{}{}
	}
	g.bySess[sessionID] = struct{}{}
}

func (g *SessionGrants) Granted(sessionID string) bool {
	sessionID = NormalizeSession(sessionID)
	if sessionID == "" {
		return false
	}
	g.mu.RLock()
	defer g.mu.RUnlock()
	_, ok := g.bySess[sessionID]
	return ok
}

func (g *SessionGrants) Revoke(sessionID string) {
	sessionID = NormalizeSession(sessionID)
	if sessionID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.bySess, sessionID)
}
