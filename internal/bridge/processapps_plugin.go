package bridge

import (
	"context"
	"log"
	"strings"
	"time"

	"agentgo/internal/apps"
	"agentgo/internal/config"
	"agentgo/internal/governance"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

// processAppsPlugin contributes the tools with which the agent builds, runs and checks a process app:
// a local program that exposes an HTTP interface and describes itself in agentgo-app.json
// (scaffold_process_app, start_process_app, verify_process_app, stop_process_app, register_process_app).
//
// The tools are only half of it. The other half is what the policy knows about an app's actions: the
// plugin installs the lookups with which governance reads what each action declared (does it change
// something, how bad is it if it cannot be taken back) and how a program is started, so a call to an
// action that sends a report to a chat group is held for approval while a call that lists the groups is
// not. Without them the policy sees only "invoke_app_capability" and cannot tell the two apart.
//
//	AGENTGO_PROCESS_APPS=0   disable the plugin
func processAppsPlugin(rt *Runtime) (plugin.Plugin, bool) {
	if rt == nil || !config.ProcessApps.On() {
		return plugin.Plugin{}, false
	}
	return plugin.Plugin{
		Name:     "process-apps",
		Inject:   []string{svcTools, svcApps},
		Optional: []string{svcCapability},
		Apply: func(c *plugin.Context) error {
			reg, err := plugin.Use[*tools.Registry](c, svcTools)
			if err != nil {
				return err
			}
			store, err := plugin.Use[*apps.Store](c, svcApps)
			if err != nil {
				return err
			}

			supervisor := apps.NewSupervisor()
			// What this plugin started stops with it: a program left running behind a closed app, holding
			// a port the next run needs, is the kind of leak nobody finds until it matters.
			c.Effect("stop programs started here", supervisor.StopAll)

			svc := &apps.ProcessAppService{
				Store:      store,
				Supervisor: supervisor,
				Workspace:  rt.WorkspaceRoot,
				DataDir:    rt.DataDir(),
				OnRegistered: func(a apps.InnerApp) {
					if bus := rt.capBus; bus != nil {
						bus.Register("app", a.Name, "inner", map[string]string{"kind": a.Kind, "app_id": a.ID})
					}
				},
			}
			rt.processApps.Store(svc)
			c.Effect("process app service for the desktop", func() { rt.processApps.CompareAndSwap(svc, nil) })
			c.Effect("app facts", governance.SetAppFacts(processAppFacts(store)))

			family, err := tools.ProcessAppTools(svc)
			if err != nil {
				return err
			}
			for _, pt := range family {
				name := pt.Spec.Name
				// Declared before the tool is added, so the capability grant this contribution creates
				// already sees the risk.
				c.Effect("declare:"+name, tools.Declare(pt.Spec))
				reg.AddTool(pt.Tool)
				c.Contribute("tool", name, func() { reg.RemoveTool(name) })
			}
			log.Printf("[process-apps] %d tools", len(family))
			return nil
		},
	}, true
}

// processAppFacts is what the policy learns from the apps in the store. Each lookup reads the store when
// it is asked, so an app registered a moment ago, or edited by the agent, is judged by what it declares now.
func processAppFacts(store *apps.Store) governance.AppFacts {
	find := func(name string) (apps.InnerApp, bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		app, err := store.GetByName(ctx, strings.TrimSpace(name))
		return app, err == nil
	}
	return governance.AppFacts{
		Action: func(appName, action string) (governance.AppActionFacts, bool) {
			app, ok := find(appName)
			if !ok {
				return governance.AppActionFacts{}, false
			}
			p, ok := apps.ProcessActionPolicyOf(app, action)
			if !ok {
				return governance.AppActionFacts{}, false
			}
			return governance.AppActionFacts{
				Mutating:    p.Mutating,
				Risk:        governance.RiskLevel(strings.ToUpper(p.Risk)),
				Description: p.Description,
				DryRunParam: p.DryRunParam,
			}, true
		},
		Start: func(appName string) (governance.AppStartFacts, bool) {
			app, ok := find(appName)
			if !ok {
				return governance.AppStartFacts{}, false
			}
			start, ok := apps.ProcessStartOf(app)
			if !ok {
				return governance.AppStartFacts{}, false
			}
			return governance.AppStartFacts{CommandLine: start.CommandLine(), Dir: start.Dir, EnvNames: start.EnvNames()}, true
		},
		Previewed: func(appName string) []string {
			app, ok := find(appName)
			if !ok {
				return nil
			}
			var names []string
			for _, action := range app.Exports {
				p, ok := apps.ProcessActionPolicyOf(app, action)
				if !ok || !p.Mutating {
					continue
				}
				if p.Risk == "high" || p.Risk == "critical" {
					names = append(names, action)
				}
			}
			return names
		},
	}
}
