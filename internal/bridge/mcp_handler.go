package bridge

import (
	"context"
	"fmt"
	"io"

	"agentgo/internal/acp"
	"agentgo/internal/mcpagent"
)

// NewMCPHandler wires the MCP tools to a runtime. It answers with the same agent the ACP server
// drives, so another agent can ask AgentGo to do a turn.
//
// It is a set of closures on purpose: the package's IPC manifest test follows calls by method name
// to bound the map keys an IPC method may return, so a new type here with methods of its own would
// widen another method's key set.
func NewMCPHandler(rt *Runtime) mcpagent.Handler {
	h := NewACPBridgeHandler(rt)
	return mcpagent.Funcs{
		OpenSession: func(sessionID string) (string, error) {
			res, err := h.NewSession(acp.NewSessionParams{SessionID: sessionID})
			if err != nil {
				return "", err
			}
			if res == nil || res.SessionID == "" {
				return "", fmt.Errorf("agentgo returned no session id")
			}
			return res.SessionID, nil
		},
		// The streamed chunks are not needed by a tool call, which answers once.
		RunPrompt: func(ctx context.Context, sessionID, prompt string) (string, error) {
			return h.HandlePrompt(ctx, sessionID, prompt, func(acp.SessionUpdate) {})
		},
		SelectMode: h.SetSessionMode,
		EndSession: h.CloseSession,
		ReadStatus: h.GetSystemStatus,
	}
}

// ServeMCP serves AgentGo's agent to one MCP client over a pair of streams.
func ServeMCP(ctx context.Context, rt *Runtime, in io.Reader, out io.Writer) error {
	return mcpagent.ServeStdio(ctx, NewMCPHandler(rt), in, out)
}

// ServeMCPHTTP serves AgentGo's agent to MCP clients over Streamable HTTP on addr until ctx ends.
func ServeMCPHTTP(ctx context.Context, rt *Runtime, addr string) error {
	return mcpagent.ServeHTTP(ctx, NewMCPHandler(rt), addr)
}
