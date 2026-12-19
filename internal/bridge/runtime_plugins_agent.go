package bridge

import (
	"context"
	"database/sql"
	"log"
	"os"
	"path/filepath"
	"time"

	"agentgo/internal/admin"
	"agentgo/internal/agent"
	"agentgo/internal/agentpack"
	"agentgo/internal/applog"
	"agentgo/internal/apps"
	"agentgo/internal/capability"
	"agentgo/internal/checkpoint"
	"agentgo/internal/config"
	"agentgo/internal/governance"
	"agentgo/internal/memory"
	"agentgo/internal/plugin"
	"agentgo/internal/sessions"
	"agentgo/internal/tools"
	"agentgo/internal/workflow"
	"agentgo/internal/workspace"
)

func (rt *Runtime) agentPlugins() []plugin.Plugin {
	return []plugin.Plugin{
		// The agent consumes memory, approvals, checkpoints, tools and the rest
		// through the host, so replacing one of those plugins needs no change here.
		corePlugin("agent", []string{svcAgent},
			[]string{svcMemory, svcModel, svcApprovals, svcCheckpoints, svcTools, svcCapability, svcWorkspace, svcSessions, svcDB}, nil,
			func(c *plugin.Context) error {
				mem, err := plugin.Use[memory.Engine](c, svcMemory)
				if err != nil {
					return err
				}
				model, err := plugin.Use[ModelSource](c, svcModel)
				if err != nil {
					return err
				}
				queue, err := plugin.Use[*governance.ApprovalQueue](c, svcApprovals)
				if err != nil {
					return err
				}
				cp, err := plugin.Use[*checkpoint.SQLiteStore](c, svcCheckpoints)
				if err != nil {
					return err
				}
				reg, err := plugin.Use[*tools.Registry](c, svcTools)
				if err != nil {
					return err
				}
				bus, err := plugin.Use[*capability.Bus](c, svcCapability)
				if err != nil {
					return err
				}
				wsMW, err := plugin.Use[*workspace.ContextMiddleware](c, svcWorkspace)
				if err != nil {
					return err
				}
				sess, err := plugin.Use[*sessions.Store](c, svcSessions)
				if err != nil {
					return err
				}
				db, err := plugin.Use[*sql.DB](c, svcDB)
				if err != nil {
					return err
				}

				runner := agent.NewRunner(mem, wsMW, queue, rt.policy, reg, cp, rt.dataDir, rt.workspace, bus)
				c.Effect("runner-close", func() { _ = runner.Close() })
				if subReg, err := agent.NewSubagentRegistry(db); err == nil {
					runner.SetSubagentRegistry(subReg)
					_, _ = subReg.SeedDefaults(context.Background())
				}
				if store, err := agent.NewTeamStore(db); err == nil {
					runner.SetTeamStore(store)
					tools.SetTeamProfileHandler(rt) // the management agent's team_profile tool changes a project's team setup through this
					c.Effect("unset team profile handler", func() { tools.SetTeamProfileHandler(nil) })
				}
				runner.SetSubagentPauseHook(rt.onSubagentPause) // a member's stop for the person is resumable
				runner.SetGraphDoneHook(rt.onGraphDone)         // a task graph that ends after the manager's call returned
				rt.agentRunner = runner
				rt.reconcileMemberPauses(scopedContext(c), runner.TeamStore()) // waiting members that did not survive the restart

				// Durable background tasks.
				adminStore, err := admin.NewStore(db)
				if err != nil {
					return err
				}
				adminRunner := admin.NewAdminRunner(adminStore, runner)
				rt.adminRunner = adminRunner
				adminRunner.SubscribeRuntimeHeal(bus)
				adminRunner.SetEventObserver(func(ev admin.TaskEvent) {
					switch ev.Status {
					case admin.StatusCompleted:
						if rt.ProactiveSettings().Enabled {
							rt.world().ApplyExternalSignal("durable_done", "admin", ev.Goal, ev.Output, false, storeNow())
						}
						rt.RouteAttention(AttentionEvent{
							Source:   "durable",
							Category: "task_result",
							Title:    "长程任务已完成：" + truncateRunes(ev.Goal, 48),
							Body:     ev.Output,
							TaskID:   ev.TaskID,
							Priority: "normal",
						})
					case admin.StatusFailed:
						if rt.ProactiveSettings().Enabled {
							rt.world().ApplyExternalSignal("durable_failed", "admin", ev.Goal, ev.Error, true, storeNow())
						}
						rt.RouteAttention(AttentionEvent{
							Source:   "durable",
							Category: "task_result",
							Title:    "长程任务需人工介入：" + truncateRunes(ev.Goal, 48),
							Body:     ev.Error,
							TaskID:   ev.TaskID,
							Priority: "high",
						})
					}
				})

				runner.SetLLMProvider(llmSettingsFrom(model))
				runner.SetAdminRunner(adminRunner)
				runner.SetSessionsStore(sess)
				runner.SetExpertResolver(rt.expertResolver(sess)) // the expert a conversation was opened as

				ctx := scopedContext(c)
				adminRunner.Start(ctx, 10*time.Second)
				c.Effect("stop admin runner", adminRunner.Stop)

				// The post-turn journal, episodic compression, the summary forest
				// and learning are small background asks: they go to the fast
				// channel, not the chat model.
				journalCaller := func(ctx context.Context, system, user string) (string, error) {
					if !rt.fastModel().Available() {
						return "", nil
					}
					return rt.fastTask(ctx, "background", system, user)
				}
				runner.SetJournalCaller(journalCaller)
				if tracer := runner.UsageTracer(); tracer != nil {
					// Calls made outside the agent loop (memory upkeep, workflow nodes, inline edits) count too.
					c.Effect("chat-usage-sink", setChatUsageSink(func(m string, prompt, cached, completion, reasoning int, took time.Duration) {
						tracer.Record(m, "", prompt, cached, completion, reasoning, took)
					}))
				}
				if rt.hybrid != nil {
					if pipe := rt.hybrid.Pipeline(); pipe != nil {
						runner.SetEpisodicCompressor(memory.NewEpisodicCompressor(pipe, journalCaller))
					}
				}
				// Planning stays on the chat model: it decides what a long-running
				// admin task will do, and it runs rarely enough that its cost is
				// not the problem.
				plannerCaller := func(ctx context.Context, system, user string) (string, error) {
					cfg := model.LLM()
					if cfg.APIKey == "" {
						return "", nil
					}
					return ChatOnce(ctx, cfg, system, user)
				}
				adminRunner.SetPlanner(admin.NewLLMPlanner(plannerCaller))
				return c.Provide(svcAgent, runner)
			}),

		corePlugin("workflow", []string{svcWorkflow}, []string{svcDB}, nil, func(c *plugin.Context) error {
			db, err := plugin.Use[*sql.DB](c, svcDB)
			if err != nil {
				return err
			}
			store, err := workflow.NewStore(db)
			if err != nil {
				return err
			}
			_ = store.EnsureHappyPathTemplate()
			rt.wfStore = store
			rt.wfExec = rt.executeWorkflow
			rt.wfResume = rt.resumeWorkflow
			return c.Provide(svcWorkflow, store)
		}),

		corePlugin("apps", []string{svcApps}, []string{svcDB, svcWorkspace}, nil, func(c *plugin.Context) error {
			db, err := plugin.Use[*sql.DB](c, svcDB)
			if err != nil {
				return err
			}
			appsRoot := filepath.Join(rt.dataDir, "apps")
			_ = os.MkdirAll(appsRoot, 0o755)
			_ = apps.EnsureDemoApp(appsRoot)
			rt.appsRoot = appsRoot
			store, err := apps.NewStore(db)
			if err != nil {
				return err
			}
			rt.appStore = store
			_, _ = apps.ScanRoots(context.Background(), store, appsRoot, filepath.Join(rt.workspace, "apps"))
			// Programs that describe themselves in their own directory also register here, so an app on
			// disk is available on the first turn rather than after someone remembers to rescan. A bad
			// declaration is logged and skipped; it must not stop the store from coming up.
			if declared, problems := rt.syncDeclaredApps(context.Background()); declared > 0 || len(problems) > 0 {
				// The plugin host logs its startup the same way, so a declared app shows up in the same
				// stream as everything else that came up.
				log.Printf("[apps] declared: %d imported, %d problem(s)", declared, len(problems))
				for path, why := range problems {
					log.Printf("[apps] %s: %s", path, why)
				}
			}
			return c.Provide(svcApps, store)
		}),

		// The built-in tools the agent can call. Apps, memory, sessions and the
		// capability bus are optional here: a tool whose store is missing is
		// registered against it as before, so an absent app store does not take
		// the other tools down.
		corePlugin("toolset", []string{svcToolset},
			[]string{svcTools, svcAgent, svcWorkflow, svcModel},
			[]string{svcApps, svcMemory, svcSessions, svcCapability, svcDB},
			func(c *plugin.Context) error {
				model, err := plugin.Use[ModelSource](c, svcModel)
				if err != nil {
					return err
				}
				reg, err := plugin.Use[*tools.Registry](c, svcTools)
				if err != nil {
					return err
				}
				runner, err := plugin.Use[*agent.Runner](c, svcAgent)
				if err != nil {
					return err
				}
				wfStore, err := plugin.Use[*workflow.Store](c, svcWorkflow)
				if err != nil {
					return err
				}
				bus, err := plugin.Use[*capability.Bus](c, svcCapability)
				if err != nil {
					return err
				}
				mem, err := plugin.Use[memory.Engine](c, svcMemory)
				if err != nil {
					return err
				}
				return rt.registerBuiltinTools(c, reg, runner, wfStore, bus, mem, llmSettingsFrom(model))
			}),
	}
}

// registerBuiltinTools registers the agent's built-in tool families into reg.
func (rt *Runtime) registerBuiltinTools(c *plugin.Context, reg *tools.Registry, runner *agent.Runner,
	wfStore *workflow.Store, bus *capability.Bus, mem memory.Engine, llm func() agent.LLMSettings) error {
	wsRoot := rt.workspace
	sandboxDir := filepath.Join(rt.dataDir, "sandbox")

	wfSave := func(name, description, nodesJSON string) (string, error) {
		def, err := wfStore.SaveFromRegister(name, description, nodesJSON)
		if err != nil {
			return "", err
		}
		return def.ID, nil
	}
	capSynth := capability.NewSynthesizePipeline(bus)
	onCompiled := func(def tools.DynamicToolDef) error {
		if err := reg.RegisterDynamicTool(def); err != nil {
			return err
		}
		_, _ = capSynth.CompileAndRegister(context.Background(), capability.SynthesizeRequest{
			Kind: "tool", Name: def.Name, Scope: "agent", Source: "dynamic_compile",
		})
		return nil
	}
	onApp := func(name, mode, appID string) {
		bus.RegisterAppMatrixGrant(name, mode, appID)
	}
	// Tool-family registration failures must not vanish into `_ =`: the app
	// would start with capabilities silently missing and no trace anywhere.
	// Collect them, log each one, and print a summary count at the end.
	var regErrs []string
	noteReg := func(what string, err error) {
		if err != nil {
			regErrs = append(regErrs, what+": "+err.Error())
			applog.Warn("tool registration failed: %s: %v", what, err)
		}
	}
	noteReg("RegisterPyBotModeTools", tools.RegisterPyBotModeTools(reg, rt.dynStore, wsRoot, rt.dataDir, func(kind, name, scope string) {
		bus.Register(kind, name, scope, nil)
	}, onCompiled, onApp, wfSave))
	noteReg("RegisterPythonEnvTools", tools.RegisterPythonEnvTools(reg, rt.dataDir))
	noteReg("RegisterCodeEnvTools", tools.RegisterCodeEnvTools(reg, rt.dataDir))
	noteReg("RegisterShellSessionTools", tools.RegisterShellSessionTools(reg, rt.WorkspaceRoot))
	noteReg("RegisterNotifyPrefsTool", tools.RegisterNotifyPrefsTool(reg, rt.notifyPrefsStore()))
	noteReg("SyncDynamicFromStore", reg.SyncDynamicFromStore(rt.dynStore))
	if config.LegacyDynExec.On() {
		noteReg("RegisterDynamicPythonExec", tools.RegisterDynamicPythonExec(reg, rt.dynStore, sandboxDir))
	}
	_ = capability.NewMatrixCoordinator(bus, rt.onCapabilityEvent)

	appStore := rt.appStore
	noteReg("RegisterMatrixOrchestrationTools", tools.RegisterMatrixOrchestrationTools(reg, appStore, &matrixRunnerAdapter{rt: rt}))
	noteReg("RegisterMatrixAliasTools", tools.RegisterMatrixAliasTools(reg, appStore, &matrixRunnerAdapter{rt: rt}))
	onInnerApp := func(a apps.InnerApp) {
		bus.Register("app", a.Name, "inner", map[string]string{
			"kind": a.Kind, "app_id": a.ID,
		})
	}
	noteReg("RegisterInnerAppTools", tools.RegisterInnerAppTools(reg, appStore, rt, onInnerApp))
	scaffolder := apps.NewScaffolder(rt.appsRoot, appStore)
	noteReg("RegisterInnerAppScaffoldTools", tools.RegisterInnerAppScaffoldTools(reg, &tools.InnerAppScaffold{
		Scaffolder: scaffolder,
		OnUpsert:   onInnerApp,
	}))
	iterBuilder := &apps.IterativeBuilder{Scaffolder: scaffolder, Pinger: rt.appPinger()}
	noteReg("RegisterAppBuilderTools", agent.RegisterAppBuilderTools(reg, runner, iterBuilder, llm, agent.SessionIDFromContext, onInnerApp))
	noteReg("RegisterWorkflowTools", tools.RegisterWorkflowTools(reg, wfStore, rt))
	agentPackEngine := &agentpack.Engine{
		WF:          wfStore,
		Dyn:         rt.dynStore,
		Apps:        appStore,
		Reg:         reg,
		AppsRoot:    rt.appsRoot,
		Workspace:   wsRoot,
		OutDir:      filepath.Join(rt.dataDir, "shared"),
		VersionsDir: filepath.Join(rt.dataDir, "extension-versions"),
		OnReload: func() error {
			if rt.skillLoader != nil {
				rt.skillLoader.Reload()
			}
			return rt.SyncWorkflowTools()
		},
		// Contract tests of a custom node run in the same governed context as a workflow run.
		NodeRunContext: func() *workflow.RunContext { return rt.workflowRunContextPtr("") },
		HotLoadTool:    onCompiled,
	}
	rt.agentPack = agentPackEngine
	noteReg("agentpack.RegisterTools", agentpack.RegisterTools(reg, agentPackEngine))
	if err := agentpack.RegisterEvolutionTools(reg, agentPackEngine); err != nil {
		return err
	}
	if err := tools.RegisterSkillEvolveTool(reg, wsRoot, tools.WithSkillUsageFile(filepath.Join(rt.dataDir, skillUsageFile))); err != nil {
		return err
	}
	for _, declaration := range []struct {
		name     string
		mutating bool
	}{{"extension_catalog", false}, {"manage_extension_versions", true}, {"save_workflow_definition", true},
		{"define_workflow_node", true}, {"list_workflow_nodes", false}} {
		c.Effect("extension-declare-"+declaration.name, reg.Declare(tools.Spec{
			Name: declaration.name, Source: "extensions", Static: true, Mutating: declaration.mutating,
		}))
	}

	// Compaction keeps a path ledger; which tools change files is declared above that package.
	c.Effect("sessions-file-mutation", sessions.SetFileMutationLookup(func(name string) bool {
		t, ok := reg.Declarations().Traits.Of(name)
		return ok && t.Mutating
	}))

	noteReg("RegisterRememberTool", tools.RegisterRememberTool(reg, func(ctx context.Context, rec memory.Record) error {
		return mem.Ingest(ctx, rec)
	}))
	if pipe := memory.PipelineFromEngine(mem); pipe != nil {
		noteReg("RegisterDocumentLearningTools", tools.RegisterDocumentLearningTools(reg, pipe, agent.SessionIDFromContext, rt.WorkspaceRoot))
		// Held behind tool_search like the other bulky packs (see tools.Spec.Deferred); AGENTGO_EAGER_TOOLS=memory
		// sends them on every request.
		c.Effect("learning-neighbors", reg.Declare(tools.Spec{Name: "read_learned_neighbors", Source: "memory", Deferred: true}))
		c.Effect("learning-document", reg.Declare(tools.Spec{Name: "learn_document", Source: "memory", Deferred: true, Mutating: true}))
		c.Effect("learning-status", reg.Declare(tools.Spec{Name: "memory_learning_status", Source: "memory", Deferred: true}))
	}
	noteReg("RegisterRecallTool", tools.RegisterRecallTool(reg, func(ctx context.Context, query string, opts memory.RecallOptions) ([]memory.Record, error) {
		if opts.Scope == "" {
			opts.Scope = agent.SessionIDFromContext(ctx)
		}
		return mem.Recall(ctx, query, opts)
	}))
	noteReg("RegisterA2UITool", tools.RegisterA2UITool(reg, rt.interactStore, rt.renderA2UI))
	noteReg("RegisterSubagentTool", agent.RegisterSubagentTool(reg, runner, llm, agent.SessionIDFromContext))
	noteReg("RegisterTaskGraphTools", agent.RegisterTaskGraphTools(reg, runner, llm, agent.SessionIDFromContext))
	noteReg("RegisterMemberMailTools", agent.RegisterMemberMailTools(reg, runner, llm))
	noteReg("RegisterCodeModeTool", agent.RegisterCodeModeTool(reg, runner, rt.WorkspaceRoot))
	noteReg("registerActivateSkillOnRegistry", registerActivateSkillOnRegistry(reg, rt.skillLoader))
	if len(regErrs) > 0 {
		applog.Warn("tool registration: %d registration(s) failed at startup: %v", len(regErrs), regErrs)
	}
	return c.Provide(svcToolset, true)
}

// renderA2UI shows an interactive UI the agent asked for: it is broadcast to
// the gateway and the desktop window, and stored in the session.
func (rt *Runtime) renderA2UI(ctx context.Context, ev tools.A2UIRenderEvent) {
	sessionID := agent.SessionIDFromContext(ctx)
	applog.A2UI("render_ui session=%s component=%s data_bytes=%d interact=%s",
		sessionID, ev.Component, len(ev.DataJSON), ev.InteractID)
	if sessionID == "" {
		applog.Warn("render_ui without session_id in context — UI 事件将无法按会话过滤")
	}
	if rt.gatewayBroker != nil {
		// Broadcast the A2UI event over the gateway
		rt.gatewayBroker.Publish("a2ui", "render", tools.MarshalRenderEventJSON(ev))
	}
	if eventsOn() {
		payload := tools.MarshalRenderEvent(ev)
		if sessionID != "" {
			payload["session_id"] = sessionID
		}
		emitEvent("a2ui:render", payload)
	}
	if ev.InteractID != "" && sessionID != "" {
		if eventsOn() {
			emitEvent("chat:paused", map[string]any{
				"session_id":  sessionID,
				"interact_id": ev.InteractID,
				"reason":      "a2ui_interaction",
			})
		}
	}
	if sessionID != "" {
		meta := map[string]any{
			"component":   ev.Component,
			"data_json":   ev.DataJSON,
			"interact_id": ev.InteractID,
			"surface":     ev.Surface,
		}
		_, _ = rt.Sessions().AppendMessage(ctx, sessionID, "assistant", "", "aui", meta)
	}
}
