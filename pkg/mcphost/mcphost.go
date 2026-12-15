// Package mcphost exposes a headless AgentGo backend for external MCP/CLI hosts
// (for example an MCP server or a terminal front end). It goes through bridge, so a host
// gets an AppService without wiring the runtime itself.
package mcphost

import (
	"agentgo/internal/bridge"
	"agentgo/internal/config"
)

// AppService is the Wails-facing backend; usable headless when no UI is attached.
type AppService = bridge.AppService

// NewHeadless constructs runtime + AppService for stdio MCP servers.
func NewHeadless() (*AppService, error) {
	// Don't run cron in a sidecar process; the desktop app owns scheduling. An explicit
	// AGENTGO_DISABLE_SCHEDULER in the host's environment still wins.
	config.DisableScheduler.SetDefault(true)
	rt, err := bridge.NewRuntime()
	if err != nil {
		return nil, err
	}
	return bridge.NewAppService(rt), nil
}
