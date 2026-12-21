package agent

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/config"
	"agentgo/internal/fastmodel"
)

func (r *Runner) newOpenAIModel(ctx context.Context, cfg LLMSettings, modelName string) (model.ToolCallingChatModel, error) {
	if m, ok := r.appMemberModelFor(ctx); ok {
		return m, nil
	}
	name := strings.TrimSpace(modelName)
	if name == "" {
		name = cfg.Model
	}
	policy := CanvasPolicyFromContext(ctx)
	timeout := policy.LLMTimeout
	if timeout == 0 {
		timeout = 120 * time.Second
	}
	if responsesEnabled() {
		return newResponsesModel(cfg, name, timeout, llmHTTPClient(timeout)), nil
	}
	mc := &openai.ChatModelConfig{
		APIKey: cfg.APIKey, BaseURL: cfg.APIBase, Model: name,
		Timeout: timeout,
	}
	if limit := modelOutputLimit(cfg); limit > 0 {
		mc.MaxTokens = &limit
	}
	// Reasoning models (e.g. Azure gpt-5/o-series deployments) reject function tools on
	// /chat/completions unless reasoning_effort is "none". Opt-in, default unchanged.
	if v := config.ReasoningEffort.Get(); v != "" {
		mc.ReasoningEffort = openai.ReasoningEffortLevel(v)
	} else if strings.Contains(strings.ToLower(name), "luna") || strings.Contains(strings.ToLower(name), "gpt-5") {
		mc.ReasoningEffort = openai.ReasoningEffortLevel("none")
	}
	if hc := llmHTTPClient(timeout); hc != nil {
		mc.HTTPClient = hc
	}
	return openai.NewChatModel(ctx, mc)
}

func (r *Runner) modelFailoverConfig(ctx context.Context, cfg LLMSettings) (*adk.ModelFailoverConfig[*schema.Message], error) {
	fbName := strings.TrimSpace(cfg.FallbackModel)
	if fbName == "" {
		return nil, nil
	}
	fallback, err := r.newOpenAIModel(ctx, cfg, fbName)
	if err != nil {
		return nil, err
	}
	return &adk.ModelFailoverConfig[*schema.Message]{
		MaxRetries: 1,
		ShouldFailover: func(_ context.Context, _ *schema.Message, err error) bool {
			return err != nil
		},
		GetFailoverModel: func(_ context.Context, fc *adk.FailoverContext[*schema.Message]) (model.BaseModel[*schema.Message], []*schema.Message, error) {
			return fallback, fc.InputMessages, nil
		},
	}, nil
}

// newFastModel builds the model a cheap side task runs on. The fast channel is
// a chat-completions endpoint of its own, so it never takes the Responses path
// the chat model may be configured for, and it sets no reasoning effort.
func (r *Runner) newFastModel(ctx context.Context, base, key, name string) (model.BaseModel[*schema.Message], error) {
	policy := CanvasPolicyFromContext(ctx)
	timeout := policy.LLMTimeout
	if timeout == 0 {
		timeout = 120 * time.Second
	}
	mc := &openai.ChatModelConfig{APIKey: key, BaseURL: base, Model: name, Timeout: timeout}
	if hc := llmHTTPClient(timeout); hc != nil {
		mc.HTTPClient = hc
	}
	return openai.NewChatModel(ctx, mc)
}

// summaryModel returns the model the context summary runs on, or nil to leave it
// on the chat model. It is only another model when the flag asks for it and the
// fast channel has a model of its own to offer.
func (r *Runner) summaryModel(ctx context.Context, cfg LLMSettings) model.BaseModel[*schema.Message] {
	if !config.FastSummary.On() {
		return nil
	}
	fast := fastmodel.Resolve(fastmodel.MainModel{APIBase: cfg.APIBase, APIKey: cfg.APIKey, Model: cfg.Model})
	if !fast.Available() {
		return nil
	}
	m, err := r.newFastModel(ctx, fast.APIBase, fast.APIKey, fast.Model)
	if err != nil {
		log.Printf("[context] fast summary model unavailable (%v); the chat model summarizes", err)
		return nil
	}
	return m
}

// buildChatModelAgent constructs a ChatModelAgent for one ADK turn (TurnLoop / Query).
func (r *Runner) buildChatModelAgent(ctx context.Context, cfg LLMSettings) (*adk.ChatModelAgent, error) {
	chatModel, err := r.newOpenAIModel(ctx, cfg, cfg.Model)
	if err != nil {
		return nil, err
	}
	handlers, err := r.buildADKHandlers(withModelName(ctx, cfg.Model), chatModel, r.summaryModel(ctx, cfg))
	if err != nil {
		return nil, err
	}
	sm := SessionModeFromContext(ctx)
	toolList := RegistryToolsForMode(r.toolReg, sm)
	if r.runtimeSessions != nil && SessionIDFromContext(ctx) != "" {
		historyTool, err := newSessionHistoryTool(r.runtimeSessions, SessionIDFromContext(ctx))
		if err != nil {
			return nil, err
		}
		toolList = append(toolList, historyTool)
	}
	toolsCfg := adk.ToolsConfig{ToolsNodeConfig: r.toolsNodeConfig(toolList)}
	dynamicTools := RegistryDynamicToolsForMode(r.toolReg, sm)
	r.writeToolSnapshot(ctx, sm, cfg.Model, toolList, dynamicTools)
	failover, err := r.modelFailoverConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	agentCfg := &adk.ChatModelAgentConfig{
		Name:                "agentgo",
		Description:         "AgentGo desktop agent",
		Model:               chatModel,
		ToolsConfig:         toolsCfg,
		Handlers:            handlers,
		MaxIterations:       r.maxIterationsFor(ctx),
		ModelRetryConfig:    DefaultModelRetryConfig(),
		ModelFailoverConfig: failover,
	}
	agentCfg.Instruction = chatAgentInstruction(ctx, cfg.Model, toolList, dynamicTools,
		r.runtimeSessions != nil && SessionIDFromContext(ctx) != "")
	return adk.NewChatModelAgent(ctx, agentCfg)
}
