package bridge

import "agentgo/internal/plugin"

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
