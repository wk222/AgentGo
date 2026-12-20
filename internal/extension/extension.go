// Package extension is the contract between AgentGo's kernel and its extensions
// (mods). The kernel knows only this contract: it never names a concrete
// extension, and an extension never imports the kernel's assembly. Concrete
// extensions live outside internal/ (see mods/) and register themselves here;
// the bridge assembles whatever is registered.
//
// Everything an extension says to the kernel is JSON-shaped (actions in,
// result maps out), so the same contract can later be carried by an
// out-of-process transport without changing extension code.
package extension

import (
	"context"
	"sync"

	"agentgo/internal/config"
)

// ConfigField declares one namespaced setting of an extension. The host reads
// AGENTGO_EXT_<ID>_<KEY> (upper-cased); extensions never create kernel flags.
type ConfigField struct {
	Key     string `json:"key"`
	Type    string `json:"type"` // "bool" | "string" | "secret"
	Default string `json:"default,omitempty"`
	Label   string `json:"label,omitempty"`
}

// Manifest is what an extension declares about itself: identity, which slots
// it fills, and which host capabilities it needs.
type Manifest struct {
	ID          string        `json:"id"`
	Label       string        `json:"label"`
	Summary     string        `json:"summary,omitempty"`
	Version     string        `json:"version,omitempty"`
	Contributes []string      `json:"contributes,omitempty"` // "settings-card" | "model-provider" | "tools"
	Permissions []string      `json:"permissions,omitempty"` // "network" | "bind-llm" | "read-llm" | "open-external" | "workspace-write" | "start-conversation"
	Config      []ConfigField `json:"config,omitempty"`
}

// ModelLimitsFunc reports a model's context window and output cap for a
// connection the extension owns. ok=false means "not mine / unknown".
type ModelLimitsFunc func(apiBase, model string) (window, maxOutput int, ok bool)

// Host is the whole surface the kernel offers an extension. It is deliberately
// small: data, configuration, model binding, and contribution channels.
type Host interface {
	// DataRoot is AgentGo's stable data directory; DataDir is this
	// extension's own folder under it (<DataRoot>/extensions/<id>).
	DataRoot() string
	DataDir() string
	// Config reads AGENTGO_EXT_<ID>_<KEY>; ConfigBool parses it as a boolean.
	Config(key, def string) string
	ConfigBool(key string, def bool) bool
	// BindLLM points AgentGo's model configuration at the extension's local
	// endpoint. CurrentLLM reports the active configuration for bind decisions.
	BindLLM(baseURL, apiKey, model string) error
	CurrentLLM() (apiBase string, keySet bool)
	// RegisterModelLimits and RegisterTool are contribution channels; both
	// are undone when the extension stops.
	RegisterModelLimits(fn ModelLimitsFunc)
	RegisterTool(name string, t any, mutating bool) error
	Logf(format string, args ...any)
}

// ProjectScoped is an optional host capability, like ReadLLM: extensions type-assert for it. ProjectOf is the project
// a tool call runs in (the project its conversation is bound to, else the open one), or "" when there is none, so an
// extension that keeps data of its own can keep it apart per project.
type ProjectScoped interface {
	ProjectOf(ctx context.Context) string
}

// ConversationStarter is an optional host capability, answered only for extensions whose manifest declares the
// "start-conversation" permission. StartConversation opens a new conversation that runs prompt in the background (the
// same as a scheduled job with no bound session) and returns the id of that run; ConversationStatus reports where that run is
// ("queued", "running", "completed", "failed", "cancelled", or "" when unknown), so an extension can avoid stacking
// runs on the same work and tell a finished run from a failed one.
type ConversationStarter interface {
	StartConversation(prompt string) (runID string, err error)
	ConversationStatus(runID string) string
}

// Extension is one mod. Start is called once when the app assembles; Call
// serves UI and agent-facing actions and must never return secrets (tokens,
// passwords, API keys) in its result. A result may carry "open_url", which
// the host opens in the system browser.
type Extension interface {
	Manifest() Manifest
	Start(ctx context.Context, host Host) error
	Call(ctx context.Context, action, payload string) map[string]any
	Stop()
}

var (
	mu       sync.Mutex
	registry []Extension
)

// Register adds an extension to the registry. Extensions call it from init();
// importing the extension package is what installs it (see the build-tagged
// manifest files in internal/bridge).
func Register(ext Extension) {
	if ext == nil || ext.Manifest().ID == "" {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	for _, e := range registry {
		if e.Manifest().ID == ext.Manifest().ID {
			return
		}
	}
	registry = append(registry, ext)
}

// All returns the registered extensions in registration order.
func All() []Extension {
	mu.Lock()
	defer mu.Unlock()
	return append([]Extension(nil), registry...)
}

// Find returns the registered extension with the given id, if any.
func Find(id string) (Extension, bool) {
	for _, e := range All() {
		if e.Manifest().ID == id {
			return e, true
		}
	}
	return nil, false
}

// EnvKey maps an extension id and config key to its environment variable.
// The namespace itself is declared in internal/config (single read point).
func EnvKey(id, key string) string { return config.ExtensionEnvName(id, key) }

// Enabled reports whether an extension may start. AGENTGO_EXT_<ID> set to
// 0/false/off/no disables it; anything else (including unset) enables it.
func Enabled(id string) bool { return config.ExtensionEnabled(id) }
