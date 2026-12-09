package agent

import (
	"net/url"
	"strings"

	"agentgo/internal/ledger"
)

// LLMProviderInfo is the non-secret identity of the endpoint that served a model call.
type LLMProviderInfo struct {
	Provider     string
	Endpoint     string
	MaskedAPIKey string
}

func llmProviderInfoFromConfig(cfg LLMSettings) LLMProviderInfo {
	endpoint := endpointHost(cfg.APIBase)
	return LLMProviderInfo{
		Provider:     normalizeProvider(cfg.Provider, endpointHostname(cfg.APIBase)),
		Endpoint:     endpoint,
		MaskedAPIKey: ledger.MaskAPIKey(cfg.APIKey),
	}
}

func endpointHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Host)
}

func endpointHostname(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func normalizeProvider(explicit, host string) string {
	if v := strings.ToLower(strings.TrimSpace(explicit)); v != "" {
		return v
	}
	return providerName(host)
}

// InferProvider normalizes the non-secret provider identity of an OpenAI-compatible endpoint.
func InferProvider(apiBase string) string {
	return providerName(endpointHostname(apiBase))
}

func providerName(host string) string {
	if host == "" {
		return ""
	}
	if strings.Contains(host, "openai.azure.com") || strings.Contains(host, "cognitiveservices.azure.com") {
		return "azure-openai"
	}
	known := map[string]string{
		"api.openai.com":                    "openai",
		"api.deepseek.com":                  "deepseek",
		"api.anthropic.com":                 "anthropic",
		"generativelanguage.googleapis.com": "google",
		"dashscope.aliyuncs.com":            "dashscope",
		"open.bigmodel.cn":                  "zhipu",
		"api.moonshot.cn":                   "moonshot",
	}
	if p, ok := known[host]; ok {
		return p
	}
	return strings.TrimPrefix(host, "api.")
}
