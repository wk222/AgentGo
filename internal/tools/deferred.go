package tools

import (
	"context"
	"strings"
	"sync"

	einotool "github.com/cloudwego/eino/components/tool"

	"agentgo/internal/config"
)

// A deferred tool is held behind tool_search: the first request names it (the reminder lists every searchable
// name) but does not carry its schema, and the model fetches the schema when a task needs the tool. A plugin
// declares its bulky tools this way (Spec.Deferred); AGENTGO_EAGER_TOOLS sends a plugin's tools on every request
// after all.
//
// A deferred tool is dynamic everywhere the registry splits tools, so tool_search finds it. The separate record
// exists for the agents that have no tool_search (the admin deep and plan-execute agents): nothing would offer
// them what is held behind it, so they are handed these tools up front (ToolsWithoutSearchForMode).
// deferredSet is one owner's tools held behind tool_search.
type deferredSet struct {
	mu     sync.RWMutex
	byName map[string]int64 // tool name -> generation of its declaration
	seq    int64
}

func newDeferredSet() *deferredSet {
	return &deferredSet{byName: map[string]int64{}}
}

// register records name as held behind tool_search. The returned func withdraws the record, and only
// the one this call made: a reload that declares the tool again before the old dispose runs keeps its record.
func (s *deferredSet) register(name string) (dispose func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	seq := s.seq
	s.byName[name] = seq
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.byName[name] == seq {
			delete(s.byName, name)
		}
	}
}

func (s *deferredSet) has(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.byName[name]
	return ok
}

func RegisterDeferredTool(name string) (dispose func()) {
	return defaultDeclarations.deferred.register(name)
}

// IsDeferredTool reports whether name is held behind tool_search by its plugin's declaration.
func IsDeferredTool(name string) bool {
	return defaultDeclarations.IsDeferred(name)
}

// eagerSource reports whether AGENTGO_EAGER_TOOLS asks for the Deferred tools of the plugin named source to be
// sent on every request: "all", or a comma list of plugin names (case and spaces do not matter).
func eagerSource(source string) bool {
	for _, part := range strings.Split(config.EagerTools.Get(), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.EqualFold(part, "all") || strings.EqualFold(part, source) {
			return true
		}
	}
	return false
}

func toolNameOf(t einotool.BaseTool) string { return toolName(context.Background(), t) }

// GetDeferredToolsForMode returns the tools held behind tool_search that the mode lets be searched for.
func (r *Registry) GetDeferredToolsForMode(allowDynamic func(string) bool) []einotool.BaseTool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var list []einotool.BaseTool
	for _, t := range r.sortedToolsLocked() {
		name := toolNameOf(t)
		if name == "" || r.decl.IsStatic(name) || !r.decl.IsDeferred(name) {
			continue
		}
		if allowDynamic != nil && !allowDynamic(name) {
			continue
		}
		list = append(list, t)
	}
	return list
}

// ToolsWithoutSearchForMode is ToolsForMode for an agent that has no tool_search: the tools the mode lists, plus
// the ones held behind tool_search elsewhere, because nothing else would offer them. A tool that was never
// deferred and is not static stays out, as it always did there.
func (r *Registry) ToolsWithoutSearchForMode(staticAllow map[string]bool, allowDynamic func(string) bool) []einotool.BaseTool {
	list := r.ToolsForMode(staticAllow, allowDynamic)
	have := make(map[string]bool, len(list))
	for _, t := range list {
		have[toolNameOf(t)] = true
	}
	for _, t := range r.GetDeferredToolsForMode(allowDynamic) {
		if name := toolNameOf(t); !have[name] {
			list = append(list, t)
		}
	}
	return list
}
