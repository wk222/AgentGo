package studio

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// VideoProvider is the seam between the production line and whichever service makes the clip.
// Submit returns the provider's task id as soon as the job is accepted; Poll reports it; Download fetches the
// file. Splitting them is what lets a restart pick a job up again instead of paying for a second one.
type VideoProvider interface {
	Submit(ctx context.Context, t Ticket, firstFramePath string) (taskID string, err error)
	Poll(ctx context.Context, taskID string) (VideoStatus, error)
	Download(ctx context.Context, url, dest string) error
}

// VideoStatus is a provider job's state. Status is queued | running | succeeded | failed.
type VideoStatus struct {
	Status string
	URL    string
	Error  string
}

// MuseClient talks to a local muse2api gateway (OpenAI-shaped /v1/videos and /v1/chat/completions).
type MuseClient struct {
	BaseURL string
	Key     string
	HTTP    *http.Client
}

// NewMuseClient reads the gateway key from the configured file.
func NewMuseClient(c Config) (*MuseClient, error) {
	key, err := os.ReadFile(c.MuseKeyFile)
	if err != nil {
		return nil, fmt.Errorf("muse key: %w", err)
	}
	return &MuseClient{BaseURL: strings.TrimRight(c.MuseBaseURL, "/"), Key: strings.TrimSpace(string(key)), HTTP: &http.Client{Timeout: 120 * time.Second}}, nil
}

func (m *MuseClient) do(ctx context.Context, method, path string, body any, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, m.BaseURL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+m.Key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("muse %s %s: HTTP %d: %s", method, path, resp.StatusCode, truncate(string(data), 300))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

func dataURI(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	mt := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if mt == "" {
		mt = "image/jpeg"
	}
	return "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString(b), nil
}

// museSize turns an aspect ratio into the pixel size sent to muse. Measured 2026-11-29 with the same prompt and
// first frame: size "9:16" gave 896x1024 for a 10 s request and 720x1280 for a 15 s request, so the ratio word is
// not a reliable instruction; "720x1280" gave 720x1280. Only 9:16 has been measured, other values pass through.
func museSize(ratio string) string {
	if ratio == "9:16" {
		return "720x1280"
	}
	return ratio
}

// Submit starts an image-to-video job. The gateway only accepts one first frame.
func (m *MuseClient) Submit(ctx context.Context, t Ticket, firstFramePath string) (string, error) {
	img, err := dataURI(firstFramePath)
	if err != nil {
		return "", err
	}
	var out struct {
		ID    string `json:"id"`
		Error any    `json:"error"`
	}
	err = m.do(ctx, http.MethodPost, "/v1/videos", map[string]any{
		"model": t.Model, "prompt": t.Prompt, "duration": t.DurationS, "size": museSize(t.Ratio), "image": img,
	}, &out)
	if err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", fmt.Errorf("muse: submit returned no task id")
	}
	return out.ID, nil
}

// Poll reads the job state; unknown statuses are reported as running so a new word does not end the wait early.
func (m *MuseClient) Poll(ctx context.Context, taskID string) (VideoStatus, error) {
	var out struct {
		Status string `json:"status"`
		Error  any    `json:"error"`
		Result *struct {
			URL string `json:"url"`
		} `json:"result"`
	}
	if err := m.do(ctx, http.MethodGet, "/v1/videos/"+taskID, nil, &out); err != nil {
		return VideoStatus{}, err
	}
	st := VideoStatus{Status: out.Status}
	if out.Result != nil {
		st.URL = out.Result.URL
	}
	if out.Error != nil {
		st.Error = fmt.Sprint(out.Error)
	}
	switch out.Status {
	case "succeeded", "completed":
		st.Status = "succeeded"
	case "failed", "error", "cancelled", "interrupted":
		st.Status = "failed"
	case "queued", "pending":
		st.Status = "queued"
	default:
		st.Status = "running"
	}
	return st, nil
}

// Download fetches url to dest through a temp file, so a half-downloaded clip never sits at the final path.
func (m *MuseClient) Download(ctx context.Context, url, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+m.Key)
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("muse download: HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp := dest + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

// ChatWithImage asks a vision-capable chat model one question about one image and returns the text reply.
func (m *MuseClient) ChatWithImage(ctx context.Context, model, question, imagePath string) (string, error) {
	img, err := dataURI(imagePath)
	if err != nil {
		return "", err
	}
	body := map[string]any{"model": model, "messages": []any{map[string]any{
		"role": "user", "content": []any{
			map[string]any{"type": "text", "text": question},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": img}},
		}}}}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := m.do(ctx, http.MethodPost, "/v1/chat/completions", body, &out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("muse chat: no choices")
	}
	return out.Choices[0].Message.Content, nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
