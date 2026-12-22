package bridge

import (
	"context"
	"log"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/apps"
	"agentgo/internal/extpack"
	"agentgo/internal/plugin"
	"agentgo/internal/proactive"
	"agentgo/internal/subagentoverlay"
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
				disposeDecl := reg.Declare(tools.Spec{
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
					mirrorPackWorkflow(wfStore, rw)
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
					mirrorPackApp(ctx, appStore, ra)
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
					overlay, oerr := subagentoverlay.Load(rt.DataDir())
					if oerr != nil {
						log.Printf("[extpacks] subagent overlay unreadable, packs' own prompts run: %v", oerr)
					}
					for _, rs := range bundle.Subagents {
						_, uerr := reg.Upsert(sctx, extensionMemberDef(rs, overlay))
						if uerr != nil {
							log.Printf("[extpacks] upsert subagent %s: %v", rs.Decl.Name, uerr)
						}
					}
					scancel()
					rt.syncTeamExpertsLogged()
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

// extensionMemberDef is the member a pack declares, as the registry stores it. An agent member's prompt can be
// overridden by the person (overlay); a scripted member (kind app/tool) has no prompt to override and keeps the
// default request fields the pack gave it.
func extensionMemberDef(rs extpack.ResolvedSubagent, overlay map[string]subagentoverlay.Entry) agent.SubagentDef {
	subID := strings.TrimSpace(rs.Decl.ID)
	if subID == "" {
		subID = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(rs.Decl.Name), " ", "-"))
	}
	defID := "ext-" + rs.PackID + "-" + subID
	def := agent.SubagentDef{
		ID:           defID,
		Name:         rs.Decl.Name,
		Role:         rs.Decl.Role,
		SystemPrompt: subagentoverlay.Resolve(overlay, defID, rs.Decl.SystemPrompt),
		ModelHint:    rs.Decl.ModelHint,
		Enabled:      true,
		Kind:         rs.Decl.Kind,
		App:          rs.Decl.App,
		Action:       rs.Decl.Action,
		Tool:         rs.Decl.Tool,
	}
	if args := strings.TrimSpace(string(rs.Decl.Args)); args != "null" {
		def.Args = args
	}
	return def
}
