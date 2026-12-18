package geminiweb

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func apiError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{
		"message": message, "type": "gemini_web_error", "code": status,
	}})
}

type httpError struct {
	status  int
	message string
}

func (e *httpError) Error() string { return e.message }

func (s *Service) serveHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	key, port, enabled := s.state.Key, s.state.Port, s.state.Enabled
	models := append([]Model{{ID: defaultModel, Label: "网页当前模型"}}, s.models...)
	s.mu.RUnlock()
	if r.Host != fmt.Sprintf("127.0.0.1:%d", port) || r.Header.Get("Origin") != "" {
		apiError(w, http.StatusForbidden, "only native loopback clients are allowed")
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+key)) != 1 {
		apiError(w, http.StatusUnauthorized, "invalid local endpoint key")
		return
	}
	if !enabled {
		apiError(w, http.StatusServiceUnavailable, "Gemini Web extension is disabled")
		return
	}
	if r.URL.Path == "/v1/models" && r.Method == http.MethodGet {
		data := make([]map[string]any, 0, len(models))
		for _, m := range models {
			data = append(data, map[string]any{"id": m.ID, "object": "model", "owned_by": "gemini-web"})
		}
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
		return
	}
	if r.URL.Path != "/v1/chat/completions" && r.URL.Path != "/v1/responses" {
		apiError(w, http.StatusNotFound, "unknown local endpoint")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		apiError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, int64(s.maxPrompt)*2))
	if err != nil {
		apiError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	responses := r.URL.Path == "/v1/responses"
	var req chatRequest
	if responses {
		req, err = decodeResponses(raw)
	} else {
		err = json.Unmarshal(raw, &req)
	}
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if req.Model == "" {
		apiError(w, http.StatusBadRequest, "model is required")
		return
	}
	if err := validateChatRequest(req); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	nonce := randomID()
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	type completion struct {
		answer answer
		err    error
	}
	result := make(chan completion, 1)
	go func() {
		release, err := s.acquire(ctx)
		if err != nil {
			result <- completion{err: err}
			return
		}
		defer release()
		s.mu.RLock()
		enabled := s.state.Enabled
		s.mu.RUnlock()
		if !enabled {
			result <- completion{err: errors.New("Gemini Web extension is disabled")}
			return
		}
		activeID := s.addActive(cancel)
		defer s.removeActive(activeID)
		out, err := s.answer(ctx, req, nonce)
		result <- completion{answer: out, err: err}
	}()
	if req.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	var tick <-chan time.Time
	if req.Stream {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		tick = ticker.C
	}
	for {
		select {
		case <-ctx.Done():
			writeCompletionError(w, req.Stream, responses, ctx.Err())
			return
		case <-tick:
			if responses {
				if _, err := io.WriteString(w, ": waiting\n\n"); err != nil {
					return
				}
			} else {
				// A valid empty-choice chunk keeps AgentGo's stream idle timer
				// alive without confusing go-openai's error accumulator.
				sse(w, "", map[string]any{
					"id": "chatcmpl_keepalive", "object": "chat.completion.chunk",
					"created": time.Now().Unix(), "model": req.Model, "choices": []any{},
				})
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		case out := <-result:
			if out.err != nil {
				writeCompletionError(w, req.Stream, responses, out.err)
			} else if responses {
				writeResponses(w, req, out.answer)
			} else {
				writeChat(w, req, out.answer)
			}
			return
		}
	}
}

func writeCompletionError(w http.ResponseWriter, stream, responses bool, err error) {
	status := http.StatusBadGateway
	var he *httpError
	if errors.As(err, &he) && he.status > 0 {
		status = he.status
	}
	if !stream {
		apiError(w, status, err.Error())
		return
	}
	if responses {
		sse(w, "response.failed", map[string]any{"type": "response.failed", "response": map[string]any{
			"id": "resp_" + randomID(), "status": "failed",
			"error": map[string]any{"code": "gemini_web_error", "message": err.Error()},
		}})
	} else {
		sse(w, "", map[string]any{"error": map[string]any{"message": err.Error(), "type": "gemini_web_error"}})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}
}

func sse(w http.ResponseWriter, event string, value any) {
	if event != "" {
		_, _ = fmt.Fprintf(w, "event: %s\n", event)
	}
	raw, _ := json.Marshal(value)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func writeChat(w http.ResponseWriter, req chatRequest, a answer) {
	id, created := "chatcmpl_"+randomID(), time.Now().Unix()
	finish := "stop"
	if len(a.ToolCalls) > 0 {
		finish = "tool_calls"
	}
	msg := map[string]any{"role": "assistant", "content": a.Content}
	if len(a.ToolCalls) > 0 {
		msg["tool_calls"] = a.ToolCalls
	}
	if !req.Stream {
		writeJSON(w, http.StatusOK, map[string]any{
			"id": id, "object": "chat.completion", "created": created, "model": req.Model,
			"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": finish}},
		})
		return
	}
	if len(a.ToolCalls) > 0 {
		calls := make([]map[string]any, 0, len(a.ToolCalls))
		for i, c := range a.ToolCalls {
			calls = append(calls, map[string]any{"index": i, "id": c.ID, "type": c.Type, "function": c.Function})
		}
		msg["tool_calls"] = calls
	}
	chunk := func(delta map[string]any, reason any) map[string]any {
		return map[string]any{"id": id, "object": "chat.completion.chunk", "created": created, "model": req.Model,
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": reason}}}
	}
	sse(w, "", chunk(msg, nil))
	sse(w, "", chunk(map[string]any{}, finish))
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
}

func jsonText(text string) json.RawMessage {
	raw, _ := json.Marshal(text)
	return raw
}

func trimJSON(raw json.RawMessage) string { return strings.TrimSpace(string(raw)) }
