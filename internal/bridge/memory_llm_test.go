package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMemoryLLMCallerIsNilWithoutAModel(t *testing.T) {
	s := &AppService{rt: (&Runtime{}).bindProactive()}
	if s.memoryLLMCaller() != nil {
		t.Fatal("with no model configured the pipeline must keep its heuristic path")
	}
}

func TestMemoryLLMCallerUsesTheFastChannel(t *testing.T) {
	var system, user string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode: %v", err)
		}
		for _, m := range payload.Messages {
			if m.Role == "system" {
				system = m.Content
			} else {
				user = m.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"- a fact worth keeping"}}]}`)
	}))
	defer srv.Close()

	s := &AppService{rt: (&Runtime{llm: LLMConfig{APIBase: srv.URL, APIKey: "k", Model: "m"}}).bindProactive()}
	caller := s.memoryLLMCaller()
	if caller == nil {
		t.Fatal("a configured model must give the pipeline a caller")
	}

	out, err := caller(context.Background(), "你是记忆整理助手", "请归纳以下对话")
	if err != nil {
		t.Fatalf("caller: %v", err)
	}
	if out != "- a fact worth keeping" {
		t.Fatalf("out = %q", out)
	}
	if system != "你是记忆整理助手" || user != "请归纳以下对话" {
		t.Fatalf("the stage prompts must reach the model unchanged: system=%q user=%q", system, user)
	}

	st := s.rt.fastModel().Stats()
	if st.Requests != 1 || st.OK != 1 || st.ByLabel["memory"] != 1 {
		t.Fatalf("the call must be recorded under its label: %+v", st)
	}
}

func TestMemoryLLMCallerReportsAFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream down", http.StatusInternalServerError)
	}))
	defer srv.Close()

	s := &AppService{rt: (&Runtime{llm: LLMConfig{APIBase: srv.URL, APIKey: "k", Model: "m"}}).bindProactive()}
	out, err := s.memoryLLMCaller()(context.Background(), "sys", "user")
	if err == nil {
		t.Fatal("a failed call must reach the pipeline as an error")
	}
	if out != "" {
		t.Fatalf("a failed call must not hand out text, got %q", out)
	}
}
