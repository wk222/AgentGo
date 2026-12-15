package bridge

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTestPNG saves a tiny valid image the analyzer can read.
func writeTestPNG(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "shot.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMakeVisionAnalyzerEndToEnd(t *testing.T) {
	var gotPrompt, gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Model    string `json:"model"`
			Messages []struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Errorf("bad request body: %v", err)
		}
		gotModel = req.Model
		for _, part := range req.Messages[0].Content {
			if part.Type == "text" {
				gotPrompt = part.Text
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"button is at the top right"}}]}`))
	}))
	defer srv.Close()

	analyze := makeVisionAnalyzer(func() LLMConfig {
		return LLMConfig{APIBase: srv.URL, APIKey: "k", Model: "vlm-x"}
	})
	out, err := analyze(context.Background(), writeTestPNG(t), "is the submit button visible?", "web_frontend")
	if err != nil {
		t.Fatal(err)
	}
	if out != "button is at the top right" {
		t.Errorf("got %q", out)
	}
	if gotModel != "vlm-x" {
		t.Errorf("model %q, want vlm-x", gotModel)
	}
	if !strings.Contains(gotPrompt, "is the submit button visible?") {
		t.Errorf("question missing from prompt: %q", gotPrompt)
	}
	if !strings.Contains(gotPrompt, "web frontend") {
		t.Errorf("scenario framing missing from prompt: %q", gotPrompt)
	}
}

func TestMakeVisionAnalyzerWithoutEndpoint(t *testing.T) {
	analyze := makeVisionAnalyzer(func() LLMConfig { return LLMConfig{} })
	if _, err := analyze(context.Background(), writeTestPNG(t), "q", "general"); err == nil {
		t.Fatal("expected an error when the gateway is unconfigured")
	}
}

func TestVisionAdvisorPromptFramesTheQuestion(t *testing.T) {
	p := visionAdvisorPrompt("", "desktop_ui")
	if !strings.Contains(p, "desktop UI") {
		t.Errorf("scenario missing: %q", p)
	}
	if !strings.Contains(p, "anything broken") {
		t.Errorf("empty question should fall back to a defect scan: %q", p)
	}
}
