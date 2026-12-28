package bridge

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"agentgo/internal/codeindex"
	"agentgo/internal/codelsp"
	"agentgo/internal/coderuntime"
	"agentgo/internal/codetools"
	"agentgo/internal/config"
	"agentgo/internal/ideruntime"
	"agentgo/internal/memory"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

// codetoolsEnv is everything the plugin needs from the app, spelled out so the
// plugin does not hold the whole AppService.
type codetoolsEnv struct {
	WorkspaceRoot func() string             // current workspace; read each time the plugin starts
	DataDir       string                    // app data dir; the toolbox keeps its state below it
	LLMConfig     func() LLMConfig          // current model endpoint; read when the plugin starts
	Publish       func(coderuntime.Toolbox) // hands the live toolbox to the app (LSP events, diagnostics); nil on stop
}

// codetoolsEnv wires the plugin to this app. It is the only place the plugin's
// dependencies touch AppService/Runtime; a nil Runtime disables the plugin.
func (s *AppService) codetoolsEnv() codetoolsEnv {
	if s.rt == nil {
		return codetoolsEnv{}
	}
	return codetoolsEnv{
		WorkspaceRoot: s.rt.WorkspaceRoot,
		DataDir:       s.rt.DataDir(),
		LLMConfig:     s.rt.LLMConfig,
		Publish:       s.setCodetools,
	}
}

// rebindCodetools is the workspace binder: it moves the code tools to the new
// workspace by reloading the plugin, and fails if they did not come back up so
// that Runtime.SetWorkspaceRoot can roll the switch back. A plugin the user
// stopped on purpose stays stopped.
func (s *AppService) rebindCodetools(string) error {
	if s.plugins == nil {
		return nil
	}
	st, ok := s.plugins.Status("codetools")
	if !ok || st.State == plugin.StateStopped {
		return nil
	}
	// The pool serves any project lazily, so a switch rebuilds nothing: it only
	// moves the LSP event listener onto the new active root's box.
	if s.rt != nil {
		if routing, ok := s.rt.codetools.(*routingToolbox); ok {
			routing.retargetListener()
		}
	}
	return nil
}

// newToolbox assembles the code tools for root, all native: codelsp for the
// language-server tools, with the native file tools (view/write/edit/multiedit,
// grep/glob/ls) layered on top. The returned func releases it (stops language
// servers).
func newToolbox(root, sharedDir, stateDir string, llm LLMConfig) (coderuntime.Toolbox, func(), error) {
	var approve func(context.Context, coderuntime.FSRequest) bool
	if !config.CodeToolsAppr.On() {
		approve = func(context.Context, coderuntime.FSRequest) bool { return false }
	}
	search := codetools.ConfiguredSearch(codetools.SearchOptions{WorkDir: root, Approve: approve, Rg: ideruntime.RgBinary})

	overrides, err := codelsp.LoadOverrides(sharedDir)
	if err != nil {
		log.Printf("[codetools] ignoring %s: %v", filepath.Join(sharedDir, "lsp.json"), err)
	}
	lsp, err := codelsp.New(codelsp.Options{WorkDir: root, Overrides: overrides, Search: codetools.SymbolSearch(search)})
	if err != nil {
		return nil, nil, err
	}
	fsTools, applyRangeEdits := codetools.NativeFSWithRangeEditApplier(lsp, root, approve)
	lsp.SetRangeEditApplier(applyRangeEdits)
	native := append(fsTools, codetools.NativeSearch(search)...)
	if config.CodeSemanticIndex.On() {
		model := config.EmbeddingModel.Get()
		idx := codeindex.New(codeindex.Options{
			WorkDir:   root,
			StatePath: filepath.Join(stateDir, "codeindex.json"),
			Embedder: memory.NewEmbedder(memory.EmbeddingConfig{
				APIBase: llm.APIBase,
				APIKey:  llm.APIKey,
				Model:   model,
			}),
			Model:     model,
			MaxFiles:  min(max(config.CodeSemanticIndexFiles.Get(), 1), 5000),
			MaxChunks: min(max(config.CodeSemanticIndexChunks.Get(), 10), 20000),
		})
		native = append(native, codetools.SemanticSearchTool(idx))
		log.Printf("[codetools] semantic code index enabled model=%s state=%s", model, filepath.Join(stateDir, "codeindex.json"))
	}
	return codetools.Overlay(lsp, native), lsp.Close, nil
}

func codetoolsLLMConfig(env codetoolsEnv) LLMConfig {
	if env.LLMConfig == nil {
		return LLMConfig{}
	}
	return env.LLMConfig()
}

// codetoolsPlugin contributes the code-aware tools (LSP diagnostics,
// references, symbols, view/edit/write, grep/glob/ls) to AgentGo's tool
// registry, so the Eino agent can diagnose and fix code on its own.
//
//	AGENTGO_CODETOOLS=0          disable the plugin
//	AGENTGO_CODETOOLS_APPROVE=0  deny every mutating action (read-only tools)
//
// The tools are served by a routing toolbox (codetools_pool.go): every call is
// served by a per-project box for the root the turn is scoped to, built lazily
// and pooled, so a turn authorized for another project edits that project —
// not the active workspace, and not a refusal. The LSP-facing surface (states,
// events, diagnostics) belongs to active-workspace UI features and follows the
// active root when Runtime.SetWorkspaceRoot runs the binder in initPlugins.
func codetoolsPlugin(env codetoolsEnv) (plugin.Plugin, bool) {
	if env.WorkspaceRoot == nil || !config.CodeTools.On() {
		return plugin.Plugin{}, false
	}
	return plugin.Plugin{
		Name:   "codetools",
		Inject: []string{svcTools},
		Apply: func(c *plugin.Context) error {
			reg, err := plugin.Use[*tools.Registry](c, svcTools)
			if err != nil {
				return err
			}
			root := strings.TrimSpace(env.WorkspaceRoot())
			if root == "" {
				return fmt.Errorf("no workspace selected")
			}
			sharedDir := filepath.Join(env.DataDir, "codetools")
			llm := codetoolsLLMConfig(env)
			build := func(boxRoot string) (coderuntime.Toolbox, func(), error) {
				return newToolbox(boxRoot, sharedDir, projectStateDir(sharedDir, boxRoot), llm)
			}
			routing := newRoutingToolbox(env.WorkspaceRoot, build)
			// Build the active root's box eagerly: a failure here is the same
			// startup failure the plugin reported before the pool existed.
			if pb, err := routing.get(root); err != nil {
				return err
			} else {
				routing.release(pb)
			}
			env.Publish(routing)
			c.Effect("close codetools", func() {
				env.Publish(nil)
				routing.Close()
			}) // registered first => released last

			adapted, err := codetools.Adapt(routing.Tools())
			if err != nil {
				return err
			}
			for i, t := range adapted {
				info, err := t.Info(context.Background())
				if err != nil {
					return err
				}
				name := info.Name
				raw := routing.Tools()[i].Name
				// One declaration per tool (visibility, file-changing, risk), made
				// before Contribute so the bus grant it creates sees the risk.
				c.Effect("declare:"+name, reg.Declare(tools.Spec{
					Name:     name,
					Source:   codetools.Source,
					Static:   codetools.AlwaysVisible(raw),
					Mutating: codetools.IsMutating(raw),
					Risk:     codetools.Risk(raw),
				}))
				reg.AddTool(t)
				c.Contribute("tool", name, func() { reg.RemoveTool(name) })
			}
			log.Printf("[codetools] %d tools bound to %s", len(adapted), root)
			return nil
		},
	}, true
}
