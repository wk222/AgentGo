package bridge

import (
	"errors"
	"fmt"
	"log"
	"os"

	"agentgo/internal/declaredtool"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

// declaredtoolsPlugin contributes the tools described in tools.json.
//
// The important part is not the loading, it is that every tool goes through tools.Declare before it is
// added, exactly like a built-in one. Without that call governance has no traits for the name, so the
// risk is unknown, the mutating flag is unknown, and the approval policy cannot say whether to ask. A
// declaration cannot be more permissive than a built-in tool, and the only way to guarantee that is to
// use the same gate.
//
// The plugin is optional in the same sense as the others: no file means no tools, and a file that fails
// to load is reported through the status view rather than stopping the app.
func declaredtoolsPlugin(dataDir string) (plugin.Plugin, bool) {
	path := declaredtool.ToolsPath(dataDir)
	if path == "" {
		return plugin.Plugin{}, false
	}
	return plugin.Plugin{
		Name:   "declaredtools",
		Inject: []string{svcTools},
		Apply: func(c *plugin.Context) error {
			reg, err := plugin.Use[*tools.Registry](c, svcTools)
			if err != nil {
				return err
			}
			loaded := declaredtool.Load(dataDir)
			if loaded.Source == "" {
				// No file: the plugin is running but contributes nothing. That is a normal state, not a
				// failure, so it says so once and stays quiet.
				log.Printf("[declaredtools] no %s; no declared tools", declaredtool.ToolsFileName)
				return nil
			}
			for _, name := range loaded.ProblemNames() {
				// Reported, not dropped silently: the person who wrote the declaration needs to know why
				// their tool is missing, and "it did not appear" is not an explanation.
				log.Printf("[declaredtools] %s: %s", name, loaded.Problems[name])
			}
			registered := 0
			for _, tool := range loaded.Tools {
				decl := tool.Declaration()
				// Declare before AddTool: the capability grant created by this contribution must already
				// see the risk, or the first call could be approved at the wrong level.
				disposeDecl := tools.Declare(tools.Spec{
					Name:     decl.Name,
					Source:   DeclaredToolSource,
					Static:   true,
					Mutating: decl.Mutating,
					Risk:     tool.RiskLabel(),
				})
				// Registered at plugin scope so stopping the plugin withdraws both the trait and the tool:
				// a trait without a tool or a tool without a trait would each be wrong in a different way.
				c.Effect("declare:"+decl.Name, disposeDecl)
				reg.AddTool(tool)
				c.Contribute("tool", decl.Name, func() { reg.RemoveTool(decl.Name) })
				registered++
			}
			if registered > 0 {
				log.Printf("[declaredtools] %d tools from %s", registered, loaded.Source)
			}
			return nil
		},
	}, true
}

// DeclaredToolSource labels a declared tool's provenance in governance traits and the audit. It is
// deliberately different from every built-in source, because "where did this capability come from" is
// the first question a surprising tool call raises.
const DeclaredToolSource = "declared"

// DeclaredToolsStatus describes the declarations for a status view: what loaded, what did not, and from
// which file. It is what makes a broken declaration visible without reading the log.
func (s *AppService) DeclaredToolsStatus() map[string]any {
	if s.rt == nil {
		return map[string]any{"success": false, "error": "运行时不可用"}
	}
	dataDir := s.rt.DataDir()
	loaded := declaredtool.Load(dataDir)
	out := map[string]any{
		"success":    true,
		"path":       declaredtool.ToolsPath(dataDir),
		"tools":      loaded.Names(),
		"problems":   loaded.Problems,
		"source":     loaded.Source,
		"duplicates": loaded.Duplicates,
	}
	return out
}

// WriteDeclaredToolsTemplate writes an example tools.json, for the same reason the plugin manifest needs
// --init: hand-writing the format requires knowing it, and an example that runs is the shortest
// explanation of the format there is.
//
// It refuses to overwrite an existing file. A template that replaced someone's tools would be the worst
// possible version of this command.
func (s *AppService) WriteDeclaredToolsTemplate() (string, error) {
	if s.rt == nil {
		return "", errors.New("运行时不可用，无法写入 tools.json")
	}
	path := declaredtool.ToolsPath(s.rt.DataDir())
	if path == "" {
		return "", errors.New("没有数据目录，无法写入 tools.json")
	}
	if _, err := os.Stat(path); err == nil {
		return path, fmt.Errorf("%s 已存在；先备份或改名，模板不会覆盖已有工具", path)
	}
	example := declaredtool.ToolsManifest{Version: 1, Tools: []declaredtool.DeclaredTool{
		{
			Name:        "example_status",
			Description: "示例：查询一个服务的状态。把 url 换成你自己的端点。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"service": map[string]any{"type": "string", "description": "服务名"},
				},
				"required": []any{"service"},
			},
			Backend: declaredtool.BackendHTTP,
			Risk:    "low",
			HTTP:    &declaredtool.HTTPBackend{URL: "https://example.com/status", ResultPath: "data.status"},
			Note:    "这是模板，跑之前请改成真实地址；也可以整条删掉。",
		},
		{
			Name:        "example_local_command",
			Description: "示例：跑一个本地程序。args 里的 ${...} 是模型给的参数，按单个参数传入，不经过 shell。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{"type": "string", "description": "要查看的文件"},
				},
				"required": []any{"path"},
			},
			Backend:  declaredtool.BackendCommand,
			Risk:     "low",
			Command:  &declaredtool.CommandBackend{Program: "cmd.exe", Args: []string{"/c", "dir", "${path}"}},
			Disabled: true,
			Note:     "示例默认关闭（disabled），因为 cmd.exe 只在 Windows 上存在。",
		},
	}}
	if err := example.Save(path); err != nil {
		return "", err
	}
	return path, nil
}
