package bridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"agentgo/internal/agent"
	"agentgo/internal/config"
	"agentgo/internal/governance"
)

// LLMConfig mirrors PyBot llm_config (OpenAI-compatible endpoint).
type LLMConfig struct {
	APIBase         string `json:"api_base"`
	Provider        string `json:"provider,omitempty"`
	APIKey          string `json:"api_key"`
	Model           string `json:"model"`
	FallbackModel   string `json:"fallback_model,omitempty"`
	ContextWindow   int    `json:"context_window,omitempty"`
	MaxOutputTokens int    `json:"max_output_tokens,omitempty"`
}

// GovernanceConfig persists control preset (strict / balanced / open) plus the
// per-surface overrides. An empty Surfaces map (or an absent key) means "same as
// ControlMode", so an existing config file loads and behaves exactly as before.
type GovernanceConfig struct {
	ControlMode string `json:"control_mode"`
	// Surfaces maps a surface name ("hostShell", "fileEdit", …) to its mode.
	Surfaces map[string]string `json:"surfaces,omitempty"`
	// MaxCallsPerTool replaces the preset's per-run cap on one tool's calls (the whole run
	// counts, sub-agents included). Zero keeps the preset's value.
	MaxCallsPerTool int `json:"max_calls_per_tool,omitempty"`
}

// WorkspaceConfig persists the trusted workspace root used by the desktop IDE.
type WorkspaceConfig struct {
	Root string `json:"root,omitempty"`
}

type appConfigFile struct {
	LLM        LLMConfig        `json:"llm"`
	Governance GovernanceConfig `json:"governance"`
	Workspace  WorkspaceConfig  `json:"workspace,omitempty"`
}

// DefaultLLMConfig points at the user's custom relay; override via config.json or env.
func DefaultLLMConfig() LLMConfig {
	apiBase := "https://api.openai.com/v1"
	apiKey := config.APIKey.Get()
	model := config.Model.Get()

	if apiKey == "" {
		if azKey := os.Getenv("AZURE_OPENAI_API_KEY"); azKey != "" {
			if azEp := os.Getenv("AZURE_OPENAI_API_ENDPOINT"); azEp != "" {
				apiKey = azKey
				apiBase = strings.TrimRight(azEp, "/") + "/openai/v1/"
				model = azureDeployment()
			}
		}
	}

	return LLMConfig{
		APIBase: apiBase,
		APIKey:  apiKey,
		Model:   model,
	}
}

// azureDeployment is the Azure deployment name, defaulting to the Luna deployment.
func azureDeployment() string {
	if v := config.AzureDeployment.Get(); v != "" {
		return v
	}
	return "gpt-6-luna"
}

func configPath(dataDir string) string {
	return filepath.Join(dataDir, "config.json")
}

func loadAppConfig(dataDir string) (LLMConfig, GovernanceConfig, WorkspaceConfig) {
	cfg := DefaultLLMConfig()
	gov := GovernanceConfig{ControlMode: "balanced"}
	ws := WorkspaceConfig{}
	b, err := os.ReadFile(configPath(dataDir))
	if err != nil {
		return cfg, gov, ws
	}
	var stored appConfigFile
	if json.Unmarshal(b, &stored) == nil {
		if stored.LLM.APIBase != "" {
			cfg.APIBase = stored.LLM.APIBase
		}
		if stored.LLM.APIKey != "" {
			cfg.APIKey = stored.LLM.APIKey
		}
		if stored.LLM.Provider != "" {
			cfg.Provider = stored.LLM.Provider
		}
		if stored.LLM.Model != "" {
			cfg.Model = stored.LLM.Model
		}
		cfg.ContextWindow = stored.LLM.ContextWindow
		cfg.MaxOutputTokens = stored.LLM.MaxOutputTokens
		if stored.LLM.FallbackModel != "" {
			cfg.FallbackModel = stored.LLM.FallbackModel
		}
		if stored.Governance.ControlMode != "" {
			gov.ControlMode = stored.Governance.ControlMode
		}
		if stored.Governance.MaxCallsPerTool > 0 {
			gov.MaxCallsPerTool = stored.Governance.MaxCallsPerTool
		}
		if len(stored.Governance.Surfaces) > 0 {
			clean := make(map[string]string, len(stored.Governance.Surfaces))
			for name, mode := range stored.Governance.Surfaces {
				s := governance.Surface(strings.TrimSpace(name))
				m := strings.TrimSpace(strings.ToLower(mode))
				if governance.ValidSurface(s) && (m == "strict" || m == "balanced" || m == "open") {
					clean[string(s)] = m
				}
			}
			if len(clean) > 0 {
				gov.Surfaces = clean
			}
		}
		if stored.Workspace.Root != "" {
			ws.Root = stored.Workspace.Root
		}
	}
	if cfg.APIKey == "" {
		if azKey := os.Getenv("AZURE_OPENAI_API_KEY"); azKey != "" {
			if azEp := os.Getenv("AZURE_OPENAI_API_ENDPOINT"); azEp != "" {
				cfg.APIKey = azKey
				if cfg.APIBase == "" || cfg.APIBase == "https://api.openai.com/v1" {
					cfg.APIBase = strings.TrimRight(azEp, "/") + "/openai/v1/"
				}
				if cfg.Model == "" || cfg.Model == "gpt-4o-mini" {
					cfg.Model = azureDeployment()
				}
			}
		}
	}
	// The flag is declared as "overrides config.json when set", and launchers
	// (cmd/*, tests, CI) rely on that to point a process at another key without
	// rewriting the user's saved configuration. It wins over the stored key.
	if k := config.APIKey.Get(); k != "" {
		cfg.APIKey = k
	}
	return cfg, gov, ws
}

func loadConfig(dataDir string) LLMConfig {
	cfg, _, _ := loadAppConfig(dataDir)
	return cfg
}

func saveAppConfig(dataDir string, cfg LLMConfig, gov GovernanceConfig, ws WorkspaceConfig) error {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	payload := appConfigFile{LLM: cfg, Governance: gov, Workspace: ws}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configPath(dataDir), b, 0o600)
}

func saveConfig(dataDir string, cfg LLMConfig) error {
	_, gov, ws := loadAppConfig(dataDir)
	return saveAppConfig(dataDir, cfg, gov, ws)
}

func (c LLMConfig) agentSettings() agent.LLMSettings {
	provider := c.Provider
	if provider == "" {
		provider = agent.InferProvider(c.APIBase)
	}
	return agent.LLMSettings{APIBase: c.APIBase, Provider: provider, APIKey: c.APIKey, Model: c.Model, FallbackModel: c.FallbackModel, ContextWindow: c.ContextWindow, MaxOutputTokens: c.MaxOutputTokens}
}
