package extpack

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agentgo/internal/declaredtool"
)

const (
	ManifestFileName  = "extension.json"
	ExtensionsDirName = "extensions"
	StateFileName     = "state.json"
)

var validIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// PromptSectionDecl contributes a system prompt block from a Markdown file or inline text.
type PromptSectionDecl struct {
	ID       string `json:"id,omitempty"`
	Title    string `json:"title,omitempty"`
	Priority int    `json:"priority,omitempty"`
	File     string `json:"file,omitempty"`
	Content  string `json:"content,omitempty"`
}

// AppDecl describes a packaged InnerApp contributed by an extension pack.
type AppDecl struct {
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Kind         string   `json:"kind,omitempty"` // workflow | agent | ui
	WorkflowID   string   `json:"workflow_id,omitempty"`
	SystemPrompt string   `json:"system_prompt,omitempty"`
	BundleDir    string   `json:"bundle_dir,omitempty"`
	Exports      []string `json:"exports,omitempty"`
}

// MCPServerDecl describes a preconfigured MCP connector declared by an extension pack.
type MCPServerDecl struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind,omitempty"` // local | remote
	Command     string   `json:"command,omitempty"`
	Args        []string `json:"args,omitempty"`
	URL         string   `json:"url,omitempty"`
	Transport   string   `json:"transport,omitempty"`
	Description string   `json:"description,omitempty"`
}

// HarnessDecl lets an extension pack contribute an additional named working mode preset.
type HarnessDecl struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Label   string `json:"label,omitempty"`
	Desc    string `json:"desc,omitempty"`
	Profile string `json:"profile,omitempty"`
	Canvas  string `json:"canvas,omitempty"`
}

// SubagentDecl lets an extension pack contribute reusable specialist subagent profiles.
type SubagentDecl struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Role         string `json:"role,omitempty"`
	SystemPrompt string `json:"system_prompt,omitempty"`
	ModelHint    string `json:"model_hint,omitempty"`
	// Kind "app" or "tool" makes a scripted member that makes one fixed call without a model (it then needs no
	// system_prompt): an app member names App and Action, a tool member names Tool. Args are the default request fields.
	Kind   string          `json:"kind,omitempty"`
	App    string          `json:"app,omitempty"`
	Action string          `json:"action,omitempty"`
	Tool   string          `json:"tool,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
}

// ProactiveRuleDecl lets an extension pack plug into the proactive agent's discovery loop.
type ProactiveRuleDecl struct {
	ID              string `json:"id"`
	SignalKind      string `json:"signal_kind,omitempty"`
	Match           string `json:"match,omitempty"`
	Task            string `json:"task"`
	ActionKind      string `json:"action_kind,omitempty"`
	ActionBinding   string `json:"action_binding,omitempty"`
	ActionTarget    string `json:"action_target,omitempty"`
	ExecutionPrompt string `json:"execution_prompt,omitempty"`
}

// ServiceDecl declares a local background daemon managed by the extension lifecycle.
type ServiceDecl struct {
	ID              string            `json:"id"`
	Name            string            `json:"name,omitempty"`
	Description     string            `json:"description,omitempty"`
	Command         string            `json:"command"`
	Args            []string          `json:"args,omitempty"`
	Cwd             string            `json:"cwd,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	HealthURL       string            `json:"health_url,omitempty"`
	WebUIURL        string            `json:"web_ui_url,omitempty"`
	AutoStart       *bool             `json:"auto_start,omitempty"`
	ReadyTimeoutSec int               `json:"ready_timeout_sec,omitempty"`
}

// LLMPresetDecl declares an OpenAI-compatible model provider preset contributed by an extension pack.
type LLMPresetDecl struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	APIBase      string   `json:"api_base"`
	DefaultModel string   `json:"default_model,omitempty"`
	Models       []string `json:"models,omitempty"`
	APIKeyEnv    string   `json:"api_key_env,omitempty"`
	APIKeyFile   string   `json:"api_key_file,omitempty"`
	APIKeyURL    string   `json:"api_key_url,omitempty"`
	ServiceID    string   `json:"service_id,omitempty"`
}

// Manifest is the schema of extension.json inside an installable AgentGo Extension Pack.
type Manifest struct {
	SchemaVersion  int                         `json:"schema_version,omitempty"`
	ID             string                      `json:"id"`
	Name           string                      `json:"name"`
	Version        string                      `json:"version,omitempty"`
	Visibility     string                      `json:"visibility,omitempty"` // public | private
	Description    string                      `json:"description,omitempty"`
	Author         string                      `json:"author,omitempty"`
	Category       string                      `json:"category,omitempty"`
	Icon           string                      `json:"icon,omitempty"`
	Homepage       string                      `json:"homepage,omitempty"`
	Tags           []string                    `json:"tags,omitempty"`
	Permissions    []string                    `json:"permissions,omitempty"`
	PromptSections []PromptSectionDecl         `json:"prompt_sections,omitempty"`
	Tools          []declaredtool.DeclaredTool `json:"tools,omitempty"`
	Hooks          map[string]json.RawMessage  `json:"hooks,omitempty"`
	Apps           []AppDecl                   `json:"apps,omitempty"`
	MCPServers     []MCPServerDecl             `json:"mcp_servers,omitempty"`
	Harnesses      []HarnessDecl               `json:"harnesses,omitempty"`
	Subagents      []SubagentDecl              `json:"subagents,omitempty"`
	ProactiveRules []ProactiveRuleDecl         `json:"proactive_rules,omitempty"`
	Services       []ServiceDecl               `json:"services,omitempty"`
	LLMPresets     []LLMPresetDecl             `json:"llm_presets,omitempty"`
	SkillsDir      string                      `json:"skills_dir,omitempty"`
	ExpertsDir     string                      `json:"experts_dir,omitempty"`
	WorkflowsDir   string                      `json:"workflows_dir,omitempty"`
}

// ValidateID checks whether an extension pack id is safe to use as a folder name.
func ValidateID(id string) error {
	id = strings.TrimSpace(id)
	if !validIDRe.MatchString(id) {
		return fmt.Errorf("扩展 ID %q 无效：仅允许小写字母、数字、连字符或下划线，且以字母或数字开头（最多 64 字符）", id)
	}
	return nil
}

// LoadManifest reads and validates extension.json inside dir.
func LoadManifest(dir string) (Manifest, error) {
	path := filepath.Join(dir, ManifestFileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	if err := ValidateID(m.ID); err != nil {
		return Manifest{}, err
	}
	if m.Name == "" {
		return Manifest{}, fmt.Errorf("%s 缺少必填字段 name", ManifestFileName)
	}
	if m.SchemaVersion == 0 {
		m.SchemaVersion = 1
	}
	if strings.EqualFold(strings.TrimSpace(m.Visibility), "private") {
		m.Visibility = "private"
	} else {
		m.Visibility = "public"
	}
	return m, nil
}

// safeJoin resolves rel inside root, rejecting absolute paths and ".." escapes.
func safeJoin(root, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", fmt.Errorf("empty relative path")
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("absolute path %q is not allowed inside an extension pack", rel)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	joined := filepath.Clean(filepath.Join(absRoot, filepath.FromSlash(rel)))
	r, err := filepath.Rel(absRoot, joined)
	if err != nil {
		return "", err
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q escapes extension pack root", rel)
	}
	return joined, nil
}

// expandExtDir substitutes ${EXT_DIR} and $EXT_DIR with slash-normalized extDir so
// commands work consistently across Windows, macOS, and Linux shells/Python.
func expandExtDir(s, extDir string) string {
	if s == "" || extDir == "" {
		return s
	}
	norm := filepath.ToSlash(filepath.Clean(extDir))
	s = strings.ReplaceAll(s, "${EXT_DIR}", norm)
	s = strings.ReplaceAll(s, "$EXT_DIR", norm)
	return s
}
