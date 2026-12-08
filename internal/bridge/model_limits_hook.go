package bridge

import (
	"sync"

	"agentgo/internal/extension"
)

// modelLimitResolvers let optional plugins fill in a model's context window and
// output limit for connections they own. The host never guesses model specs: a
// resolver that does not recognise the connection must return cfg unchanged.
// Registration happens in init(), so a build without such plugins has none.
var modelLimitResolvers []func(rt *Runtime, cfg LLMConfig) LLMConfig

// extensionModelLimits is the same idea for extensions (internal/extension):
// they register while running and unregister when they stop.
type extensionLimitsEntry struct {
	id int
	fn extension.ModelLimitsFunc
}

var extensionModelLimits struct {
	mu    sync.Mutex
	next  int
	funcs []extensionLimitsEntry
}

func registerExtensionModelLimits(fn extension.ModelLimitsFunc) func() {
	extensionModelLimits.mu.Lock()
	extensionModelLimits.next++
	id := extensionModelLimits.next
	extensionModelLimits.funcs = append(extensionModelLimits.funcs, extensionLimitsEntry{id, fn})
	extensionModelLimits.mu.Unlock()
	return func() {
		extensionModelLimits.mu.Lock()
		defer extensionModelLimits.mu.Unlock()
		for i, e := range extensionModelLimits.funcs {
			if e.id == id {
				extensionModelLimits.funcs = append(extensionModelLimits.funcs[:i], extensionModelLimits.funcs[i+1:]...)
				return
			}
		}
	}
}

func (rt *Runtime) resolveModelLimits(cfg LLMConfig) LLMConfig {
	for _, resolve := range modelLimitResolvers {
		cfg = resolve(rt, cfg)
	}
	extensionModelLimits.mu.Lock()
	entries := append([]extensionLimitsEntry(nil), extensionModelLimits.funcs...)
	extensionModelLimits.mu.Unlock()
	for _, e := range entries {
		fn := e.fn
		if window, output, ok := fn(cfg.APIBase, cfg.Model); ok && window > 0 {
			cfg.ContextWindow, cfg.MaxOutputTokens = window, output
		}
	}
	return cfg
}
