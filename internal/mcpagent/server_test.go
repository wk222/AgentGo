package mcpagent

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
)

type fakeHandler struct {
	mu       sync.Mutex
	next     int
	prompts  []string
	modes    []string
	closed   []string
	failWith string
}

func (f *fakeHandler) NewSession(sessionID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if sessionID == "" {
		f.next++
		sessionID = "s" + strconv.Itoa(f.next)
	}
	return sessionID, nil
}

func (f *fakeHandler) Prompt(ctx context.Context, sessionID, prompt string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, sessionID+"|"+prompt)
	return "answer to " + prompt, nil
}

func (f *fakeHandler) SetMode(sessionID, modeID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.modes = append(f.modes, sessionID+"|"+modeID)
	return nil
}

func (f *fakeHandler) CloseSession(sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = append(f.closed, sessionID)
	return nil
}

func (f *fakeHandler) Status() (map[string]any, error) {
	return map[string]any{"model": "test-model", "mode": "coder"}, nil
}

func startClient(t *testing.T, h Handler) *client.Client {
	t.Helper()
	c, err := client.NewInProcessClient(NewServer(h))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := c.Initialize(ctx, mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "test", Version: "1"},
	}}); err != nil {
		t.Fatal(err)
	}
	return c
}

func callTool(t *testing.T, c *client.Client, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := c.CallTool(context.Background(), mcp.CallToolRequest{Params: mcp.CallToolParams{Name: name, Arguments: args}})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	var b strings.Builder
	for _, content := range res.Content {
		if text, ok := content.(mcp.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}

type chatResult struct {
	SessionID  string `json:"session_id"`
	NewSession bool   `json:"new_session"`
	Text       string `json:"text"`
}

func TestAnMCPCallerRunsATurnAndContinuesItsSession(t *testing.T) {
	h := &fakeHandler{}
	c := startClient(t, h)

	tools, err := c.ListTools(context.Background(), mcp.ListToolsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"agentgo_chat", "agentgo_status", "agentgo_close_session"} {
		if !names[want] {
			t.Fatalf("tool %s is not served (got %v)", want, names)
		}
	}

	res := callTool(t, c, "agentgo_chat", map[string]any{"prompt": "hi"})
	if res.IsError {
		t.Fatalf("agentgo_chat failed: %s", resultText(t, res))
	}
	var first chatResult
	if err := json.Unmarshal([]byte(resultText(t, res)), &first); err != nil {
		t.Fatal(err)
	}
	if first.SessionID != "s1" || !first.NewSession || first.Text != "answer to hi" {
		t.Fatalf("first turn = %+v, want a fresh session s1 answering the prompt", first)
	}

	res = callTool(t, c, "agentgo_chat", map[string]any{"prompt": "again", "session_id": first.SessionID, "mode": "architect"})
	if res.IsError {
		t.Fatalf("agentgo_chat failed: %s", resultText(t, res))
	}
	var second chatResult
	if err := json.Unmarshal([]byte(resultText(t, res)), &second); err != nil {
		t.Fatal(err)
	}
	if second.SessionID != first.SessionID || second.NewSession || second.Text != "answer to again" {
		t.Fatalf("second turn = %+v, want the same session carrying on", second)
	}

	status := callTool(t, c, "agentgo_status", nil)
	if status.IsError || !strings.Contains(resultText(t, status), "test-model") {
		t.Fatalf("agentgo_status = %s", resultText(t, status))
	}

	closed := callTool(t, c, "agentgo_close_session", map[string]any{"session_id": first.SessionID})
	if closed.IsError || !strings.Contains(resultText(t, closed), `"closed":true`) {
		t.Fatalf("agentgo_close_session = %s", resultText(t, closed))
	}

	h.mu.Lock()
	prompts, modes, ended := append([]string(nil), h.prompts...), append([]string(nil), h.modes...), append([]string(nil), h.closed...)
	h.mu.Unlock()
	if len(prompts) != 2 || prompts[0] != "s1|hi" || prompts[1] != "s1|again" {
		t.Fatalf("the agent ran %v, want both turns in session s1", prompts)
	}
	if len(modes) != 1 || modes[0] != "s1|architect" {
		t.Fatalf("modes = %v, want s1|architect", modes)
	}
	if len(ended) != 1 || ended[0] != "s1" {
		t.Fatalf("closed = %v, want s1", ended)
	}
}

func TestAnMCPCallerThatForgetsThePromptGetsAnError(t *testing.T) {
	c := startClient(t, &fakeHandler{})
	res := callTool(t, c, "agentgo_chat", map[string]any{})
	if !res.IsError || !strings.Contains(resultText(t, res), "prompt is required") {
		t.Fatalf("agentgo_chat without a prompt = %s", resultText(t, res))
	}
}

func TestTheHTTPServerStaysOnThisMachine(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:9000", ":9000", "10.0.0.5:9000", "agent.example:9000"} {
		if err := requireLoopback(addr); err == nil {
			t.Fatalf("%s was accepted", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:9000", "[::1]:9000", "localhost:9000"} {
		if err := requireLoopback(addr); err != nil {
			t.Fatalf("%s was refused: %v", addr, err)
		}
	}
	if err := ServeHTTP(context.Background(), &fakeHandler{}, "0.0.0.0:0"); err == nil {
		t.Fatal("ServeHTTP served a public address")
	}
}

func TestFuncsAdaptPlainFunctionsToTheHandler(t *testing.T) {
	c := startClient(t, Funcs{
		OpenSession: func(sessionID string) (string, error) { return "fixed", nil },
		RunPrompt: func(ctx context.Context, sessionID, prompt string) (string, error) {
			return sessionID + "|" + prompt, nil
		},
		SelectMode: func(sessionID, modeID string) error { return nil },
		EndSession: func(sessionID string) error { return nil },
		ReadStatus: func() (map[string]any, error) { return map[string]any{"ok": true}, nil },
	})

	res := callTool(t, c, "agentgo_chat", map[string]any{"prompt": "hi"})
	if res.IsError {
		t.Fatalf("agentgo_chat failed: %s", resultText(t, res))
	}
	var out chatResult
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatal(err)
	}
	if out.SessionID != "fixed" || out.Text != "fixed|hi" {
		t.Fatalf("turn = %+v, want the functions' own session and answer", out)
	}

	status := callTool(t, c, "agentgo_status", nil)
	if status.IsError || !strings.Contains(resultText(t, status), `"ok":true`) {
		t.Fatalf("agentgo_status = %s", resultText(t, status))
	}
}
