package tools

import (
	"context"
	"strings"

	"agentgo/internal/coderuntime"
	"agentgo/internal/config"
)

// Bootstrap registers built-in tools and optionally MCP servers from environment.
func Bootstrap(ctx context.Context, r *Registry, workspaceRoot, dataDir string) error {
	if err := registerGetTime(r); err != nil {
		return err
	}
	if err := registerEcho(r); err != nil {
		return err
	}
	if err := RegisterWorkspaceBoundTools(r, workspaceRoot); err != nil {
		return err
	}
	if err := registerAskUser(r); err != nil {
		return err
	}
	if err := registerSubmitPlan(r); err != nil {
		return err
	}

	// Web search: DuckDuckGo (free, no API key needed)
	if err := registerDuckDuckGoSearch(r); err != nil {
		_ = err // non-fatal — network may be unavailable at boot
	}
	// Bing search (optional: set BING_SEARCH_API_KEY env var to activate)
	if err := registerBingSearch(r); err != nil {
		_ = err
	}
	if err := registerWebFetch(r); err != nil {
		return err
	}
	if err := registerReadEvidence(r); err != nil {
		return err
	}
	if err := registerGitHubTools(r, workspaceRoot); err != nil {
		return err
	}

	// 渠道是应用级设施，不随工作区切换重绑，只在这里注册一次
	if err := RegisterChannelManagerTool(r, workspaceRoot, dataDir); err != nil {
		_ = err
	}

	// 内容保险柜（封存/回执）同样是应用级设施，与渠道共用同一 vault 实例
	if err := RegisterContentVaultTool(r, dataDir); err != nil {
		_ = err
	}

	// 外部事件收件箱（webhook/IM/监控信号）也是应用级设施：游标式耐用存储，
	// 与 trigger 的 inbox 动作共用同一实例
	if err := RegisterEventInboxTool(r, dataDir); err != nil {
		_ = err
	}

	// 团队小本本：跨会话的结构化追踪 + 工具落账的事实台账
	if err := RegisterTeamLedgerTool(r, dataDir); err != nil {
		_ = err
	}

	// brainstorm 不碰文件系统（分支只是协调状态，执行靠模型自己），与工作区无关
	if err := RegisterBrainstormTool(r); err != nil {
		_ = err
	}

	// Auto load standard MCP config files (e.g. mcp_servers.json / agentgo_mcp.json)
	AutoLoadMCPServers(ctx, r, workspaceRoot)

	// Optional MCP fallback via env: AGENTGO_MCP_COMMAND="npx" AGENTGO_MCP_ARGS="-y,@modelcontextprotocol/server-filesystem,/path"
	cmd := config.MCPCommand.Get()
	if cmd != "" {
		args := strings.Fields(config.MCPArgs.Get())
		_ = r.LoadMCPServer(ctx, "mcp", cmd, args)
	}
	return nil
}

// RegisterWorkspaceBoundTools rebinds tools whose closures capture the current
// workspace root. It is safe to call again after the desktop workspace changes.
func RegisterWorkspaceBoundTools(r *Registry, workspaceRoot string) error {
	if err := registerListWorkspace(r, workspaceRoot); err != nil {
		return err
	}
	if err := registerWorkspaceCodeTools(r, workspaceRoot); err != nil {
		return err
	}
	if err := registerExecuteBash(r, workspaceRoot); err != nil {
		return err
	}
	if err := registerCodeVerify(r, workspaceRoot); err != nil {
		return err
	}
	if err := registerGitTools(r, workspaceRoot); err != nil {
		return err
	}
	if err := registerRunElevated(r, workspaceRoot); err != nil {
		return err
	}
	if err := registerParseFile(r, workspaceRoot); err != nil {
		_ = err
	}
	if err := RegisterVisionAdvisorTool(r, workspaceRoot); err != nil {
		_ = err
	}
	if err := RegisterSkillEvolveTool(r, workspaceRoot); err != nil {
		_ = err
	}
	if err := RegisterMCPManagerTool(r, workspaceRoot); err != nil {
		_ = err
	}
	if err := RegisterSendFileTool(r, workspaceRoot); err != nil {
		_ = err
	}
	if err := RegisterDeliverFileTool(r, workspaceRoot); err != nil {
		_ = err
	}
	if err := RegisterAdapterManagerTool(r, workspaceRoot); err != nil {
		_ = err
	}
	if err := RegisterJobMonitorTool(r, workspaceRoot); err != nil {
		_ = err
	}
	if err := RegisterWatchEventTool(r); err != nil {
		_ = err
	}
	if err := RegisterThreadSubscribeTool(r); err != nil {
		_ = err
	}
	if err := RegisterScheduleTaskTool(r); err != nil {
		_ = err
	}
	if err := RegisterTeamProfileTool(r); err != nil {
		_ = err
	}
	if err := RegisterSessionMessageTool(r); err != nil {
		_ = err
	}
	if err := RegisterSessionWorkspaceTool(r); err != nil {
		_ = err
	}
	if err := RegisterConversationTools(r); err != nil {
		_ = err
	}
	if config.ExternalAgent.On() {
		if err := RegisterExternalAgentTool(r, workspaceRoot); err != nil {
			_ = err
		}
	}
	if err := RegisterComputerUseTool(r); err != nil { // opt-in: AGENTGO_COMPUTER_USE
		_ = err
	}
	if rt, err := coderuntime.NewLocalProcessRuntime(workspaceRoot); err == nil && rt != nil {
		if scriptTool, err := coderuntime.NewRunScriptTool(rt); err == nil && scriptTool != nil {
			r.AddTool(scriptTool)
		}
	}
	return nil
}
