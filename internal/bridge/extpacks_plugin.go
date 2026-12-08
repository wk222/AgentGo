package bridge

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/apps"
	"agentgo/internal/extpack"
	"agentgo/internal/plugin"
	"agentgo/internal/proactive"
	"agentgo/internal/tools"
	"agentgo/internal/userhooks"
	"agentgo/internal/workflow"
)

// ExtPackToolSource labels tools contributed by installed Extension Packs in governance audits.
const ExtPackToolSource = "extpack"

// extpacksPlugin loads enabled Extension Packs from <dataDir>/extensions and contributes:
//   - declared tools (governed via tools.Declare before registration)
//   - lifecycle hooks (merged into userhooks.Engine via SetExtraHooks)
//   - priority-ordered prompt sections (registered on agent.Runner with scoped dispose)
//   - extra skills and experts directories
//   - packaged workflows and inner apps (synced into workflow/app stores)
//
// Reloading this plugin updates every layer immediately at runtime.
func extpacksPlugin(rt *Runtime) (plugin.Plugin, bool) {
	if rt == nil || rt.DataDir() == "" {
		return plugin.Plugin{}, false
	}
	return plugin.Plugin{
		Name:     "extpacks",
		Inject:   []string{svcTools},
		Optional: []string{svcAgent, svcWorkflow, svcApps},
		Apply: func(c *plugin.Context) error {
			reg, err := plugin.Use[*tools.Registry](c, svcTools)
			if err != nil {
				return err
			}
			store := extpack.NewStore(rt.DataDir())
			bundle := store.ActiveContributions()

			for name, why := range bundle.ToolProblems {
				log.Printf("[extpacks] tool %s skipped: %s", name, why)
			}
			for _, hp := range bundle.HookProblems {
				log.Printf("[extpacks] hook %s: %s", hp.Where, hp.Message)
			}

			for _, tool := range bundle.Tools {
				decl := tool.Declaration()
				disposeDecl := tools.Declare(tools.Spec{
					Name:     decl.Name,
					Source:   ExtPackToolSource,
					Static:   true,
					Mutating: decl.Mutating,
					Risk:     tool.RiskLabel(),
				})
				c.Effect("declare:"+decl.Name, disposeDecl)
				reg.AddTool(tool)
				c.Contribute("tool", decl.Name, func() { reg.RemoveTool(decl.Name) })
			}

			runner, _ := plugin.Use[*agent.Runner](c, svcAgent)
			if runner == nil {
				runner = rt.AgentRunner()
			}
			if runner != nil {
				for _, ps := range bundle.PromptSections {
					sec := ps
					disposeSec := runner.RegisterPromptSection(agent.PromptSection{
						ID:       "extpack:" + sec.ID,
						Title:    sec.Title,
						Priority: sec.Priority,
						Render:   func(string) string { return sec.Content },
					})
					c.Effect("prompt:"+sec.ID, disposeSec)
				}
			}

			if hooks := rt.hooksEngine(); hooks != nil {
				hooks.SetExtraHooks(bundle.Hooks)
				c.Effect("clear-extpack-hooks", func() {
					if h := rt.hooksEngine(); h != nil {
						h.SetExtraHooks(userhooks.Config{})
					}
				})
			}

			rt.SetExtensionDirs(bundle.SkillDirs, bundle.ExpertDirs)
			c.Effect("clear-extpack-dirs", func() {
				rt.SetExtensionDirs(nil, nil)
			})

			extRules := make([]proactive.ExtensionProactiveRule, 0, len(bundle.ProactiveRules))
			for _, rr := range bundle.ProactiveRules {
				extRules = append(extRules, proactive.ExtensionProactiveRule{
					ID:              rr.Decl.ID,
					PackID:          rr.PackID,
					SignalKind:      rr.Decl.SignalKind,
					Match:           rr.Decl.Match,
					Task:            rr.Decl.Task,
					ActionKind:      rr.Decl.ActionKind,
					ActionBinding:   rr.Decl.ActionBinding,
					ActionTarget:    rr.Decl.ActionTarget,
					ExecutionPrompt: rr.Decl.ExecutionPrompt,
				})
			}
			rt.SetExtensionProactiveRules(extRules)
			c.Effect("clear-extpack-proactive-rules", func() {
				rt.SetExtensionProactiveRules(nil)
			})

			wfStore, _ := plugin.Use[*workflow.Store](c, svcWorkflow)
			if wfStore == nil {
				wfStore = rt.wfStore
			}
			if wfStore != nil {
				for _, rw := range bundle.Workflows {
					var def workflow.Definition
					if err := json.Unmarshal(rw.RawJSON, &def); err != nil {
						log.Printf("[extpacks] workflow %s: %v", rw.FilePath, err)
						continue
					}
					if def.ID == "" || def.Name == "" {
						continue
					}
					if def.Meta == nil {
						def.Meta = map[string]any{}
					}
					def.Meta["source"] = "extpack"
					def.Meta["pack_id"] = rw.PackID
					if err := wfStore.Save(def); err != nil {
						log.Printf("[extpacks] save workflow %s: %v", def.ID, err)
					}
				}
			}

			appStore, _ := plugin.Use[*apps.Store](c, svcApps)
			if appStore == nil {
				appStore = rt.appStore
			}
			if appStore != nil && len(bundle.Apps) > 0 {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				for _, ra := range bundle.Apps {
					name := strings.TrimSpace(ra.Decl.Name)
					if name == "" {
						continue
					}
					id := "ext-" + ra.PackID + "-" + name
					if existing, err := appStore.GetByName(ctx, name); err == nil && existing.ID != "" {
						id = existing.ID
					}
					kind := strings.TrimSpace(ra.Decl.Kind)
					if kind == "" {
						if ra.BundlePath != "" {
							kind = "ui"
						} else if ra.Decl.WorkflowID != "" {
							kind = "workflow"
						} else {
							kind = "agent"
						}
					}
					app := apps.InnerApp{
						ID:           id,
						Name:         name,
						Description:  ra.Decl.Description,
						Kind:         kind,
						WorkflowID:   ra.Decl.WorkflowID,
						SystemPrompt: ra.Decl.SystemPrompt,
						BundlePath:   ra.BundlePath,
						Exports:      ra.Decl.Exports,
						Enabled:      true,
						Metadata:     map[string]string{"source": "extpack", "pack_id": ra.PackID},
					}
					if err := appStore.Upsert(ctx, app); err != nil {
						log.Printf("[extpacks] upsert app %s: %v", name, err)
					}
				}
			}

			if len(bundle.Harnesses) > 0 {
				for _, rh := range bundle.Harnesses {
					decl := rh.Decl
					dispose := agent.RegisterHarness(agent.Harness{
						ID:      decl.ID,
						Name:    decl.Name,
						Label:   decl.Label,
						Desc:    decl.Desc,
						Profile: agent.ModeProfile(decl.Profile),
						Canvas:  agent.ExecutionCanvas(decl.Canvas),
					})
					c.Contribute("harness", decl.ID, dispose)
				}
			}

			if len(bundle.Subagents) > 0 {
				if reg := rt.subagentRegistry(); reg != nil {
					sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
					for _, rs := range bundle.Subagents {
						subID := strings.TrimSpace(rs.Decl.ID)
						if subID == "" {
							subID = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(rs.Decl.Name), " ", "-"))
						}
						_, uerr := reg.Upsert(sctx, agent.SubagentDef{
							ID:           "ext-" + rs.PackID + "-" + subID,
							Name:         rs.Decl.Name,
							Role:         rs.Decl.Role,
							SystemPrompt: rs.Decl.SystemPrompt,
							ModelHint:    rs.Decl.ModelHint,
							Enabled:      true,
						})
						if uerr != nil {
							log.Printf("[extpacks] upsert subagent %s: %v", rs.Decl.Name, uerr)
						}
					}
					scancel()
				}
			}

			rt.SyncExtensionServices(bundle.Services)
			c.Effect("stop-extpack-services", func() {
				rt.StopExtensionServices()
			})

			rt.SetExtensionLLMPresets(bundle.LLMPresets)
			c.Effect("clear-extpack-llm-presets", func() {
				rt.SetExtensionLLMPresets(nil)
			})

			if bundle.PackCount > 0 {
				log.Printf("[extpacks] %d pack(s) active: %d tools, %d hooks, %d prompt sections, %d workflows, %d apps, %d harnesses, %d subagents, %d proactive rules, %d services, %d llm presets, %d skill dirs, %d expert dirs",
					bundle.PackCount, len(bundle.Tools), bundle.Hooks.Count(), len(bundle.PromptSections), len(bundle.Workflows), len(bundle.Apps), len(bundle.Harnesses), len(bundle.Subagents), len(bundle.ProactiveRules), len(bundle.Services), len(bundle.LLMPresets), len(bundle.SkillDirs), len(bundle.ExpertDirs))
			}
			return nil
		},
	}, true
}
