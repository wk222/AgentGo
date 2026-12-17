package agent

import "sync"

// sessionModeBook holds the default session mode and each conversation's own override. The zero
// value is ready to use, so a Runner built as a struct literal needs no construction.
type sessionModeBook struct {
	mu         sync.RWMutex
	defaultOne SessionMode
	perSession map[string]SessionMode
}

func newSessionModeBook(def SessionMode) sessionModeBook {
	return sessionModeBook{defaultOne: def, perSession: map[string]SessionMode{}}
}

func (b *sessionModeBook) setDefault(m SessionMode) {
	b.mu.Lock()
	b.defaultOne = m
	b.mu.Unlock()
}

func (b *sessionModeBook) getDefault() SessionMode {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.defaultOne
}

func (b *sessionModeBook) set(sessionID string, m SessionMode) {
	b.mu.Lock()
	if b.perSession == nil {
		b.perSession = map[string]SessionMode{}
	}
	b.perSession[sessionID] = m
	b.mu.Unlock()
}

func (b *sessionModeBook) clear(sessionID string) {
	b.mu.Lock()
	delete(b.perSession, sessionID)
	b.mu.Unlock()
}

func (b *sessionModeBook) get(sessionID string) (SessionMode, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	m, ok := b.perSession[sessionID]
	return m, ok
}

// restore applies modes read back from storage; def is only applied when hasDefault is true.
func (b *sessionModeBook) restore(def SessionMode, hasDefault bool, perSession map[string]SessionMode) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if hasDefault {
		b.defaultOne = def
	}
	if b.perSession == nil {
		b.perSession = map[string]SessionMode{}
	}
	for id, m := range perSession {
		b.perSession[id] = m
	}
}
