package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agentgo/internal/agent"
	"agentgo/internal/config"
	"agentgo/internal/plugin"
)

// Plugins exposes the plugin host (nil-safe accessors live on AppService).
func (s *AppService) Plugins() *plugin.Host { return s.plugins }

// ListPlugins reports every plugin's state, dependencies and last error.
func (s *AppService) ListPlugins() []plugin.Status {
	if s.plugins == nil {
		return []plugin.Status{}
	}
	return s.plugins.Statuses()
}

// PluginGraph is the actual dependency graph of the plugin host: every plugin
// with its state and failure reason, and every declared need with who provides
// it and whether it is available now. Frontends use it to show what runs and
// what is missing instead of guessing from a static list.
func (s *AppService) PluginGraph() plugin.Graph {
	if s.plugins == nil {
		return plugin.Graph{Nodes: []plugin.Status{}, Edges: []plugin.Edge{}}
	}
	return s.plugins.Graph()
}

// ReloadPlugin restarts a plugin and everything that depends on it (also retries failed ones).
func (s *AppService) ReloadPlugin(name string) map[string]any {
	return s.pluginOp(name, s.plugins.Reload)
}

// StopPlugin stops a plugin and its dependents; it stays off until ReloadPlugin.
func (s *AppService) StopPlugin(name string) map[string]any {
	return s.pluginOp(name, s.plugins.Stop)
}

func (s *AppService) pluginOp(name string, op func(string) error) map[string]any {
	if s.plugins == nil {
		return map[string]any{"success": false, "error": "plugin host unavailable"}
	}
	if err := op(name); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	st, _ := s.plugins.Status(name)
	return map[string]any{"success": true, "status": st}
}

// PluginDump describes the whole plugin tree as it actually is: every plugin's state and needs,
// whether each need is met right now, which manifest file is in effect, and which manifest entries
// name a plugin this build does not have.
//
// The last part matters more than it looks. A manifest that travelled between installs mentions
// plugins one of them lacks, and without this the difference between "that plugin did nothing" and
// "this build has never heard of it" is invisible.
func (s *AppService) PluginDump() map[string]any {
	out := map[string]any{"success": true}
	if s.plugins == nil {
		out["error"] = "plugin host unavailable"
		out["success"] = false
		return out
	}
	graph := s.plugins.Graph()
	out["nodes"] = graph.Nodes
	out["edges"] = graph.Edges

	dataDir := ""
	if s.rt != nil {
		dataDir = s.rt.DataDir()
	}
	path := plugin.ManifestPath(dataDir)
	out["manifest_path"] = path
	if m, err := plugin.LoadManifest(path); err == nil {
		out["manifest"] = m
		out["manifest_names"] = m.Names()
		known := make([]string, 0, len(graph.Nodes))
		for _, n := range graph.Nodes {
			known = append(known, n.Name)
		}
		out["manifest_missing"] = m.Missing(known)
	} else {
		// A broken manifest is reported, not hidden: it is why the composition is not the one
		// someone wrote.
		out["manifest_error"] = err.Error()
	}
	return out
}

// SetPluginEnabled stops or reloads an optional built-in plugin and persists the
// enabled/disabled choice in <dataDir>/config.json (plugins.disabled) so it survives restart.
func (s *AppService) SetPluginEnabled(name string, enabled bool) map[string]any {
	name = strings.TrimSpace(name)
	if s == nil || s.plugins == nil {
		return map[string]any{"success": false, "error": "plugin host unavailable"}
	}
	if name == "" {
		return map[string]any{"success": false, "error": "plugin name required"}
	}
	var opErr error
	if enabled {
		opErr = s.plugins.Reload(name)
	} else {
		opErr = s.plugins.Stop(name)
	}
	if opErr != nil {
		return map[string]any{"success": false, "error": opErr.Error()}
	}

	persisted := false
	if s.rt != nil && strings.TrimSpace(s.rt.DataDir()) != "" {
		if err := persistPluginDisabled(configPath(s.rt.DataDir()), name, !enabled); err == nil {
			persisted = true
		}
	}
	st, _ := s.plugins.Status(name)
	return map[string]any{
		"success":   true,
		"enabled":   enabled,
		"persisted": persisted,
		"status":    st,
	}
}

func persistPluginDisabled(cfgFile, pluginName string, disable bool) error {
	doc := map[string]any{}
	if raw, err := os.ReadFile(cfgFile); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &doc)
	}
	pluginsObj, _ := doc["plugins"].(map[string]any)
	if pluginsObj == nil {
		pluginsObj = map[string]any{}
	}
	var disabled []string
	if rawList, ok := pluginsObj["disabled"].([]any); ok {
		for _, v := range rawList {
			if str, ok := v.(string); ok {
				str = strings.TrimSpace(str)
				if str != "" && !slices.Contains(disabled, str) {
					disabled = append(disabled, str)
				}
			}
		}
	}
	if disable {
		if !slices.Contains(disabled, pluginName) {
			disabled = append(disabled, pluginName)
		}
	} else {
		filtered := make([]string, 0, len(disabled))
		for _, item := range disabled {
			if item != pluginName {
				filtered = append(filtered, item)
			}
		}
		disabled = filtered
	}
	pluginsObj["disabled"] = disabled
	doc["plugins"] = pluginsObj
	if err := os.MkdirAll(filepath.Dir(cfgFile), 0o755); err != nil {
		return err
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(cfgFile, append(out, '\n'), 0o644)
}

// GetArmorBreakStatus reports current 破甲 (armor-break) activation mode and prompt-confirm setting.
func (s *AppService) GetArmorBreakStatus() map[string]any {
	mode := "auto"
	if on, set := config.ArmorBreak.Lookup(); set {
		if on {
			mode = "on"
		} else {
			mode = "off"
		}
	}
	confirm := config.ArmorConfirm.On()
	currentProfile := ""
	activeForCurrent := false
	if s != nil && s.rt != nil {
		if r := s.rt.AgentRunner(); r != nil {
			sm := r.SessionMode()
			currentProfile = string(sm.Profile)
			activeForCurrent = sm.ArmorBreakActive()
		}
	}
	return map[string]any{
		"success":            true,
		"name":               agent.ArmorBreakPluginName,
		"visibility":         "public",
		"mode":               mode,
		"confirm":            confirm,
		"current_profile":    currentProfile,
		"active_for_current": activeForCurrent,
		"reverse_active":     agent.ArmorBreakActiveFor(agent.ModeReverse),
	}
}

// SetArmorBreakConfig updates 破甲 (armor-break) override mode (auto | on | off) and confirmation prompt behavior.
func (s *AppService) SetArmorBreakConfig(mode string, confirm bool) map[string]any {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "on":
		config.ArmorBreak.Set(true)
	case "off":
		config.ArmorBreak.Set(false)
	case "auto":
		config.ArmorBreak.Clear()
	default:
		return map[string]any{"success": false, "error": "mode must be auto, on, or off"}
	}
	config.ArmorConfirm.Set(confirm)
	return s.GetArmorBreakStatus()
}
