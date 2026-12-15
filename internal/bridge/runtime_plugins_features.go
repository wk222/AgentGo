package bridge

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"agentgo/internal/acpclient"
	"agentgo/internal/agent"
	"agentgo/internal/applog"
	"agentgo/internal/config"
	"agentgo/internal/gateway"
	"agentgo/internal/ideruntime"
	"agentgo/internal/kanban"
	"agentgo/internal/memory"
	"agentgo/internal/plugin"
	"agentgo/internal/scheduler"
	"agentgo/internal/taskhub"
	"agentgo/internal/threadsub"
	"agentgo/internal/tools"
	"agentgo/internal/trigger"
)

// newDistillScheduler builds the periodic memory distillation job. Its scope
// and cadence follow the agent's session mode, read each time it runs.
func newDistillScheduler(rt *Runtime) *memory.DistillScheduler {
	s := memory.NewDistillScheduler(rt.hybrid.Pipeline(),
		nil, // Discover actual session scopes; mode is cadence policy only.
		func() int {
			if ar := rt.agentRunner; ar != nil {
				return ar.SessionMode().DistillIntervalHours()
			}
			return 24
		},
	)
	s.SetOnDistilled(func(ctx context.Context, scope string) {
		rt.syncMemoryToUserModel(ctx, scope)
	})
	return s
}

func (rt *Runtime) featurePlugins() []plugin.Plugin {
	return []plugin.Plugin{
		corePlugin("kanban", nil, []string{svcDB}, nil, func(c *plugin.Context) error {
			db, err := plugin.Use[*sql.DB](c, svcDB)
			if err != nil {
				return err
			}
			store, err := kanban.Open(db)
			if err != nil {
				return err
			}
			rt.kanban = store
			return nil
		}),

		corePlugin("taskhub", []string{svcTaskHub}, []string{svcDB, svcAgent}, nil, func(c *plugin.Context) error {
			db, err := plugin.Use[*sql.DB](c, svcDB)
			if err != nil {
				return err
			}
			broker := gateway.NewBroker()
			hub, err := taskhub.New(db)
			if err != nil {
				return err
			}
			hub.SetRunner(rt.runBackgroundTask)
			// A task learns which project it belongs to from its session; a task in
			// a session that has none falls back to the project the workspace root
			// is in (see ensureActiveProjectLocked).
			hub.SetProjectResolver(func(sessionID string) (string, string) {
				if rt.sessions == nil {
					return "", ""
				}
				ref, err := rt.sessions.Project(context.Background(), sessionID)
				if err != nil {
					return "", ""
				}
				return ref.ProjectID, ref.ProjectRoot
			})
			hub.AddEmitter(func(taskID string, ev taskhub.Event) {
				broker.Publish(taskID, ev.Type, mustJSON(ev))
			})
			rt.gatewayBroker, rt.taskHub = broker, hub
			// A background command or job that ends after its turn has finished
			// starts one turn in the session that launched it.
			if ar := rt.agentRunner; ar != nil {
				ar.SetBackgroundWakeHandler(func(sessionID, text string) {
					if _, err := hub.Start("wake", sessionID, text); err != nil {
						log.Printf("[wake] session %s: %v", sessionID, err)
					}
				})
			}
			if ar := rt.agentRunner; ar != nil && config.Watchdog.On() {
				ar.StartWatchdog(rt.reportStall)
			}
			// The completion gate knows an answer was wrong before a person had
			// to say so. Route it into the proactive loop when that is on; the
			// callback is a no-op otherwise.
			if rt.proactiveEnabled() {
				agent.SetGateObserver(func(sessionID, kind, evidence string) {
					rt.ObserveGateHit(sessionID, kind, evidence)
				})
			} else {
				// The observer is process-global. A boot with the feature off
				// must not inherit the closure of an earlier runtime.
				agent.SetGateObserver(nil)
			}
			if ar := rt.agentRunner; ar != nil && ar.Heartbeat() != nil {
				hb := ar.Heartbeat()
				eff := rt.ProactiveSettings()
				if eff.Enabled && eff.OpenLoopsEnabled {
					cfg := hb.GetConfig()
					if !cfg.Active {
						cfg.Active = true
						_ = hb.UpdateConfig(cfg)
					}
					hb.Start()
					c.Effect("stop heartbeat", hb.Stop)
				} else if hb.GetConfig().Active {
					hb.Start()
					c.Effect("stop heartbeat", hb.Stop)
				}
			}
			rt.syncProactiveObserver()
			c.Effect("stop proactive observer", rt.StopProactiveObserver)
			return c.Provide(svcTaskHub, hub)
		}),

		// The HTTP gateway only runs when an address is configured.
		optionalPlugin("gateway", nil, []string{svcTaskHub}, nil, func(c *plugin.Context) error {
			addr := config.GatewayAddr.Get()
			if addr == "" {
				if p := config.GatewayPort.Get(); p != "" {
					addr = "127.0.0.1:" + p
				}
			}
			if addr == "" {
				return nil
			}
			srv := gateway.NewServer(gateway.Config{
				Addr:   addr,
				Token:  config.GatewayToken.Get(),
				Broker: rt.gatewayBroker,
			}, NewRuntimeGateway(rt, rt.gatewayBroker))
			rt.gatewaySrv = srv
			done := make(chan struct{})
			go func() {
				defer close(done)
				if err := srv.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) && !strings.Contains(err.Error(), "closed") {
					log.Printf("[gateway] %v", err)
				}
			}()
			c.Effect("stop gateway", func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				_ = srv.Shutdown(ctx)
				select {
				case <-done:
				case <-time.After(3 * time.Second):
				}
			})
			return nil
		}),

		corePlugin("scheduler", nil, []string{svcDB, svcTaskHub}, nil, func(c *plugin.Context) error {
			db, err := plugin.Use[*sql.DB](c, svcDB)
			if err != nil {
				return err
			}
			if _, err := plugin.Use[*taskhub.Hub](c, svcTaskHub); err != nil { // fireScheduled starts runs on it
				return err
			}
			store, err := scheduler.NewStore(db)
			if err != nil {
				return err
			}
			rt.sched = store
			runner := scheduler.NewRunner(store, rt.fireScheduled)
			runner.SetHold(rt.holdScheduled) // quiet hours: runs bound for a phone chat wait for the morning
			rt.schedRunner = runner
			tools.SetScheduleHandler(rt) // the agent's schedule_task tool sets up timed work through this
			c.Effect("unset schedule handler", func() { tools.SetScheduleHandler(nil) })
			// Headless hosts (MCP, terminal sidecars) set AGENTGO_DISABLE_SCHEDULER=1 so cron
			// jobs are not fired twice when the desktop app shares the same data dir.
			if !config.DisableScheduler.On() {
				runner.Start()
				c.Effect("stop scheduler", runner.Stop)
			}
			return nil
		}),

		// Event triggers (process exit / marker file / log match / webhook) that wake an agent session.
		// Persisted in SQLite, so they survive restarts; AGENTGO_DISABLE_TRIGGERS=1 turns the watchers off
		// in a second process sharing the same data dir.
		optionalPlugin("triggers", nil, []string{svcDB, svcTaskHub}, nil, func(c *plugin.Context) error {
			db, err := plugin.Use[*sql.DB](c, svcDB)
			if err != nil {
				return err
			}
			store, err := trigger.NewStore(db)
			if err != nil {
				return err
			}
			engine := trigger.NewEngine(store, rt.fireTrigger)
			rt.triggers = engine
			tools.SetWatchHandler(rt) // the agent's watch_event tool arms triggers through this
			c.Effect("unset watch handler", func() { tools.SetWatchHandler(nil) })
			if config.DisableTriggers.On() {
				return nil
			}
			if err := engine.Start(scopedContext(c)); err != nil {
				return err
			}
			c.Effect("stop triggers", engine.Stop)
			return nil
		}),

		// Outside thread keys (PR, mail, chat room) → the session that follows them.
		optionalPlugin("threads", nil, []string{svcTaskHub}, nil, func(c *plugin.Context) error {
			store, err := threadsub.Open(filepath.Join(rt.dataDir, "threads.json"))
			if err != nil {
				return err
			}
			rt.threads = store
			tools.SetThreadHandler(rt)
			c.Effect("unset thread handler", func() { tools.SetThreadHandler(nil) })
			return nil
		}),

		// One conversation talking to another: the session_message tool queues a turn in the target.
		// conversation_create and list_experts belong here too: they open the conversation that
		// session_message then hands work to, and name the expert it may run as.
		optionalPlugin("session-message", nil, []string{svcAgent}, nil, func(c *plugin.Context) error {
			tools.SetSessionMessageHandler(rt)
			c.Effect("unset session message handler", func() { tools.SetSessionMessageHandler(nil) })
			tools.SetSessionWorkspaceHandler(rt)
			c.Effect("unset session workspace handler", func() { tools.SetSessionWorkspaceHandler(nil) })
			tools.SetConversationHandler(rt)
			c.Effect("unset conversation handler", func() { tools.SetConversationHandler(nil) })
			return nil
		}),

		// Other coding agents started by the external_agent tool must not outlive the app. What they
		// were working on does: the labels of their sessions are kept, so after a restart the same
		// label carries on (for agents that can load sessions).
		optionalPlugin("external-agents", nil, nil, nil, func(c *plugin.Context) error {
			acpclient.Default.SetStore(filepath.Join(rt.dataDir, "external_agents.json"))
			c.Effect("forget the external agent store", func() { acpclient.Default.SetStore("") })
			c.Effect("close external agents", acpclient.Default.CloseAll)
			return nil
		}),

		optionalPlugin("distill", nil, []string{svcMemory, svcAgent}, nil, func(c *plugin.Context) error {
			if rt.hybrid == nil || rt.hybrid.Pipeline() == nil {
				return nil // the memory in use has nothing to distill
			}
			rt.distillScheduler = newDistillScheduler(rt)
			rt.distillScheduler.Start(scopedContext(c))
			return nil
		}),

		// Registers every asset known at startup with the capability bus, off
		// the startup path. It is last: the optional dependencies only order it
		// after the plugins that contribute assets.
		optionalPlugin("capability-sync", nil, []string{svcCapability},
			[]string{svcToolset, svcApps, svcWorkflow, svcIDE}, func(c *plugin.Context) error {
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan struct{})
				go func() {
					defer close(done)
					rt.syncAllCapabilities(ctx)
				}()
				c.Effect("stop capability sync", func() {
					cancel()
					select {
					case <-done:
					case <-time.After(3 * time.Second):
						log.Printf("[runtime] capability sync did not stop within 3s")
					}
				})
				return nil
			}),

		// IDE foundations: process supervision, the workspace file system and
		// its watcher, terminals, search and git.
		optionalPlugin("ide", []string{svcIDE}, []string{svcWorkspace}, nil, func(c *plugin.Context) error {
			supervisor, supErr := ideruntime.NewProcessSupervisor()
			if supErr != nil {
				applog.Warn("ProcessSupervisor init failed: %v", supErr)
			} else {
				rt.supervisor = supervisor
				c.Effect("close process supervisor", func() { _ = supervisor.Close() })
			}

			workspaceFS, fsErr := ideruntime.NewWorkspaceFS(rt.workspace)
			if fsErr != nil {
				applog.Warn("WorkspaceFS init failed: %v", fsErr)
			} else {
				rt.workspaceFS = workspaceFS
				_ = workspaceFS.StartWatcher()
				c.Effect("stop file watcher", workspaceFS.StopWatcher)
				workspaceFS.OnFilesChanged(func(batch ideruntime.FSChangeBatch) {
					if eventsOn() {
						emitEvent("workspace:filesChanged", batch)
					}
				})
			}

			if rt.supervisor != nil {
				termSvc := ideruntime.NewTerminalService(rt.supervisor)
				rt.terminalSvc = termSvc
				termSvc.OnTerminalData(func(termID, data string) {
					if eventsOn() {
						emitEvent("terminal:data", map[string]any{"term_id": termID, "data": data})
					}
				})
				termSvc.OnTerminalExit(func(termID string, exitCode int) {
					if eventsOn() {
						emitEvent("terminal:exit", map[string]any{"term_id": termID, "exit_code": exitCode})
					}
					if exitCode != 0 {
						st := rt.ProactiveSettings()
						if st.Enabled && !st.IsPaused(storeNow()) {
							diff := rt.world().ApplyExternalSignal("terminal_exit", "terminal", termID, fmt.Sprintf("终端 %s 异常退出 (exit=%d)", termID, exitCode), true, storeNow())
							if diff.Significant {
								go rt.runStateDiscoveryPass(diff)
							}
						}
					}
				})
				if rt.workspaceFS != nil {
					rt.searchSvc = ideruntime.NewSearchService(rt.supervisor, rt.workspaceFS)
					rt.gitSvc = ideruntime.NewGitService(rt.supervisor, rt.workspaceFS)
				}
			}
			return c.Provide(svcIDE, true)
		}),

		// The scripts the user lists in hooks.json, run around every tool call.
		rt.userHooksPlugin(),
	}
}
