package agent

import "testing"

func TestLLMProviderInfoNormalizesEndpoint(t *testing.T) {
	meta := llmProviderInfoFromConfig(LLMSettings{APIBase: "https://api.deepseek.com/v1", APIKey: "sk-1234567890abcdef"})
	if meta.Provider != "deepseek" || meta.Endpoint != "api.deepseek.com" {
		t.Fatalf("unexpected provider metadata: %+v", meta)
	}
	if meta.MaskedAPIKey != "sk-123***cdef" {
		t.Fatalf("masked key=%q", meta.MaskedAPIKey)
	}
}

func TestLLMProviderInfoPrefersExplicitProvider(t *testing.T) {
	meta := llmProviderInfoFromConfig(LLMSettings{APIBase: "https://relay.example/openai/v1", Provider: "Corp-Relay"})
	if meta.Provider != "corp-relay" {
		t.Fatalf("explicit provider was not preserved: %+v", meta)
	}
}

func TestInferProviderIgnoresPortAndDoesNotTreatOpenAIPathAsAzure(t *testing.T) {
	if got := InferProvider("http://localhost:11434/v1"); got != "localhost" {
		t.Fatalf("local provider=%q", got)
	}
	if got := InferProvider("https://relay.example/openai/v1"); got != "relay.example" {
		t.Fatalf("custom relay must not be classified as azure: %q", got)
	}
}

func TestLLMProviderInfoEmptyConfigKeepsLegacyIdentityEmpty(t *testing.T) {
	meta := llmProviderInfoFromConfig(LLMSettings{})
	if meta.Provider != "" || meta.Endpoint != "" {
		t.Fatalf("empty config must not create endpoint identity: %+v", meta)
	}
	if meta.MaskedAPIKey != "UNKNOWN" {
		t.Fatalf("empty key mask=%q", meta.MaskedAPIKey)
	}
}
