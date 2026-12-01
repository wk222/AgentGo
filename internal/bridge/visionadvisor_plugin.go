package bridge

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"agentgo/internal/config"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
	"agentgo/internal/visionocr"
)

// visionAdvisorPlugin wires the `vision_advisor` tool to a real multimodal
// backend. The tool is registered statically for every build, but without this
// plugin its global analyzer is nil and it falls back to file metadata that
// never looked at the image — worse than useless, because it reads like an
// analysis. The backend is the same gateway VLM the OCR plugin uses, so a
// deployment that already has a vision model on the gateway gets screenshot
// analysis with no new configuration:
//
//	AGENTGO_VISION_MODEL=<name>   model that reads images (empty = chat model)
//
// The analyzer resolves endpoint and model lazily on every call, so configuring
// the gateway after boot needs no restart.
func visionAdvisorPlugin(env visionocrEnv) (plugin.Plugin, bool) {
	if env.Endpoint == nil {
		return plugin.Plugin{}, false
	}
	return plugin.Plugin{
		Name:   "visionadvisor",
		Inject: []string{svcTools},
		Apply: func(c *plugin.Context) error {
			tools.SetGlobalVisionAnalyzer(makeVisionAnalyzer(env.Endpoint))
			c.Contribute("analyzer", "vision_advisor", func() { tools.SetGlobalVisionAnalyzer(nil) })
			log.Printf("[visionadvisor] analyzer wired to gateway vlm")
			return nil
		},
	}, true
}

// visionAdvisorPrompt frames the caller's question so the model answers it
// instead of narrating the image, the same problem defaultOCRPrompt solves.
func visionAdvisorPrompt(prompt, scenario string) string {
	var b strings.Builder
	switch scenario {
	case "web_frontend":
		b.WriteString("You are auditing a web frontend screenshot. ")
	case "desktop_ui":
		b.WriteString("You are analyzing a desktop UI screenshot, helping locate elements by coordinates. ")
	default:
		b.WriteString("You are analyzing an image. ")
	}
	b.WriteString("Answer the question below concretely: name positions, coordinates, or specific defects. Do not narrate the image, do not hedge.\n\nQuestion: ")
	b.WriteString(strings.TrimSpace(prompt))
	if strings.TrimSpace(prompt) == "" {
		b.WriteString("Describe what is visible, focusing on anything broken, misaligned, or unusual.")
	}
	return b.String()
}

// makeVisionAnalyzer builds the analyzer vision_advisor delegates to, kept
// separate from the plugin so tests can drive it without a runtime.
func makeVisionAnalyzer(endpoint func() LLMConfig) tools.VisionAnalyzerFunc {
	vlm := visionocr.NewVLM(visionocr.VLMConfig{
		Endpoint: func() (string, string) {
			cfg := endpoint()
			return cfg.APIBase, cfg.APIKey
		},
		Model: func() string {
			for _, candidate := range []string{
				config.VisionModel.Get(),
				endpoint().Model,
			} {
				if v := strings.TrimSpace(candidate); v != "" {
					return v
				}
			}
			return ""
		},
		Timeout: 120 * time.Second,
	})
	return func(ctx context.Context, filePath, prompt, scenario string) (string, error) {
		if !vlm.Available(ctx) {
			return "", fmt.Errorf("no vision backend: model gateway unconfigured")
		}
		res, err := vlm.Recognize(ctx, visionocr.MediaRef{Path: filePath}, visionocr.Options{Prompt: visionAdvisorPrompt(prompt, scenario)})
		if err != nil {
			return "", err
		}
		if res == nil || strings.TrimSpace(res.Text) == "" {
			return "", fmt.Errorf("vision model returned an empty analysis")
		}
		return res.Text, nil
	}
}
