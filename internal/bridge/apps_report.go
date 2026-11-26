package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"agentgo/internal/apps"
)

// AppListText renders the apps a person can read: what each one is, what it can do, and which of them are
// programs that described themselves in their own directory.
func (s *AppService) AppListText() string {
	if s.rt == nil || s.rt.appStore == nil {
		return "应用: （运行时不可用）\n"
	}
	list, err := s.rt.appStore.List(context.Background(), 200)
	if err != nil {
		return "应用: " + err.Error() + "\n"
	}
	if len(list) == 0 {
		return "应用: 还没有。程序可以在自己目录里放一个 agentgo-app.json 自我声明，然后 agentgo-cli apps --scan 看能不能被发现。\n"
	}
	sorted := append([]apps.InnerApp(nil), list...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	var b strings.Builder
	fmt.Fprintf(&b, "应用（%d 个）\n", len(sorted))
	for _, a := range sorted {
		state := "启用"
		if !a.Enabled {
			state = "已关闭"
		}
		fmt.Fprintf(&b, "\n  %-24s %-9s %s\n", a.Name, a.Kind, state)
		if a.Description != "" {
			fmt.Fprintf(&b, "  %-24s %s\n", "", oneLineText(a.Description, 100))
		}
		m := apps.ManifestFor(a)
		if len(m.Actions) > 0 {
			names := make([]string, 0, len(m.Actions))
			for _, act := range m.Actions {
				names = append(names, act.Name)
			}
			fmt.Fprintf(&b, "  %-24s 能做: %s\n", "", strings.Join(names, ", "))
		}
		// A process app's address is where it actually is; without it nobody can check whether it is up.
		if base := a.Metadata["process.base_url"]; base != "" {
			fmt.Fprintf(&b, "  %-24s 地址: %s\n", "", base)
		}
	}
	return b.String()
}

// AppScanReport scans the configured directories and reports what it found, without importing.
//
// Discovering without importing is the point: "I put the file there and nothing happened" is the first
// thing that goes wrong, and it has several causes (wrong directory, wrong name, a validation error, a
// duplicate) that this separates.
func (s *AppService) AppScan() map[string]any {
	if s.rt == nil {
		return map[string]any{"success": false, "error": "运行时不可用"}
	}
	dirs := s.rt.declaredAppDirs()
	found := apps.DiscoverApps(dirs)
	names := make([]string, 0, len(found.Apps))
	for _, d := range found.Apps {
		names = append(names, d.Name)
	}
	sort.Strings(names)
	out := map[string]any{
		"success": true,
		"dirs":    dirs,
		"found":   names,
	}
	if len(found.Problems) > 0 {
		out["problems"] = found.Problems
	}
	out["text"] = appScanTextOf(out)
	return out
}

// appScanTextOf renders a scan report that was already computed.
func appScanTextOf(out map[string]any) string {
	if ok, _ := out["success"].(bool); !ok {
		if e, _ := out["error"].(string); e != "" {
			return "扫描: " + e + "\n"
		}
		return "扫描: 失败\n"
	}
	var b strings.Builder
	b.WriteString("扫描目录:\n")
	if dirs, ok := out["dirs"].([]string); ok {
		for _, d := range dirs {
			b.WriteString("  " + d + "\n")
		}
	}
	if names, ok := out["found"].([]string); ok {
		if len(names) == 0 {
			b.WriteString("\n没有发现 agentgo-app.json。\n")
		} else {
			fmt.Fprintf(&b, "\n发现 %d 个:\n", len(names))
			for _, n := range names {
				b.WriteString("  " + n + "\n")
			}
		}
	}
	if problems, ok := out["problems"].(map[string]string); ok && len(problems) > 0 {
		b.WriteString("\n无法使用:\n")
		paths := make([]string, 0, len(problems))
		for p := range problems {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			fmt.Fprintf(&b, "  %s\n    %s\n", p, problems[p])
		}
	}
	return b.String()
}

// AppListJSON is AppListText as JSON, for a script.
func (s *AppService) AppListJSON() (string, error) {
	if s.rt == nil || s.rt.appStore == nil {
		return "", fmt.Errorf("运行时不可用")
	}
	list, err := s.rt.appStore.List(context.Background(), 200)
	if err != nil {
		return "", err
	}
	rows := make([]map[string]any, 0, len(list))
	for _, a := range list {
		rows = append(rows, map[string]any{
			"name": a.Name, "kind": a.Kind, "enabled": a.Enabled, "description": a.Description,
			"exports": a.Exports, "manifest": apps.ManifestFor(a),
			"base_url": a.Metadata["process.base_url"],
		})
	}
	b, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}
