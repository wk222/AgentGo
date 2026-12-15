package bridge

import (
	"context"
	"log"
	"strings"

	"agentgo/internal/capability"
	"agentgo/internal/engine"
	"agentgo/internal/extension"
	"agentgo/internal/governance"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

// Core services every plugin may Inject.
const (
	svcEngines    = "engines"    // *engine.Router
	svcCapability = "capability" // *capability.Bus
	svcTools      = "tools"      // *tools.Registry
	svcBrain      = "brain"      // legacy desktop settings API; not the chat execution owner
)

// privatePluginBuilders holds optional git-ignored plugins (e.g. intranet compatibility
// adapters in *_private*.go) registered via init() when present on disk.
var privatePluginBuilders []func(*Runtime) (plugin.Plugin, bool)

// chatBackend is the Runtime operation used by the Eino engine. Transports
// share runEngineTurn for transcript/commit ownership; they do not implement it.
type chatBackend interface {
	sendMessageCore(ctx context.Context, sessionID, userText string, images []string, streamEmit func(string)) SendMessageResult
}

func pluginScope(p string) string { return "plugin:" + p }

func grantID(plug, kind, name string) string { return kind + ":" + name + ":" + pluginScope(plug) }

// toolRiskLabel is the capability bus's risk vocabulary for a tool: governance's
// StaticRisk, lower-cased. Every path that creates or syncs a tool grant uses it,
// so the bus, the policy and the plugin declarations cannot disagree.
func toolRiskLabel(decl *tools.Declarations, name string) string {
	if decl == nil {
		decl = tools.DefaultDeclarations()
	}
	return strings.ToLower(string(governance.StaticRiskIn(decl.Traits, name)))
}

// governanceHooks mirrors plugin contributions into the capability bus, so each
// contribution gets a grant (audit, risk, lifecycle) without the plugin doing
// anything. Unloading retires the grant; loading again revives it.
func governanceHooks(bus *capability.Bus, decl func() *tools.Declarations) plugin.Hooks {
	if bus == nil {
		return plugin.Hooks{}
	}
	return governanceHooksFor(func() *capability.Bus { return bus }, decl)
}

// governanceHooksFor looks the bus up when a contribution happens, because the
// host exists before the capability plugin has created the bus. Until then
// contributions are not mirrored.
func governanceHooksFor(bus func() *capability.Bus, decl func() *tools.Declarations) plugin.Hooks {
	return plugin.Hooks{
		Contributed: func(plug, kind, name string) {
			b := bus()
			if b == nil {
				return
			}
			g := b.Register(kind, name, pluginScope(plug), map[string]string{"plugin": plug})
			if kind == "tool" {
				var d *tools.Declarations
				if decl != nil {
					d = decl()
				}
				b.SetRisk(g.ID, toolRiskLabel(d, name))
			}
			if g.Status == capability.StatusRetired {
				_ = b.Transition(g.ID, capability.StatusDraft)
				_ = b.Transition(g.ID, capability.StatusPublished)
			}
		},
		Retired: func(plug, kind, name string) {
			if b := bus(); b != nil {
				_ = b.Transition(grantID(plug, kind, name), capability.StatusRetired)
			}
		},
	}
}

// initPlugins builds the host, publishes core services, registers the
// first-party plugins and starts them. A plugin that fails or is skipped is
// logged and visible through ListPlugins; it never blocks the app.
func (s *AppService) initPlugins() {
	var bus *capability.Bus
	if s.rt != nil {
		bus = s.rt.capBus
	}
	// A runtime built by NewRuntime already has a host whose plugins provide the
	// capability bus, the tool registry and the rest; the first-party plugins
	// join it. A hand-assembled runtime (tests) gets a host of its own.
	shared := s.rt != nil && s.rt.host != nil
	var h *plugin.Host
	if shared {
		h = s.rt.host
	} else {
		h = plugin.NewHost(governanceHooks(bus, s.rt.declarations))
	}
	s.plugins = h

	if !shared {
		_, _ = h.Provide(svcEngines, s.rt.engineRouter)
	}
	_, _ = h.Provide(svcBrain, s)
	if !shared {
		if bus != nil {
			_, _ = h.Provide(svcCapability, bus)
		}
		if s.rt != nil && s.rt.toolReg != nil {
			_, _ = h.Provide(svcTools, s.rt.toolReg)
		}
	}

	register := func(p plugin.Plugin, ok bool) {
		if !ok {
			return
		}
		if err := h.Register(p); err != nil {
			log.Printf("[plugin] register %s: %v", p.Name, err)
		}
	}
	if !shared {
		register(einoPlugin(s.rt), true)
	}
	register(codingAgentPlugin(s.rt))
	ctPlugin, ctEnabled := codetoolsPlugin(s.codetoolsEnv())
	register(ctPlugin, ctEnabled)
	if ctEnabled {
		s.unbindWorkspace = s.rt.AddWorkspaceBinder(s.rebindCodetools)
	}
	register(officedocPlugin(s.officedocEnv()))
	register(browsercontrolPlugin(s.browserEnv()))
	register(docindexPlugin(s.docindexEnv()))
	register(rekitPlugin(s.rekitEnv()))
	register(processAppsPlugin(s.rt))
	register(visionocrPlugin(s.visionocrEnv()))
	register(visionAdvisorPlugin(s.visionocrEnv()))
	// Tools described in tools.json. Registered after the built-in tool plugins so a declaration cannot
	// occupy a name first; a collision is rejected by the registry and reported in the status view.
	if s.rt != nil {
		register(declaredtoolsPlugin(s.rt.DataDir()))
		register(extpacksPlugin(s.rt))
	}
	for _, buildPrivate := range privatePluginBuilders {
		register(buildPrivate(s.rt))
	}
	// Extensions (mods/) register themselves in internal/extension via their
	// build-tagged blank imports; the kernel assembles whatever is present.
	for _, ext := range extension.All() {
		register(extensionPlugin(s.rt, ext))
	}

	// These first-party plugins join the host after the runtime already started it, so the manifest
	// has not been applied to them yet: it is read once at boot, before those registrations exist.
	// Applying it again here is what makes plugins.json cover the whole tree rather than only the
	// plugins the runtime itself owns.
	if s.rt != nil {
		for _, name := range disabledPlugins(s.rt.DataDir()) {
			if err := h.Disable(name); err != nil {
				log.Printf("[plugin] cannot disable %q: %v", name, err)
			}
		}
	}

	if err := h.Start(); err != nil {
		log.Printf("[plugin] start: %v", err)
	}
	for _, st := range h.Statuses() {
		if st.State == plugin.StateRunning {
			log.Printf("[plugin] %s running", st.Name)
		} else {
			log.Printf("[plugin] %s %s: %s", st.Name, st.State, st.Error)
		}
	}
}

// einoPlugin contributes the built-in Eino engine (the default engine).
func einoPlugin(backend chatBackend) plugin.Plugin {
	return plugin.Plugin{
		Name:   "eino",
		Inject: []string{svcEngines},
		Apply: func(c *plugin.Context) error {
			router, err := plugin.Use[*engine.Router](c, svcEngines)
			if err != nil {
				return err
			}
			c.Contribute("engine", EinoEngineID, router.Register(NewEinoEngine(backend)))
			return nil
		},
	}
}
