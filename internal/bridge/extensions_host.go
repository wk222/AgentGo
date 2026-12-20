package bridge

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/tool"

	"agentgo/internal/extension"
	"agentgo/internal/governance"
	"agentgo/internal/plugin"
	"agentgo/internal/tools"
)

// This file is the kernel's only extension wiring. Concrete extensions live
// under mods/ and register themselves in internal/extension; adding one never
// adds a file here (only a build-tagged blank import in mods_*.private.go).

var runningExtensions sync.Map // extension id -> extension.Extension

// extensionLLMConfigAccess is the slice of the brain service extensions use
// through the host. It is resolved from the host at Apply time so extension
// assembly never depends on the desktop facade.
type extensionLLMConfigAccess interface {
	GetLLMConfig() map[string]any
	SetLLMConfig(apiBase, apiKey, model, fallbackModel string) map[string]any
}

func extensionPlugin(rt *Runtime, ext extension.Extension) (plugin.Plugin, bool) {
	if rt == nil || ext == nil {
		return plugin.Plugin{}, false
	}
	man := ext.Manifest()
	if man.ID == "" || !extension.Enabled(man.ID) {
		return plugin.Plugin{}, false
	}
	dataDir := rt.DataDir
	return plugin.Plugin{
		Name:   man.ID,
		Inject: []string{svcTools},
		Optional: []string{
			svcBrain,
		},
		Apply: func(c *plugin.Context) error {
			reg, err := plugin.Use[*tools.Registry](c, svcTools)
			if err != nil {
				return err
			}
			host := &extensionHost{rt: rt, dataDir: dataDir, reg: reg, ctx: c, id: man.ID, readLLM: slices.Contains(man.Permissions, "read-llm"), startConv: slices.Contains(man.Permissions, "start-conversation")}
			if brain, err := plugin.Use[extensionLLMConfigAccess](c, svcBrain); err == nil {
				host.brain = brain
			} else {
				log.Printf("[ext:%s] LLM config service unavailable, model binding disabled: %v", man.ID, err)
			}
			if err := ext.Start(context.Background(), host); err != nil {
				host.close()
				return err
			}
			runningExtensions.Store(man.ID, ext)
			c.Effect("extension:"+man.ID, func() {
				ext.Stop()
				runningExtensions.CompareAndDelete(man.ID, ext)
				host.close()
			})
			log.Printf("[ext:%s] running (%s)", man.ID, man.Label)
			return nil
		},
	}, true
}

// extensionHost implements extension.Host for one running extension.
type extensionHost struct {
	rt      *Runtime
	dataDir func() string
	reg     *tools.Registry
	ctx     *plugin.Context
	brain   extensionLLMConfigAccess
	id      string
	readLLM bool // manifest declares the "read-llm" permission

	startConv bool // manifest declares the "start-conversation" permission

	mu         sync.Mutex
	toolNames  []string
	unregister []func()
}

func (h *extensionHost) DataRoot() string {
	if h.dataDir == nil {
		return ""
	}
	return h.dataDir()
}

func (h *extensionHost) DataDir() string {
	root := h.DataRoot()
	if root == "" {
		return ""
	}
	return filepath.Join(root, "extensions", h.id)
}

func (h *extensionHost) Config(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(extension.EnvKey(h.id, key))); v != "" {
		return v
	}
	return def
}

func (h *extensionHost) ConfigBool(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(extension.EnvKey(h.id, key)))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func (h *extensionHost) BindLLM(baseURL, apiKey, model string) error {
	if h.brain == nil {
		return fmt.Errorf("模型配置服务不可用")
	}
	// model doubles as fallback: a stale fallback from another provider would 404 here.
	res := h.brain.SetLLMConfig(baseURL, apiKey, model, model)
	if ok, _ := res["success"].(bool); !ok {
		return fmt.Errorf("SetLLMConfig failed: %v", res["error"])
	}
	return nil
}

func (h *extensionHost) CurrentLLM() (string, bool) {
	if h.brain == nil {
		return "", false
	}
	cur := h.brain.GetLLMConfig()
	base, _ := cur["api_base"].(string)
	keySet, _ := cur["api_key_set"].(bool)
	return base, keySet
}

// ReadLLM returns AgentGo's active model endpoint for extensions that call the
// model themselves (not through the agent loop). It is an optional capability,
// not part of extension.Host: extensions type-assert for it, and it only answers
// when the manifest declares the "read-llm" permission (it exposes the API key).
func (h *extensionHost) ReadLLM() (apiBase, apiKey, model string, ok bool) {
	if !h.readLLM || h.rt == nil {
		return "", "", "", false
	}
	cfg := h.rt.LLMConfig()
	if strings.TrimSpace(cfg.APIBase) == "" || strings.TrimSpace(cfg.Model) == "" {
		return "", "", "", false
	}
	return cfg.APIBase, cfg.APIKey, cfg.Model, true
}

// extensionConversationDeniedTools are the tools a conversation started for an extension never gets. Such a
// conversation reads text an outside party wrote (group messages, alert mails) and runs with nobody watching, so
// it is kept away from everything that runs a command, runs a script, makes a tool of its own or publishes code,
// however the profile would treat a person at the keyboard. The extension's own tools are its way to act.
var extensionConversationDeniedTools = []string{
	"execute_bash", "shell_start", "shell_input", "shell_read", "shell_stop", "run_batch_script", "run_elevated",
	"execute_code", "run_skill_script", "run_uv_skill", "create_tool", "create_tool_from_template",
	"git_commit", "git_push", "github_create_pr",
}

// StartConversation implements extension.ConversationStarter: a new background conversation, the same way a scheduled
// job that is not bound to a session starts one. Refused unless the manifest declares "start-conversation".
func (h *extensionHost) StartConversation(prompt string) (string, error) {
	if !h.startConv {
		return "", fmt.Errorf("extension %q did not declare the start-conversation permission", h.id)
	}
	if h.rt == nil || h.rt.taskHub == nil {
		return "", fmt.Errorf("task hub unavailable")
	}
	if strings.TrimSpace(prompt) == "" {
		return "", fmt.Errorf("empty prompt")
	}
	t, err := h.rt.taskHub.StartRestricted("cron", "", prompt, extensionConversationDeniedTools)
	if err != nil {
		return "", err
	}
	return t.ID, nil
}

// ConversationStatus implements extension.ConversationStarter.
func (h *extensionHost) ConversationStatus(runID string) string {
	if !h.startConv || h.rt == nil || h.rt.taskHub == nil || runID == "" {
		return ""
	}
	t, err := h.rt.taskHub.Get(runID)
	if err != nil {
		return ""
	}
	return t.Status
}

// ProjectOf implements extension.ProjectScoped. A conversation bound to a project answers with it; one that is bound
// to none (a member session, a scheduled run) belongs to the project that is open, as there is only one at a time.
func (h *extensionHost) ProjectOf(ctx context.Context) string {
	if h.rt == nil {
		return ""
	}
	if sid := governance.SessionIDFromContext(ctx); sid != "" {
		if store := h.rt.teamStore(); store != nil {
			if project := store.ProjectOfSession(ctx, sid); project != "" {
				return project
			}
		}
	}
	id, _ := h.rt.ActiveProject()
	return id
}

func (h *extensionHost) RegisterModelLimits(fn extension.ModelLimitsFunc) {
	if fn == nil {
		return
	}
	unreg := registerExtensionModelLimits(fn)
	h.mu.Lock()
	h.unregister = append(h.unregister, unreg)
	h.mu.Unlock()
}

func (h *extensionHost) RegisterTool(name string, t any, mutating bool) error {
	bt, ok := t.(tool.BaseTool)
	if !ok {
		return fmt.Errorf("extension tool %q has type %T, want tool.BaseTool", name, t)
	}
	info, err := bt.Info(context.Background())
	if err != nil {
		return err
	}
	if info.Name != name {
		return fmt.Errorf("extension tool name mismatch: declared %q, tool says %q", name, info.Name)
	}
	risk := governance.RiskLow
	if mutating {
		risk = governance.RiskMedium
	}
	h.ctx.Effect("declare:"+name, h.reg.Declare(tools.Spec{
		Name:     name,
		Source:   "ext:" + h.id,
		Static:   true,
		Mutating: mutating,
		Risk:     risk,
	}))
	h.reg.AddTool(bt)
	h.ctx.Contribute("tool", name, func() { h.reg.RemoveTool(name) })
	h.mu.Lock()
	h.toolNames = append(h.toolNames, name)
	h.mu.Unlock()
	return nil
}

func (h *extensionHost) Logf(format string, args ...any) {
	log.Printf("[ext:"+h.id+"] "+format, args...)
}

func (h *extensionHost) close() {
	h.mu.Lock()
	unreg := h.unregister
	h.unregister = nil
	h.mu.Unlock()
	for _, fn := range unreg {
		fn()
	}
}
