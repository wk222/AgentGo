package bridge

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"agentgo/internal/taskhub"
)

// The whole path, with a stand-in model server: a conversation started for an extension (taskhub -> runBackgroundTask
// -> the agent's tool list) must reach the model without a shell, a script runner or a way to publish code, while an
// ordinary background task of the same kind still gets them.
func TestRestrictedBackgroundTaskSendsTheModelNoShellTools(t *testing.T) {
	var mu sync.Mutex
	var offered [][]string // tool names in each request, in arrival order
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.Unmarshal(body, &req)
		var names []string
		for _, tl := range req.Tools {
			names = append(names, tl.Function.Name)
		}
		mu.Lock()
		offered = append(offered, names)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"好的\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer server.Close()

	rt := bootWithFirstPartyPlugins(t)
	if err := rt.SetLLMConfig(LLMConfig{APIBase: server.URL + "/v1", APIKey: "test-key", Model: "test-model"}); err != nil {
		t.Fatal(err)
	}
	run := func(deny []string) []string {
		t.Helper()
		mu.Lock()
		before := len(offered)
		mu.Unlock()
		tk, err := rt.taskHub.StartRestricted("cron", "", "处理群消息", deny)
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(20 * time.Second)
		for {
			got, _ := rt.taskHub.Get(tk.ID)
			if got.Status == taskhub.StatusCompleted || got.Status == taskhub.StatusFailed {
				if got.Status == taskhub.StatusFailed {
					t.Fatalf("task failed: %s", got.Error)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("task did not finish: %+v", got)
			}
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(offered) <= before {
			t.Fatal("the model server was never called")
		}
		return offered[before]
	}

	plain := run(nil)
	if !slices.Contains(plain, "execute_bash") {
		t.Fatalf("an ordinary background task should be offered execute_bash (else this test proves nothing): %v", plain)
	}
	restricted := run(extensionConversationDeniedTools)
	for _, name := range extensionConversationDeniedTools {
		if slices.Contains(restricted, name) {
			t.Errorf("the model of a restricted task was offered %s", name)
		}
	}
	if !slices.Contains(restricted, "code_view") {
		t.Errorf("the restriction took ordinary tools away too: %v", restricted)
	}
}
