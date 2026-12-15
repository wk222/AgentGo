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
	"agentgo/internal/governance"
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
	if err := s.plugins.Reload("codetools"); err != nil {
		return fmt.Errorf("reload codetools: %w", err)
	}
	if st, _ := s.plugins.Status("codetools"); st.State != plugin.StateRunning {
		return fmt.Errorf("codetools did not restart (%s): %s", st.State, st.Error)
	}
	return nil
}

// newToolbox assembles the code tools for root, all native: codelsp for the
// language-server tools, with the native file tools (view/write/edit/multiedit,
// grep/glob/ls) layered on top. The returned func releases it (stops language
// servers).
func newToolbox(root, dataDir string, llm LLMConfig) (coderuntime.Toolbox, func(), error) {
	var approve func(context.Context, coderuntime.FSRequest) bool
	if !config.CodeToolsAppr.On() {
		approve = func(context.Context, coderuntime.FSRequest) bool { return false }
	}
	search := codetools.ConfiguredSearch(codetools.SearchOptions{WorkDir: root, Approve: approve, Rg: ideruntime.RgBinary})

	overrides, err := codelsp.LoadOverrides(dataDir)
	if err != nil {
		log.Printf("[codetools] ignoring %s: %v", filepath.Join(dataDir, "lsp.json"), err)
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
			StatePath: filepath.Join(dataDir, "codeindex.json"),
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
		log.Printf("[codetools] semantic code index enabled model=%s state=%s", model, filepath.Join(dataDir, "codeindex.json"))
	}
	return boundToRoot(codetools.Overlay(lsp, native), root), lsp.Close, nil
}

// rootBoundToolbox refuses calls made under a governance scope for another
// folder. The code tools are built for one root — language servers, native file
// tools, search, the semantic index — and none of them follow the context, so a
// turn authorized to run in another project would otherwise edit the active
// workspace while governance believes it is working elsewhere. Refusing says so
// instead of changing the wrong tree.
type rootBoundToolbox struct {
	coderuntime.Toolbox
	root string
}

func boundToRoot(tb coderuntime.Toolbox, root string) coderuntime.Toolbox {
	if tb == nil || strings.TrimSpace(root) == "" {
		return tb
	}
	return &rootBoundToolbox{Toolbox: tb, root: root}
}

func (b *rootBoundToolbox) Tools() []coderuntime.Tool {
	in := b.Toolbox.Tools()
	out := make([]coderuntime.Tool, len(in))
	for i, t := range in {
		run := t.Run
		tool := t
		tool.Run = func(ctx context.Context, sessionID, callID, argsJSON string) (coderuntime.ToolResult, error) {
			if scoped, ok := governance.WorkspaceRootFromContext(ctx); ok && strings.TrimSpace(scoped) != "" && !sameWorkspacePath(scoped, b.root) {
				return coderuntime.ToolResult{
					Content: fmt.Sprintf("代码工具绑定在当前工作区 %s，而这个回合被授权在 %s 里运行；先切换到那个项目再继续。", b.root, scoped),
					IsError: true,
				}, nil
			}
			return run(ctx, sessionID, callID, argsJSON)
		}
		out[i] = tool
	}
	return out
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
// The toolbox is bound to the workspace root when the plugin starts. A
// workspace switch goes through Runtime.SetWorkspaceRoot, which runs the binder
// registered in initPlugins and reloads this plugin, so the tools, grants,
// visibility and language servers move together or the switch is rolled back.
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
			wrapped, closeBox, err := newToolbox(root, filepath.Join(env.DataDir, "codetools"), codetoolsLLMConfig(env))
			if err != nil {
				return err
			}
			env.Publish(wrapped)
			c.Effect("close codetools", func() {
				env.Publish(nil)
				closeBox()
			}) // registered first => released last

			adapted, err := codetools.Adapt(wrapped.Tools())
			if err != nil {
				return err
			}
			for i, t := range adapted {
				info, err := t.Info(context.Background())
				if err != nil {
					return err
				}
				name := info.Name
				raw := wrapped.Tools()[i].Name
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
