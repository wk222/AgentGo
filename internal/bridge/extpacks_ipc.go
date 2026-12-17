package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/apps"
	"agentgo/internal/extpack"
)

func (s *AppService) extpackStore() *extpack.Store {
	if s == nil || s.rt == nil {
		return nil
	}
	dataDir := s.rt.DataDir()
	if dataDir == "" {
		return nil
	}
	return extpack.NewStore(dataDir)
}

func (s *AppService) reloadExtpacksPlugin() {
	if s != nil && s.plugins != nil {
		_ = s.plugins.Reload("extpacks")
	}
}

// ListExtensionPacks returns installed Extension Packs from <dataDir>/extensions.
func (s *AppService) ListExtensionPacks() map[string]any {
	store := s.extpackStore()
	if store == nil {
		return map[string]any{"success": false, "error": "扩展存储不可用", "packs": []extpack.InstalledExtension{}}
	}
	packs, err := store.List()
	if err != nil {
		return map[string]any{"success": false, "error": err.Error(), "dir": store.Dir(), "packs": []extpack.InstalledExtension{}}
	}
	enabled := 0
	for _, p := range packs {
		if p.Enabled {
			enabled++
		}
	}
	return map[string]any{
		"success": true,
		"dir":     store.Dir(),
		"packs":   packs,
		"total":   len(packs),
		"enabled": enabled,
	}
}

// InstallExtensionPack installs an Extension Pack from a local directory or Git repository URL
// (optionally selecting a subdirectory), syncs any declared MCP connectors, and hot-reloads extpacks.
func (s *AppService) InstallExtensionPack(source string, subdir string) map[string]any {
	store := s.extpackStore()
	if store == nil {
		return map[string]any{"success": false, "error": "扩展存储不可用"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pack, err := store.Install(ctx, source, subdir)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	s.syncInstalledPackMCP(pack.ID, store)
	s.reloadExtpacksPlugin()
	return map[string]any{"success": true, "pack": pack}
}

func (s *AppService) syncInstalledPackMCP(packID string, store *extpack.Store) {
	if s == nil || store == nil {
		return
	}
	bundle := store.ActiveContributions()
	for _, item := range bundle.MCPServers {
		if item.PackID != packID {
			continue
		}
		d := item.Decl
		kind := strings.TrimSpace(d.Kind)
		if kind == "" {
			if strings.TrimSpace(d.URL) != "" {
				kind = "remote"
			} else {
				kind = "local"
			}
		}
		_, _ = s.SaveMCPConnector(MCPConnectorRequest{
			Create:      true,
			Name:        d.Name,
			Kind:        kind,
			Description: d.Description,
			Command:     d.Command,
			Args:        d.Args,
			URL:         d.URL,
			Transport:   d.Transport,
			Enabled:     true,
		})
	}
}

// SetExtensionPackEnabled toggles an installed Extension Pack and hot-reloads runtime contributions.
func (s *AppService) SetExtensionPackEnabled(id string, enabled bool) map[string]any {
	store := s.extpackStore()
	if store == nil {
		return map[string]any{"success": false, "error": "扩展存储不可用"}
	}
	if err := store.SetEnabled(id, enabled); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	s.reloadExtpacksPlugin()
	return map[string]any{"success": true, "id": id, "enabled": enabled}
}

// UninstallExtensionPack removes an installed Extension Pack and hot-reloads runtime contributions.
func (s *AppService) UninstallExtensionPack(id string) map[string]any {
	store := s.extpackStore()
	if store == nil {
		return map[string]any{"success": false, "error": "扩展存储不可用"}
	}
	if err := store.Uninstall(id); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	releasePackAssets(ctx, s.rt.wfStore, s.rt.appStore, id)
	s.reloadExtpacksPlugin()
	return map[string]any{"success": true, "id": id}
}

// ReloadExtensionPacks reloads all active Extension Packs at runtime.
func (s *AppService) ReloadExtensionPacks() map[string]any {
	s.reloadExtpacksPlugin()
	return s.ListExtensionPacks()
}

// ListExtensionRegistry reads an extension catalog (registry.json) and merges local install states.
func (s *AppService) ListExtensionRegistry(source string) map[string]any {
	store := s.extpackStore()
	if store == nil {
		return map[string]any{"success": false, "error": "扩展存储不可用", "entries": []extpack.RegistryEntry{}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cat, err := store.LoadRegistry(ctx, source)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error(), "entries": []extpack.RegistryEntry{}}
	}
	return map[string]any{
		"success":     true,
		"source":      cat.Source,
		"repo_source": cat.RepoSource,
		"updated_at":  cat.UpdatedAt,
		"entries":     cat.Entries,
	}
}

type exportPackReqDTO struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	Description   string   `json:"description"`
	Author        string   `json:"author"`
	Category      string   `json:"category"`
	OutputDir     string   `json:"output_dir"`
	PromptTitle   string   `json:"prompt_title"`
	PromptContent string   `json:"prompt_content"`
	WorkflowIDs   []string `json:"workflow_ids"`
	AppNames      []string `json:"app_names"`
	ExpertIDs     []string `json:"expert_ids"`
	SkillRefs     []string `json:"skill_refs"`
	InstallAfter  bool     `json:"install_after"`
}

// ExportExtensionPack bundles chosen local workflows, inner apps, experts, skills, and prompt rules
// into a distributable Extension Pack folder, optionally installing it immediately.
func (s *AppService) ExportExtensionPack(reqJSON string) map[string]any {
	var dto exportPackReqDTO
	if err := json.Unmarshal([]byte(reqJSON), &dto); err != nil {
		return map[string]any{"success": false, "error": fmt.Sprintf("请求 JSON 无效: %v", err)}
	}
	store := s.extpackStore()
	outDir := strings.TrimSpace(dto.OutputDir)
	if outDir == "" && s.rt != nil && s.rt.DataDir() != "" {
		outDir = filepath.Join(s.rt.DataDir(), "exported-extensions")
	}

	req := extpack.ExportRequest{
		ID:                   dto.ID,
		Name:                 dto.Name,
		Version:              dto.Version,
		Description:          dto.Description,
		Author:               dto.Author,
		Category:             dto.Category,
		OutputDir:            outDir,
		PromptSectionTitle:   dto.PromptTitle,
		PromptSectionContent: dto.PromptContent,
		Workflows:            map[string][]byte{},
		Experts:              map[string]string{},
		Skills:               map[string]string{},
	}

	if s.rt != nil && s.rt.wfStore != nil {
		for _, wfID := range dto.WorkflowIDs {
			wfID = strings.TrimSpace(wfID)
			if wfID == "" {
				continue
			}
			def, err := s.rt.wfStore.Get(wfID)
			if err != nil {
				continue
			}
			raw, err := json.MarshalIndent(def, "", "  ")
			if err != nil {
				continue
			}
			req.Workflows[wfID] = append(raw, '\n')
		}
	}

	if s.rt != nil && s.rt.appStore != nil && len(dto.AppNames) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		for _, appName := range dto.AppNames {
			appName = strings.TrimSpace(appName)
			if appName == "" {
				continue
			}
			app, err := s.rt.appStore.GetByName(ctx, appName)
			if err != nil {
				continue
			}
			req.Apps = append(req.Apps, extpack.ExportAppSource{
				Decl: extpack.AppDecl{
					Name:         app.Name,
					Description:  app.Description,
					Kind:         app.Kind,
					WorkflowID:   app.WorkflowID,
					SystemPrompt: app.SystemPrompt,
					Exports:      app.Exports,
				},
				SourceBundleDir: app.BundlePath,
			})
		}
		cancel()
	}

	if s.rt != nil && len(dto.ExpertIDs) > 0 {
		lib := s.rt.expertLibrary()
		for _, eid := range dto.ExpertIDs {
			e, ok := lib.Get(eid)
			if !ok {
				continue
			}
			if e.Path != "" {
				if raw, err := os.ReadFile(e.Path); err == nil {
					req.Experts[e.ID] = string(raw)
					continue
				}
			}
			req.Experts[e.ID] = fmt.Sprintf("---\nname: %s\nsummary: %s\ncategory: %s\n---\n%s\n", e.Name, e.Summary, e.Category, e.Rules)
		}
	}

	if s.rt != nil && s.rt.skillLoader != nil && len(dto.SkillRefs) > 0 {
		for _, ref := range dto.SkillRefs {
			ref = strings.TrimSpace(strings.TrimPrefix(ref, "skill:"))
			if ref == "" {
				continue
			}
			sk, ok := s.rt.skillLoader.Get("skill:" + ref)
			if !ok {
				continue
			}
			if sk.Path != "" && !strings.HasPrefix(sk.Path, "builtin:") {
				if raw, err := os.ReadFile(sk.Path); err == nil {
					req.Skills[sk.Name] = string(raw)
					continue
				}
			}
			req.Skills[sk.Name] = fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n%s\n", sk.Name, sk.Description, sk.Content)
		}
	}

	destDir, manifest, err := extpack.ExportPack(req)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}

	installed := false
	if dto.InstallAfter && store != nil {
		if _, err := store.InstallFromDir(destDir, "local-export"); err == nil {
			installed = true
			s.reloadExtpacksPlugin()
		}
	}
	return map[string]any{
		"success":   true,
		"dir":       destDir,
		"manifest":  manifest,
		"installed": installed,
	}
}

// GetUnifiedCapabilityHub returns a single consolidated snapshot across experts, skills, workflows,
// micro-apps, extension packs, active prompt sections, and pending open-loop proactive items.
func (s *AppService) GetUnifiedCapabilityHub() map[string]any {
	expertsOut := []map[string]any{}
	skillsOut := []map[string]any{}
	workflowsOut := []map[string]any{}
	appsOut := []map[string]any{}
	packsOut := []extpack.InstalledExtension{}
	promptsOut := []string{}
	openLoopsOut := []any{}
	connectorsCount := 0

	if s != nil && s.rt != nil {
		for _, e := range s.rt.expertLibrary().Experts {
			expertsOut = append(expertsOut, map[string]any{
				"id":       e.ID,
				"name":     e.Name,
				"summary":  e.Summary,
				"category": e.Category,
				"source":   string(e.Source),
				"starters": e.Starters,
			})
		}

		s.rt.mu.RLock()
		sl := s.rt.skillLoader
		s.rt.mu.RUnlock()
		if sl != nil {
			for _, sk := range sl.List() {
				skillsOut = append(skillsOut, map[string]any{
					"id":          sk.ID,
					"name":        sk.Name,
					"description": sk.Description,
					"scope":       sk.Scope,
				})
			}
		}

		if s.rt.wfStore != nil {
			if list, err := s.rt.wfStore.List(); err == nil {
				for _, wf := range list {
					workflowsOut = append(workflowsOut, map[string]any{
						"id":          wf.ID,
						"name":        wf.Name,
						"description": wf.Description,
						"node_count":  len(wf.Nodes),
					})
				}
			}
		}

		if s.rt.appStore != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if list, err := s.rt.appStore.List(ctx, 100); err == nil {
				for _, a := range list {
					if a.Enabled {
						appsOut = append(appsOut, appSummaryDTO(a))
					}
				}
			}
			cancel()
		}

		if store := s.extpackStore(); store != nil {
			if list, err := store.List(); err == nil {
				packsOut = list
			}
			bundle := store.ActiveContributions()
			for _, ps := range bundle.PromptSections {
				title := ps.Title
				if title == "" {
					title = ps.ID
				}
				promptsOut = append(promptsOut, title)
			}
		}
	}

	if s != nil {
		if inbox := s.ListProactiveInbox(5, false); inbox != nil {
			if items, ok := inbox["items"].([]any); ok {
				openLoopsOut = items
			} else if rawBytes, err := json.Marshal(inbox["items"]); err == nil {
				var parsed []any
				if json.Unmarshal(rawBytes, &parsed) == nil {
					openLoopsOut = parsed
				}
			}
		}
		if mcps, err := s.ListMCPConnectors(); err == nil {
			for _, c := range mcps.Connectors {
				if c.Enabled {
					connectorsCount++
				}
			}
		}
		for _, ch := range s.GetIMStatus().Channels {
			if ch.Enabled {
				connectorsCount++
			}
		}
	}

	sm := agent.DefaultSessionMode()
	if s != nil && s.rt != nil {
		if r := s.rt.AgentRunner(); r != nil {
			sm = r.SessionMode()
		}
	}
	activePacksCount := 0
	for _, p := range packsOut {
		if p.Enabled {
			activePacksCount++
		}
	}
	proactiveEnabled := false
	autonomousEnabled := false
	if s != nil && s.rt != nil {
		st := s.rt.ProactiveSettings()
		proactiveEnabled = st.Enabled && !st.IsPaused(storeNow())
		autonomousEnabled = st.AutonomousEnabled
	}
	harness := sm.Harness()

	return map[string]any{
		"success":              true,
		"experts":              expertsOut,
		"skills":               skillsOut,
		"workflows":            workflowsOut,
		"apps":                 appsOut,
		"extension_packs":      packsOut,
		"active_prompt_titles": promptsOut,
		"open_loops":           openLoopsOut,
		"connectors_count":     connectorsCount,
		"effective_harness": map[string]any{
			"harness_id":         harness.ID,
			"harness_label":      harness.Label,
			"profile":            string(sm.Profile),
			"canvas":             string(sm.Canvas),
			"max_iterations":     sm.MaxIterations(),
			"active_packs_count": activePacksCount,
			"proactive_enabled":  proactiveEnabled,
			"autonomous_enabled": autonomousEnabled,
		},
		"harnesses": agent.Harnesses(),
	}
}

func appSummaryDTO(a apps.InnerApp) map[string]any {
	return map[string]any{
		"id":          a.ID,
		"name":        a.Name,
		"description": a.Description,
		"kind":        a.Kind,
		"enabled":     a.Enabled,
	}
}

// ListExtensionServices returns runtime health statuses of background services managed by extensions.
func (s *AppService) ListExtensionServices() map[string]any {
	if s == nil || s.rt == nil {
		return map[string]any{"success": false, "error": "runtime unavailable", "services": []extpack.ServiceStatus{}}
	}
	return map[string]any{
		"success":  true,
		"services": s.rt.ExtensionServiceStatuses(),
	}
}

// RestartExtensionService restarts a managed background service declared by an installed extension.
func (s *AppService) RestartExtensionService(packID, serviceID string) map[string]any {
	if s == nil || s.rt == nil {
		return map[string]any{"success": false, "error": "runtime unavailable"}
	}
	st, err := s.rt.RestartExtensionService(packID, serviceID)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error(), "service": st}
	}
	return map[string]any{"success": true, "service": st}
}

// ListExtensionLLMPresets returns safe metadata for LLM provider presets contributed by extensions.
func (s *AppService) ListExtensionLLMPresets() map[string]any {
	if s == nil || s.rt == nil {
		return map[string]any{"success": false, "error": "runtime unavailable", "presets": []map[string]any{}}
	}
	raw := s.rt.ExtensionLLMPresets()
	out := make([]map[string]any, 0, len(raw))
	for _, p := range raw {
		hasKeySrc := strings.TrimSpace(p.Decl.APIKeyEnv) != "" ||
			strings.TrimSpace(p.Decl.APIKeyFile) != "" ||
			strings.TrimSpace(p.Decl.APIKeyURL) != ""
		models := p.Decl.Models
		if models == nil {
			models = []string{}
		}
		out = append(out, map[string]any{
			"pack_id":        p.PackID,
			"id":             p.Decl.ID,
			"name":           p.Decl.Name,
			"description":    p.Decl.Description,
			"api_base":       p.Decl.APIBase,
			"default_model":  p.Decl.DefaultModel,
			"models":         models,
			"service_id":     p.Decl.ServiceID,
			"has_key_source": hasKeySrc,
		})
	}
	return map[string]any{
		"success": true,
		"presets": out,
	}
}

// ApplyExtensionLLMPreset ensures any linked extension service is ready, resolves the preset's
// API key on the backend without returning it to the UI, and saves the LLM config.
func (s *AppService) ApplyExtensionLLMPreset(packID, presetID, modelOverride string) map[string]any {
	if s == nil || s.rt == nil {
		return map[string]any{"success": false, "error": "runtime unavailable"}
	}
	var found *extpack.ResolvedLLMPreset
	for _, p := range s.rt.ExtensionLLMPresets() {
		if p.PackID == strings.TrimSpace(packID) && p.Decl.ID == strings.TrimSpace(presetID) {
			cp := p
			found = &cp
			break
		}
	}
	if found == nil {
		return map[string]any{"success": false, "error": fmt.Sprintf("未找到扩展模型预设 %s/%s", packID, presetID)}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if svcID := strings.TrimSpace(found.Decl.ServiceID); svcID != "" {
		if err := s.rt.EnsureExtensionServiceReady(ctx, found.PackID, svcID, 12*time.Second); err != nil {
			return map[string]any{"success": false, "error": err.Error()}
		}
	}
	resolvedKey, err := extpack.ResolvePresetAPIKey(ctx, *found)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	model := strings.TrimSpace(modelOverride)
	if model == "" {
		model = strings.TrimSpace(found.Decl.DefaultModel)
	}
	if model == "" && len(found.Decl.Models) > 0 {
		model = strings.TrimSpace(found.Decl.Models[0])
	}
	cur := s.rt.LLMConfig()
	if resolvedKey == "" && sameURLHost(cur.APIBase, found.Decl.APIBase) {
		resolvedKey = cur.APIKey
	}
	nextCfg := LLMConfig{
		APIBase:         strings.TrimSpace(found.Decl.APIBase),
		APIKey:          resolvedKey,
		Model:           model,
		FallbackModel:   cur.FallbackModel,
		ContextWindow:   cur.ContextWindow,
		MaxOutputTokens: cur.MaxOutputTokens,
	}
	if err := s.rt.SetLLMConfig(nextCfg); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{
		"success":     true,
		"api_base":    nextCfg.APIBase,
		"model":       nextCfg.Model,
		"api_key_set": nextCfg.APIKey != "",
	}
}

func sameURLHost(a, b string) bool {
	ua, ea := url.Parse(strings.TrimSpace(a))
	ub, eb := url.Parse(strings.TrimSpace(b))
	if ea != nil || eb != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Host, ub.Host)
}
