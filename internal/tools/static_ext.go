package tools

import "sync"

// RegisterStaticTool marks name as always-visible in the process-wide set.
// mutating tools are withheld from read-only (focused) modes. The returned func
// withdraws the mark.
func RegisterStaticTool(name string, mutating bool) (dispose func()) {
	return defaultDeclarations.static.register(name, mutating)
}

// PluginStaticTools returns a copy of name -> mutating for plugin-declared static tools.
func PluginStaticTools() map[string]bool {
	return defaultDeclarations.PluginStatic()
}

// staticSet is one owner's always-visible plugin tools: name -> mutating.
type staticSet struct {
	mu     sync.RWMutex
	byName map[string]bool
	gen    map[string]int64
	seq    int64
}

func newStaticSet() *staticSet {
	return &staticSet{byName: map[string]bool{}, gen: map[string]int64{}}
}

// register marks name as always-visible. mutating tools are withheld from
// read-only (focused) modes. The returned func withdraws the mark, unless a later
// registration of the same name replaced it.
func (s *staticSet) register(name string, mutating bool) (dispose func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	seq := s.seq
	s.byName[name] = mutating
	s.gen[name] = seq
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.gen[name] == seq {
			delete(s.byName, name)
			delete(s.gen, name)
		}
	}
}

func (s *staticSet) all() map[string]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]bool, len(s.byName))
	for k, v := range s.byName {
		out[k] = v
	}
	return out
}

func (s *staticSet) has(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.byName[name]
	return ok
}
