package fastmodel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// streamResult is what one model call produced. Text may be partial when the
// call failed midway; the service decides whether a partial answer is usable.
type streamResult struct {
	Text         string
	FirstTokenMS int64
	TotalMS      int64
	Streamed     bool
}

// statusError carries the HTTP status of a rejected request so the caller can
// tell "this gateway does not stream" from a real failure.
type statusError struct {
	Code int
	Body string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("fast model HTTP %d: %s", e.Code, e.Body)
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatPayload struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Stream      bool          `json:"stream"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Temperature *float64      `json:"temperature,omitempty"`
	Stop        []string      `json:"stop,omitempty"`
}

// chatChunk covers the three shapes gateways answer with: a streamed delta, a
// whole message, and a legacy text field.
type chatChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Text string `json:"text"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

// channelHTTPClient has no timeout: every call carries its own context
// deadline, and a client timeout would cut a slow first token short of it.
var channelHTTPClient = &http.Client{}

// generate performs one call. A gateway that rejects streaming is retried once
// without it, so a task is never lost to a capability gap. onFirstToken fires
// as soon as the first text arrives, which is what the first-token budget
// watches.
func generate(ctx context.Context, s Settings, t Task, onFirstToken func()) (streamResult, error) {
	if strings.TrimSpace(s.APIBase) == "" {
		return streamResult{}, errors.New("no API base configured for the fast model")
	}
	if strings.TrimSpace(s.APIKey) == "" {
		return streamResult{}, errors.New("no API key configured for the fast model")
	}
	if strings.TrimSpace(s.Model) == "" {
		return streamResult{}, errors.New("no model configured for the fast model")
	}

	started := time.Now()
	res, err := callOnce(ctx, s, t, s.Stream, onFirstToken, started)
	if err != nil && s.Stream && retryWithoutStream(err) {
		res, err = callOnce(ctx, s, t, false, onFirstToken, started)
	}
	res.TotalMS = time.Since(started).Milliseconds()
	return res, err
}

// retryWithoutStream reports whether a rejected streaming request is worth one
// non-streaming attempt: the status codes gateways use for "unsupported".
func retryWithoutStream(err error) bool {
	var se *statusError
	if !errors.As(err, &se) {
		return false
	}
	switch se.Code {
	case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusNotImplemented:
		return true
	}
	return false
}

func callOnce(ctx context.Context, s Settings, t Task, stream bool, onFirstToken func(), started time.Time) (streamResult, error) {
	maxTokens := t.MaxTokens
	if maxTokens <= 0 {
		maxTokens = s.MaxTokens
	}
	payload := chatPayload{
		Model:     s.Model,
		Messages:  []chatMessage{{Role: "system", Content: t.System}, {Role: "user", Content: t.User}},
		Stream:    stream,
		MaxTokens: maxTokens,
		Stop:      t.Stop,
	}
	if s.Temperature >= 0 {
		temp := s.Temperature
		payload.Temperature = &temp
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return streamResult{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatCompletionsURL(s.APIBase), bytes.NewReader(body))
	if err != nil {
		return streamResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if stream {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+s.APIKey)
	// Some gateways (Azure among them) authenticate on this header instead.
	req.Header.Set("api-key", s.APIKey)

	resp, err := channelHTTPClient.Do(req)
	if err != nil {
		return streamResult{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		return streamResult{}, &statusError{Code: resp.StatusCode, Body: truncate(string(raw), 300)}
	}
	if stream && strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		return readSSE(resp.Body, onFirstToken, started)
	}
	return readWhole(resp.Body, onFirstToken, started)
}

// readSSE consumes a server-sent event stream. A stream that breaks midway
// returns the text it did produce, which the service then refuses to hand out.
func readSSE(r io.Reader, onFirstToken func(), started time.Time) (streamResult, error) {
	out := streamResult{Streamed: true}
	var b strings.Builder
	// A local gateway can answer in under a millisecond, so "first token seen"
	// cannot be told from a zero timestamp.
	firstSeen := false

	scanner := bufio.NewScanner(io.LimitReader(r, 1<<22))
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk chatChunk
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			out.Text = b.String()
			return out, fmt.Errorf("fast model stream error: %s", chunk.Error.Message)
		}
		delta := chunkText(chunk)
		if delta == "" {
			continue
		}
		if !firstSeen {
			firstSeen = true
			out.FirstTokenMS = time.Since(started).Milliseconds()
			if onFirstToken != nil {
				onFirstToken()
			}
		}
		b.WriteString(delta)
	}
	out.Text = b.String()
	if err := scanner.Err(); err != nil {
		return out, err
	}
	return out, nil
}

// readWhole handles a gateway that answered with one JSON body instead of a
// stream, which is also what the non-streaming retry gets.
func readWhole(r io.Reader, onFirstToken func(), started time.Time) (streamResult, error) {
	raw, err := io.ReadAll(io.LimitReader(r, 1<<22))
	if err != nil {
		return streamResult{}, err
	}
	var chunk chatChunk
	if err := json.Unmarshal(raw, &chunk); err != nil {
		return streamResult{}, fmt.Errorf("fast model response is not JSON: %s", truncate(string(raw), 200))
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		return streamResult{}, fmt.Errorf("fast model error: %s", chunk.Error.Message)
	}

	text := chunkText(chunk)
	out := streamResult{Text: text}
	if text != "" {
		out.FirstTokenMS = time.Since(started).Milliseconds()
		if onFirstToken != nil {
			onFirstToken()
		}
	}
	return out, nil
}

func chunkText(chunk chatChunk) string {
	if len(chunk.Choices) == 0 {
		return ""
	}
	c := chunk.Choices[0]
	switch {
	case c.Delta.Content != "":
		return c.Delta.Content
	case c.Message.Content != "":
		return c.Message.Content
	default:
		return c.Text
	}
}

func chatCompletionsURL(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	return base + "/chat/completions"
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
