package bridge

import (
	"agentgo/internal/core"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/adrg/xdg"

	"agentgo/internal/agent"
	"agentgo/internal/applog"
	"agentgo/internal/capability"
	"agentgo/internal/config"
	"agentgo/internal/engine"
	"agentgo/internal/governance"
	"agentgo/internal/pathgrant"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

// The runtime is assembled by the plugin host. NewRuntime only decides where
// the data lives, reads configuration, registers the runtime plugins
// (runtime_plugins_*.go) and starts them. Each plugin builds one service,
// publishes it under a name, and hands every goroutine, listener and handle it
// starts to its Scope, so that Close can release all of it, dependents first.
//
// Runtime stays the bridge's composition object: plugins also store what they
// build in its fields, which the many existing call sites read. New code gets
// its dependencies from the host (plugin.Use) instead.

// Service names published by the runtime plugins.
const (
	svcModel       = "model"       // ModelSource
	svcDB          = "db"          // *sql.DB, the shared SQLite database
	svcMemory      = "memory"      // memory.Engine
	svcSessions    = "sessions"    // *sessions.Store
	svcProjects    = "projects"    // *projects.Store
	svcApprovals   = "approvals"   // *governance.ApprovalQueue
	svcCheckpoints = "checkpoints" // *checkpoint.SQLiteStore
	svcWorkspace   = "workspace"   // *workspace.ContextMiddleware
	svcWorkflow    = "workflow"    // *workflow.Store
	svcAgent       = "agent"       // *agent.Runner
	svcApps        = "apps"        // *apps.Store
	svcToolset     = "toolset"     // bool: the built-in tools are registered
	svcTaskHub     = "taskhub"     // *taskhub.Hub
	svcIDE         = "ide"         // bool: process supervision, file system, terminals
	svcChunker     = "chunker"     // *docchunk.Service: adaptive document chunker (provided only when AGENTGO_DOCCHUNK is on)
)

// pluginsDisabledEnv lists plugins to keep from starting, comma separated.
// config.json can do the same with {"plugins": {"disabled": [...]}}.

// DefaultDataDir is the user's AgentGo data directory. Surfaces that look for a
// running host (see internal/hostlink) need it before they have a Runtime.
// A product built on the engine can move it with SetDataDir.
func DefaultDataDir() string {
	if dir := dataDirOverride(); dir != "" {
		return dir
	}
	p, err := xdg.DataFile("agentgo")
	if err != nil {
		return filepath.Join(".", "data")
	}
	return filepath.Dir(p)
}

// NewRuntime assembles the runtime in the user's data directory.
func NewRuntime() (*Runtime, error) {
	dataDir := DefaultDataDir()
	if err := loadMemorySettings(dataDir); err != nil {
		log.Printf("[memory] saved settings ignored: %v", err)
	}
	if err := loadBrowserSettings(dataDir); err != nil {
		log.Printf("[browser] saved settings ignored: %v", err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	if err := applog.Init(dataDir); err != nil {
		log.Printf("[agentgo] file log disabled: %v", err)
	}
	if err := applog.InitCrash(dataDir); err != nil {
		log.Printf("[agentgo] crash capture disabled: %v", err)
	}
	applyShellLimits()
	return newRuntimeAt(dataDir)
}

// newRuntimeAt assembles a runtime whose database and files live in dataDir.
// It does not touch process-wide logging, so tests can run it in a temp dir.
// ModelSource is how everything that talks to a model learns which one and with
// what credentials. The "model" plugin provides it; a different implementation
// (another provider, a router, a test double) can replace that plugin and the
// consumers do not change, because they ask the host for the service by name.
type ModelSource interface {
	LLM() LLMConfig
}

// configModel is the default ModelSource: the model configured in config.json
// and changed through the settings screen.
type configModel struct{ rt *Runtime }

func (m configModel) LLM() LLMConfig {
	m.rt.mu.RLock()
	cfg := m.rt.llm
	m.rt.mu.RUnlock()
	return m.rt.resolveModelLimits(cfg)
}

// llmSettingsFrom adapts a ModelSource to the form the agent code takes. It
// reads the source on every call, so a changed configuration applies at once.
func llmSettingsFrom(src ModelSource) func() agent.LLMSettings {
	return func() agent.LLMSettings {
		c := src.LLM()
		return c.agentSettings()
	}
}

func newRuntimeAt(dataDir string) (*Runtime, error) {
	return newRuntimeWith(dataDir, nil)
}

// newRuntimeWith is newRuntimeAt that lets the caller change the plugin list
// first: swap an implementation, add a probe. Production passes nil.
func newRuntimeWith(dataDir string, adjust func([]plugin.Plugin) []plugin.Plugin) (*Runtime, error) {
	pathgrant.Default.Protect(dataDir) // holds the API key: never offered for the agent to open
	grants := governance.NewGrants()
	grants.SetPatternRulesFile(filepath.Join(dataDir, "permission_rules.json"))
	// Remember folder grants across restarts. Set after Protect so a file edited by
	// hand cannot open the data dir: SetStoreFile re-checks every loaded grant
	// against the same Forbidden rules.
	pathgrant.Default.SetStoreFile(filepath.Join(dataDir, "path_grants.json"))
	cfg, govCfg, wsCfg := loadAppConfig(dataDir)
	log.Printf("[agentgo] data_dir=%s db=%s governance=%s", dataDir, filepath.Join(dataDir, "agentgo.db"), govCfg.ControlMode)

	rt := &Runtime{
		engineRouter: engine.NewRouter(),
		dataDir:      dataDir, llm: cfg, governanceCfg: govCfg, workspaceHint: wsCfg.Root,
		interactStore:    tools.NewInteractionStore(),
		runTrack:         core.NewRunTracker(),
		workspaceReviews: newWorkspaceReviewStore(),
		turnCheckpoints:  newTurnCheckpointStore(),
	}
	rt.bindProactive()
	rt.host = plugin.NewHost(governanceHooksFor(func() *capability.Bus { return rt.capBus }, rt.declarations))
	if _, err := rt.host.Provide(svcEngines, rt.engineRouter); err != nil {
		return nil, err
	}
	// Kinds this runtime can resume. Registered before the plugins start so a plugin may
	// contribute its own kind on top; armor-break is the first one that is not a paused
	// tool call. See core.Resumer.
	registerContributedResumers(rt)

	plugins := rt.runtimePlugins()
	if adjust != nil {
		plugins = adjust(plugins)
	}
	for _, p := range plugins {
		if err := rt.host.Register(p); err != nil {
			return nil, fmt.Errorf("runtime: register plugin %s: %w", p.Name, err)
		}
	}
	for _, name := range disabledPlugins(dataDir) {
		if err := rt.host.Disable(name); err != nil {
			log.Printf("[plugin] cannot disable %q: %v", name, err)
		}
	}
	if err := rt.host.Start(); err != nil {
		_ = rt.host.Shutdown()
		return nil, fmt.Errorf("runtime: start plugins: %w", err)
	}
	// Optional plugins may fail or be absent; the runtime cannot work without
	// the protected ones, so say which one failed and why rather than limp on.
	for _, st := range rt.host.Statuses() {
		if st.Protected && st.State != plugin.StateRunning {
			reason := st.Error
			if reason == "" {
				reason = string(st.State)
			}
			_ = rt.host.Shutdown()
			return nil, fmt.Errorf("runtime: required plugin %q is %s: %s", st.Name, st.State, reason)
		}
	}
	return rt, nil
}

// Close releases everything the runtime started: plugins stop dependents
// first, so no consumer outlives the service it uses. Safe to call twice.
func (rt *Runtime) Close() error {
	if rt == nil {
		return nil
	}
	rt.StopExtensionServices()
	if rt.host == nil {
		return nil
	}
	return rt.host.Shutdown()
}

// PluginHost is the host that owns the runtime's services. Nil for a Runtime
// that was assembled by hand (tests).
func (rt *Runtime) PluginHost() *plugin.Host { return rt.host }

// disabledPlugins reads the three places a plugin can be turned off, most specific last.
//
// The manifest is the installation's composition (see plugin/manifest.go); config.json is what the
// settings UI writes; AGENTGO_PLUGINS_DISABLE is a one-off override for a single run. A name in any
// of them keeps the plugin out, so the precedence only matters for explaining why something is off,
// not for whether it is.
func disabledPlugins(dataDir string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, n := range strings.Split(config.PluginsDisable.Get(), ",") {
		add(n)
	}
	// The manifest is the composition; a broken one is logged and ignored rather than stopping the
	// app, because refusing to start over a plugin list would be worse than running the built-in one.
	if m, err := plugin.LoadManifest(plugin.ManifestPath(dataDir)); err != nil {
		log.Printf("[plugin] manifest ignored: %v", err)
	} else {
		for _, e := range m.Plugins {
			if e.Disabled {
				add(e.Name)
			}
		}
	}
	if b, err := os.ReadFile(configPath(dataDir)); err == nil {
		var stored struct {
			Plugins struct {
				Disabled []string `json:"disabled"`
			} `json:"plugins"`
		}
		if json.Unmarshal(b, &stored) == nil {
			for _, n := range stored.Plugins.Disabled {
				add(n)
			}
		}
	}
	return out
}
