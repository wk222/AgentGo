// Package mcpagent serves AgentGo's agent to MCP clients: another agent (Claude Code, Codex, an
// orchestrator somewhere else, …) asks AgentGo to do a turn and reads the answer back. It is the
// MCP counterpart of internal/acp, which speaks the Agent Client Protocol instead.
package mcpagent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Version is what the server reports to MCP clients.
const Version = "0.1.0"

const instructions = `agentgo: ask AgentGo's own agent to do a turn and read its answer back.
agentgo_chat runs one turn: give it a self-contained prompt, a session_id to continue an earlier
one, and optionally a mode. agentgo_status says what AgentGo is running as. agentgo_close_session
ends a session the caller no longer needs.`

// Handler is the agent side of the server: what AgentGo does for a tool call.
type Handler interface {
	// NewSession opens a session and returns its id; "" asks for a fresh one.
	NewSession(sessionID string) (string, error)
	// Prompt runs one turn in a session and returns the assistant's final text.
	Prompt(ctx context.Context, sessionID, prompt string) (string, error)
	// SetMode selects the harness a session runs as.
	SetMode(sessionID, modeID string) error
	// CloseSession releases a session.
	CloseSession(sessionID string) error
	// Status reports what the agent is running as.
	Status() (map[string]any, error)
}

// Funcs adapts plain functions to Handler, for a caller that wires its agent without adding
// methods of its own.
type Funcs struct {
	OpenSession func(sessionID string) (string, error)
	RunPrompt   func(ctx context.Context, sessionID, prompt string) (string, error)
	SelectMode  func(sessionID, modeID string) error
	EndSession  func(sessionID string) error
	ReadStatus  func() (map[string]any, error)
}

func (f Funcs) NewSession(sessionID string) (string, error) { return f.OpenSession(sessionID) }

func (f Funcs) Prompt(ctx context.Context, sessionID, prompt string) (string, error) {
	return f.RunPrompt(ctx, sessionID, prompt)
}

func (f Funcs) SetMode(sessionID, modeID string) error { return f.SelectMode(sessionID, modeID) }

func (f Funcs) CloseSession(sessionID string) error { return f.EndSession(sessionID) }

func (f Funcs) Status() (map[string]any, error) { return f.ReadStatus() }

// NewServer builds the MCP server with every agentgo_* tool registered.
func NewServer(h Handler) *server.MCPServer {
	s := server.NewMCPServer("agentgo", Version, server.WithToolCapabilities(false), server.WithInstructions(instructions))
	register(s, h)
	return s
}

// ServeStdio serves one client over a pair of streams, the transport a local MCP host starts.
func ServeStdio(ctx context.Context, h Handler, in io.Reader, out io.Writer) error {
	return server.NewStdioServer(NewServer(h)).Listen(ctx, in, out)
}

// ServeHTTP serves Streamable HTTP on addr until ctx ends.
func ServeHTTP(ctx context.Context, h Handler, addr string) error {
	if err := requireLoopback(addr); err != nil {
		return err
	}
	srv := server.NewStreamableHTTPServer(NewServer(h))
	done := make(chan error, 1)
	go func() { done <- srv.Start(addr) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}

// requireLoopback keeps the HTTP server on this machine. The agent runs with the user's own files
// and tools and the transport has no account of its own, so a caller from elsewhere reaches it
// through an SSH forward or a stdio host, never by binding a public interface.
func requireLoopback(addr string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return fmt.Errorf("mcp address %q must be host:port: %w", addr, err)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("mcp address %q is not on this machine: serve stdio, or Streamable HTTP on a loopback address such as 127.0.0.1:%s", addr, port)
}

func register(s *server.MCPServer, h Handler) {
	s.AddTool(mcp.NewTool("agentgo_chat",
		mcp.WithDescription("Ask AgentGo's agent to do one turn and get its answer back. The prompt must be self-contained: the session knows nothing of the caller's conversation. Pass session_id to continue an earlier session, and mode to pick a harness."),
		mcp.WithString("prompt", mcp.Required(), mcp.Description("what AgentGo should do, and what a good answer looks like")),
		mcp.WithString("session_id", mcp.Description("continue this session; omit to start a new one")),
		mcp.WithString("mode", mcp.Description("harness id to run the session as; agentgo_status lists what there is"))),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			prompt := strings.TrimSpace(req.GetString("prompt", ""))
			if prompt == "" {
				return mcp.NewToolResultError("agentgo_chat: prompt is required"), nil
			}
			sessionID := strings.TrimSpace(req.GetString("session_id", ""))
			fresh := sessionID == ""
			if fresh {
				id, err := h.NewSession("")
				if err != nil {
					return mcp.NewToolResultError("agentgo_chat: " + err.Error()), nil
				}
				sessionID = id
			}
			if mode := strings.TrimSpace(req.GetString("mode", "")); mode != "" {
				if err := h.SetMode(sessionID, mode); err != nil {
					return mcp.NewToolResultError("agentgo_chat: " + err.Error()), nil
				}
			}
			text, err := h.Prompt(ctx, sessionID, prompt)
			if err != nil {
				return mcp.NewToolResultError("agentgo_chat: " + err.Error()), nil
			}
			return jsonResult(map[string]any{"session_id": sessionID, "new_session": fresh, "text": text})
		})

	s.AddTool(mcp.NewTool("agentgo_status",
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDescription("What AgentGo is running as: model, mode, workspace root and health.")),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			status, err := h.Status()
			if err != nil {
				return mcp.NewToolResultError("agentgo_status: " + err.Error()), nil
			}
			return jsonResult(status)
		})

	s.AddTool(mcp.NewTool("agentgo_close_session",
		mcp.WithDescription("End an AgentGo session the caller no longer needs."),
		mcp.WithString("session_id", mcp.Required(), mcp.Description("the session agentgo_chat returned"))),
		func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			sessionID := strings.TrimSpace(req.GetString("session_id", ""))
			if sessionID == "" {
				return mcp.NewToolResultError("agentgo_close_session: session_id is required"), nil
			}
			if err := h.CloseSession(sessionID); err != nil {
				return mcp.NewToolResultError("agentgo_close_session: " + err.Error()), nil
			}
			return jsonResult(map[string]any{"session_id": sessionID, "closed": true})
		})
}

func jsonResult(v any) (*mcp.CallToolResult, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return mcp.NewToolResultError("agentgo: " + err.Error()), nil
	}
	return mcp.NewToolResultText(string(b)), nil
}
