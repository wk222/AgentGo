package geminiweb

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"agentgo/internal/extension"
)

type testHost struct {
	dir, base, key, model string
	limits                extension.ModelLimitsFunc
}

func (h *testHost) DataRoot() string                        { return h.dir }
func (h *testHost) DataDir() string                         { return h.dir }
func (h *testHost) Config(_, fallback string) string        { return fallback }
func (h *testHost) ConfigBool(_ string, fallback bool) bool { return fallback }
func (h *testHost) CurrentLLM() (string, bool)              { return h.base, h.key != "" }
func (h *testHost) BindLLM(base, key, model string) error {
	h.base, h.key, h.model = base, key, model
	return nil
}
func (h *testHost) RegisterModelLimits(fn extension.ModelLimitsFunc) { h.limits = fn }
func (*testHost) RegisterTool(string, any, bool) error               { return nil }
func (*testHost) Logf(string, ...any)                                {}

type testBrowser struct {
	opened bool
	fn     func(context.Context, string) (string, error)
}

func (b *testBrowser) open(context.Context) error        { b.opened = true; return nil }
func (b *testBrowser) launchLogin(context.Context) error { b.opened = true; return nil }
func (b *testBrowser) ready(context.Context) error {
	if !b.opened {
		return errors.New("not logged in")
	}
	return nil
}
func (b *testBrowser) models(context.Context) ([]Model, error) {
	return []Model{{ID: "Pro", Label: "Pro"}}, nil
}
func (b *testBrowser) generate(ctx context.Context, req generateRequest) (string, error) {
	return b.fn(ctx, req.Prompt)
}
func (b *testBrowser) diagnose(context.Context) (pageResult, error) {
	return pageResult{Ready: true, EditorFound: true}, nil
}
func (b *testBrowser) drop(context.Context, string) {}
func (b *testBrowser) clear(context.Context) error  { b.opened = false; return nil }
func (b *testBrowser) close()                       { b.opened = false }

func setupService(t *testing.T) (*Service, *testHost, *testBrowser) {
	t.Helper()
	host := &testHost{dir: t.TempDir(), base: "https://original.example/v1", key: "original", model: "original-model"}
	s, err := newService(host)
	if err != nil {
		t.Fatal(err)
	}
	browser := &testBrowser{}
	s.browser = browser
	t.Cleanup(s.close)
	return s, host, browser
}

func TestOptionalLifecycleAndPersistentEndpoint(t *testing.T) {
	s, host, _ := setupService(t)
	if s.server != nil || s.state.Enabled || host.model != "original-model" {
		t.Fatal("a dormant extension changed the current model or started listening")
	}
	ctx := context.Background()
	if result := s.call(ctx, "login", "{}"); result["ok"] != true {
		t.Fatalf("login: %v", result["error"])
	}
	if host.model != "original-model" {
		t.Fatal("opening login changed the model")
	}
	if result := s.call(ctx, "connect", `{"model":"not-in-menu"}`); result["ok"] == true {
		t.Fatal("an unavailable model was bound")
	}
	if result := s.call(ctx, "connect", `{"model":"Pro"}`); result["ok"] != true {
		t.Fatalf("connect: %v", result["error"])
	}
	if host.model != "Pro" || host.base != s.base() || host.key == "" {
		t.Fatal("selected model was not bound to the authenticated loopback endpoint")
	}
	status := s.call(ctx, "status", "{}")
	raw, _ := json.Marshal(status)
	if strings.Contains(string(raw), s.state.Key) || status["connected"] != true {
		t.Fatal("status leaked credentials or lost connection state")
	}
	s.mu.Lock()
	persisted := s.state
	s.mu.Unlock()
	// Release the listener before reconstructing the service from its saved state.
	s.server.Close()
	s.server = nil
	restarted, err := newService(host)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.close()
	if restarted.state.Port != persisted.Port || restarted.state.Key != persisted.Key || restarted.state.Model != persisted.Model {
		t.Fatal("restart invalidated AgentGo's persisted model connection")
	}
	if result := restarted.call(ctx, "disable", "{}"); result["ok"] != true {
		t.Fatalf("disable: %v", result["error"])
	}
	if host.base != s.base() {
		t.Fatal("disabling silently overwrote model configuration")
	}
}

func post(t *testing.T, s *Service, path string, body any) (*http.Response, []byte) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, s.base()+path, strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer "+s.state.Key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

var noncePattern = regexp.MustCompile(`"mate_response":"([a-f0-9]+)"`)

func protocolReply(t *testing.T, prompt, content string, calls any) string {
	t.Helper()
	match := noncePattern.FindStringSubmatch(prompt)
	if len(match) != 2 {
		t.Error("no protocol turn marker")
		return ""
	}
	raw, _ := json.Marshal(map[string]any{"mate_response": match[1], "content": content, "tool_calls": calls})
	return string(raw)
}

func TestHTTPToolRoundTrip(t *testing.T) {
	s, _, browser := setupService(t)
	if result := s.call(context.Background(), "login", "{}"); result["ok"] != true {
		t.Fatal("login failed")
	}
	var mu sync.Mutex
	var prompts []string
	browser.fn = func(_ context.Context, prompt string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		prompts = append(prompts, prompt)
		if len(prompts) == 1 {
			return protocolReply(t, prompt, "", []any{map[string]any{"name": "read_file", "arguments": map[string]string{"path": "sample.txt"}}}), nil
		}
		return protocolReply(t, prompt, "Read OFFLINE_TOOL_RESULT", []any{}), nil
	}
	req := testRequest()
	resp, raw := post(t, s, "/chat/completions", req)
	var first struct {
		Choices []struct {
			Message message `json:"message"`
			Finish  string  `json:"finish_reason"`
		} `json:"choices"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(raw, &first) != nil || len(first.Choices) != 1 {
		t.Fatalf("invalid first completion: %s", raw)
	}
	m := first.Choices[0].Message
	if first.Choices[0].Finish != "tool_calls" || len(m.ToolCalls) != 1 || m.ToolCalls[0].ID == "" {
		t.Fatalf("missing tool call: %s", raw)
	}
	req.Messages = append(req.Messages, m, message{Role: "tool", ToolCallID: m.ToolCalls[0].ID, Content: jsonText("OFFLINE_TOOL_RESULT")})
	_, raw = post(t, s, "/chat/completions", req)
	if !strings.Contains(string(raw), "Read OFFLINE_TOOL_RESULT") {
		t.Fatalf("final answer missing: %s", raw)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 2 || !strings.Contains(prompts[1], m.ToolCalls[0].ID) || !strings.Contains(prompts[1], "OFFLINE_TOOL_RESULT") {
		t.Fatal("tool result or call identity lost between turns")
	}
}

func TestExtensionRegistersConservativeModelLimits(t *testing.T) {
	host := &testHost{dir: t.TempDir(), base: "https://original.example/v1", key: "original", model: "original-model"}
	ext := &Extension{}
	if err := ext.Start(context.Background(), host); err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	if host.limits == nil {
		t.Fatal("extension did not register model limits")
	}
	base := endpointBase(0)
	window, output, ok := host.limits(base, defaultModel)
	if !ok || window != 32768 || output != 8192 {
		t.Fatalf("default limits: %d %d %v", window, output, ok)
	}
	window, output, ok = host.limits(base, "Gemini Pro")
	if !ok || window != 65536 || output != 16384 {
		t.Fatalf("pro limits: %d %d %v", window, output, ok)
	}
	if _, _, ok := host.limits("https://other.example/v1", defaultModel); ok {
		t.Fatal("extension claimed limits for a connection it does not own")
	}
}

func TestConversationContinuationSendsOnlyDelta(t *testing.T) {
	s, _, browser := setupService(t)
	if r := s.call(context.Background(), "login", "{}"); r["ok"] != true {
		t.Fatal("login failed")
	}
	var prompts []string
	browser.fn = func(_ context.Context, prompt string) (string, error) {
		prompts = append(prompts, prompt)
		if len(prompts) == 1 {
			return protocolReply(t, prompt, "FIRST_ANSWER", []any{}), nil
		}
		return protocolReply(t, prompt, "SECOND_ANSWER", []any{}), nil
	}
	req := testRequest()
	req.Messages = []message{
		{Role: "system", Content: jsonText("SYSTEM_PROMPT_V1")},
		{Role: "user", Content: jsonText("ORIGINAL_HISTORY_MARKER read sample.txt")},
	}
	resp, raw := post(t, s, "/chat/completions", req)
	if resp.StatusCode != 200 {
		t.Fatalf("first turn failed: %s", raw)
	}
	var first struct {
		Choices []struct {
			Message message `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &first); err != nil || len(first.Choices) != 1 {
		t.Fatalf("decode first turn: %s", raw)
	}
	req.Messages = []message{
		{Role: "system", Content: jsonText("SYSTEM_PROMPT_V2_DYNAMIC_MEMORY")},
		req.Messages[1],
		first.Choices[0].Message,
		{Role: "user", Content: jsonText("FOLLOW_UP_MARKER")},
	}
	resp, raw = post(t, s, "/chat/completions", req)
	if resp.StatusCode != 200 || !strings.Contains(string(raw), "SECOND_ANSWER") {
		t.Fatalf("second turn failed: %s", raw)
	}
	if len(prompts) != 2 {
		t.Fatalf("expected 2 browser calls, got %d", len(prompts))
	}
	if strings.Contains(prompts[1], "ORIGINAL_HISTORY_MARKER") || strings.Contains(prompts[1], "SYSTEM_PROMPT") || !strings.Contains(prompts[1], "FOLLOW_UP_MARKER") {
		t.Fatal("continuation did not send only the new delta records")
	}
}

func TestToolProtocolRepairRetriesInSameConversation(t *testing.T) {
	s, _, browser := setupService(t)
	if r := s.call(context.Background(), "login", "{}"); r["ok"] != true {
		t.Fatal("login failed")
	}
	var prompts []string
	browser.fn = func(_ context.Context, prompt string) (string, error) {
		prompts = append(prompts, prompt)
		if len(prompts) == 1 {
			return "I cannot follow that protocol", nil
		}
		return protocolReply(t, prompt, "REPAIRED_ANSWER", []any{}), nil
	}
	resp, raw := post(t, s, "/chat/completions", testRequest())
	if resp.StatusCode != 200 || !strings.Contains(string(raw), "REPAIRED_ANSWER") {
		t.Fatalf("repair did not succeed: %s", raw)
	}
	if len(prompts) != 2 || !strings.Contains(prompts[1], "did not follow") {
		t.Fatalf("expected one protocol repair turn, got %d prompts", len(prompts))
	}
}

func TestParallelGenerationUsesConfiguredConcurrency(t *testing.T) {
	s, _, browser := setupService(t)
	if r := s.call(context.Background(), "login", "{}"); r["ok"] != true {
		t.Fatal("login failed")
	}
	key := s.state.Key
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	browser.fn = func(ctx context.Context, prompt string) (string, error) {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return protocolReply(t, prompt, "PARALLEL_OK", []any{}), nil
	}
	var wg sync.WaitGroup
	problems := make(chan string, 2)
	for i := 0; i < 2; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := testRequest()
			req.Messages = []message{{Role: "user", Content: jsonText("parallel-" + string(rune('a'+i)))}}
			rawReq, _ := json.Marshal(req)
			httpReq, _ := http.NewRequest(http.MethodPost, s.base()+"/chat/completions", strings.NewReader(string(rawReq)))
			httpReq.Header.Set("Authorization", "Bearer "+key)
			httpReq.Header.Set("Content-Type", "application/json")
			resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(httpReq)
			if err != nil {
				problems <- err.Error()
				return
			}
			defer resp.Body.Close()
			rawResp, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != 200 || !strings.Contains(string(rawResp), "PARALLEL_OK") {
				problems <- string(rawResp)
			}
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("requests did not run in parallel")
		}
	}
	close(release)
	wg.Wait()
	close(problems)
	for problem := range problems {
		t.Fatal(problem)
	}
}
