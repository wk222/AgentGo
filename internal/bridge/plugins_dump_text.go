package bridge

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"agentgo/internal/plugin"
)

// WritePluginManifest writes the manifest for the plugins this build has. It is how a person gets a
// manifest to edit: hand-writing one requires knowing every plugin name, which is the list they are
// trying to see.
//
// Existing settings and disabled flags are carried over. Regenerating the file must not discard what
// someone configured; a manifest is a thing people edit, not a cache to rebuild.
func (s *AppService) WritePluginManifest() (string, error) {
	if s.rt == nil {
		return "", errors.New("运行时不可用，无法写入插件清单")
	}
	dataDir := s.rt.DataDir()
	path := plugin.ManifestPath(dataDir)
	if path == "" {
		return "", errors.New("没有数据目录，无法写入插件清单")
	}
	var previous plugin.Manifest
	if m, err := plugin.LoadManifest(path); err == nil {
		previous = m
	}

	var entries []plugin.ManifestEntry
	if s.plugins != nil {
		for _, st := range s.plugins.Statuses() {
			e := plugin.ManifestEntry{Name: st.Name}
			if old, ok := previous.Entry(st.Name); ok {
				e.Disabled = old.Disabled
				e.Settings = old.Settings
				e.Note = old.Note
			}
			if st.Disabled {
				e.Disabled = true
			}
			entries = append(entries, e)
		}
	}
	// Entries for plugins this build does not have are kept: the manifest may travel between
	// installs, and dropping them would silently lose the other machine's composition.
	known := map[string]struct{}{}
	for _, e := range entries {
		known[e.Name] = struct{}{}
	}
	for _, old := range previous.Plugins {
		if _, ok := known[old.Name]; !ok {
			entries = append(entries, old)
		}
	}

	// Sorted by name so two runs produce the same file and a diff shows only real changes. Registration
	// order is not stable enough to write to disk: it depends on which optional plugins happen to be
	// enabled.
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })

	m := plugin.Manifest{Version: 1, Plugins: entries}
	if err := m.Save(path); err != nil {
		return "", err
	}
	return path, nil
}

// PluginDumpText renders PluginDump for a person. It is separate from the map form because the two
// audiences want different things: a script wants the structure, and a person debugging "why is this
// plugin not running" wants the needs listed beside the answer.
func (s *AppService) PluginDumpText() string {
	d := s.PluginDump()
	var b strings.Builder

	if ok, _ := d["success"].(bool); !ok {
		if e, _ := d["error"].(string); e != "" {
			return "插件树不可用: " + e + "\n"
		}
		return "插件树不可用\n"
	}

	path, _ := d["manifest_path"].(string)
	if path == "" {
		b.WriteString("清单: （没有数据目录，使用内置列表）\n")
	} else if e, _ := d["manifest_error"].(string); e != "" {
		fmt.Fprintf(&b, "清单: %s\n  读取失败: %s\n  正在使用内置列表。\n", path, e)
	} else if m, ok := d["manifest"].(plugin.Manifest); ok && len(m.Plugins) > 0 {
		fmt.Fprintf(&b, "清单: %s（%d 项）\n", path, len(m.Plugins))
	} else {
		fmt.Fprintf(&b, "清单: %s（不存在，使用内置列表）\n", path)
	}

	nodes, _ := d["nodes"].([]plugin.Status)
	if len(nodes) > 0 {
		b.WriteString("\n插件\n")
		sorted := append([]plugin.Status(nil), nodes...)
		sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
		for _, n := range sorted {
			line := fmt.Sprintf("  %-24s %s", n.Name, n.State)
			if n.Protected {
				line += "  [protected]"
			}
			if n.Disabled {
				line += "  [disabled]"
			}
			if n.Error != "" {
				line += "  " + oneLineText(n.Error, 80)
			}
			b.WriteString(line + "\n")
			if len(n.Inject) > 0 {
				fmt.Fprintf(&b, "  %-24s 需要: %s\n", "", strings.Join(n.Inject, ", "))
			}
			if len(n.Provides) > 0 {
				fmt.Fprintf(&b, "  %-24s 提供: %s\n", "", strings.Join(n.Provides, ", "))
			}
			if len(n.Missing) > 0 {
				fmt.Fprintf(&b, "  %-24s 缺少: %s\n", "", strings.Join(n.Missing, ", "))
			}
		}
	}

	// An unmet need is the usual reason a plugin is skipped, so it gets its own list rather than
	// being something the reader has to derive from two columns.
	var unresolved []plugin.Edge
	if edges, ok := d["edges"].([]plugin.Edge); ok {
		for _, e := range edges {
			if !e.Resolved {
				unresolved = append(unresolved, e)
			}
		}
	}
	if len(unresolved) > 0 {
		b.WriteString("\n未满足的依赖\n")
		for _, e := range unresolved {
			who := e.To
			if who == "" {
				who = "（无人提供）"
			}
			fmt.Fprintf(&b, "  %s 需要 %s，提供者 %s\n", e.From, e.Service, who)
		}
	}

	// Entries naming a plugin this build does not have. A manifest copied from another install will
	// mention some, and saying so is the difference between "it did nothing" and "it is not here".
	if missing, ok := d["manifest_missing"].([]string); ok && len(missing) > 0 {
		b.WriteString("\n清单里有、这一版没有的插件\n")
		for _, name := range missing {
			b.WriteString("  " + name + "\n")
		}
	}
	return b.String()
}

// oneLineText clips a message to one line for a column.
func oneLineText(s string, max int) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r", " "), "\n", " ")
	s = strings.TrimSpace(s)
	if len([]rune(s)) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}
