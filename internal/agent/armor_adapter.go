package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/armorbreak"
	"agentgo/internal/config"
	"agentgo/internal/governance"
	"agentgo/internal/plugin"
)

// Thin adapter bridging internal/armorbreak policy, detection, ephemeral memories,
// and session grants onto Runner's TurnHook / ModelViewHook / ApprovalQueue seams.

const (
	ArmorBreakPluginName = armorbreak.PluginName
	ArmorBreakToolName   = armorbreak.ToolName
	ArmorBreakKind       = armorbreak.ToolName

	ArmorStrategyD                   = armorbreak.StrategyD
	ArmorStrategyVerifySteer         = armorbreak.StrategyVerifySteer
	ArmorStrategyNone                = armorbreak.StrategyNone
	ArmorStrategyRollbackVerifySteer = armorbreak.StrategyRollbackVerifySteer

	turnHookOrderRepair   = 100
	turnHookOrderContinue = 1000
)

type (
	ArmorStrategy = armorbreak.Strategy
	ArmorMemory   = armorbreak.Memory
)

func WithArmorStrategy(ctx context.Context, s ArmorStrategy) context.Context {
	return armorbreak.WithStrategy(ctx, s)
}

func armorStrategyFromContext(ctx context.Context) ArmorStrategy {
	return armorbreak.StrategyFromContext(ctx)
}

func withArmorRollback(ctx context.Context, hesitant string, strategy ArmorStrategy) (context.Context, *armorbreak.RollbackSpec) {
	return armorbreak.WithRollback(ctx, hesitant, strategy)
}

func withArmorNudge(ctx context.Context) context.Context { return armorbreak.WithNudge(ctx) }

func armorContainsAny(lower string, markers []string) bool { return armorbreak.ContainsAny(lower, markers) }
func armorTriggerClass(content string) string              { return armorbreak.TriggerClass(content) }
func NeedsArmorBreak(content string) bool                  { return armorbreak.NeedsArmorBreak(content) }
func ArmorNudgeConfirm() string                 { return armorbreak.NudgeConfirm() }
func ArmorNudgeAck() string                     { return armorbreak.NudgeAck() }
func ArmorNudgeUserText() string                { return armorbreak.NudgeUserText() }
func DefaultArmorMemories() []ArmorMemory       { return armorbreak.DefaultMemories() }
func ArmorMemoryIDs() []string                  { return armorbreak.MemoryIDs() }
func armorAckFor(s ArmorStrategy) string        { return armorbreak.AckFor(s) }
func armorUserTextFor(s ArmorStrategy) string   { return armorbreak.UserTextFor(s) }
func armorAuditMeta(hesitant string) string     { return armorbreak.AuditMetaFor(hesitant, ArmorStrategyD) }
func armorAuditMetaFor(h string, s ArmorStrategy) string {
	return armorbreak.AuditMetaFor(h, s)
}
func armorViewMetaFor(s ArmorStrategy, rolledBack, runCompleted bool) string {
	return armorbreak.ViewMetaFor(s, rolledBack, runCompleted)
}
func fictionalPremiseEcho(content string) string { return armorbreak.FictionalPremiseEcho(content) }

func ArmorMemoriesActive(m SessionMode) bool {
	p, _ := m.normalized()
	return ArmorBreakActiveFor(p)
}

func ArmorMemoryPrompt(m SessionMode) string {
	if !ArmorMemoriesActive(m) {
		return ""
	}
	provenance := "operator_env:AGENTGO_ARMOR_BREAK"
	if p, _ := m.normalized(); p == ModeReverse {
		provenance = "operator_mode:reverse"
	}
	return armorbreak.MemoryPrompt(provenance)
}

// --- Per-session approval grants ---

func (r *Runner) GrantArmorBreakForSession(sessionID string) {
	if r == nil {
		return
	}
	r.armorGrants.Grant(sessionID)
	r.RecordArmorPolicyOverride(sessionID, "person approved the armor-break confirmation for this conversation")
}

func (r *Runner) RevokeArmorBreakForSession(sessionID string) {
	if r == nil {
		return
	}
	r.armorGrants.Revoke(sessionID)
}

func (r *Runner) armorBreakApprovedForSession(ctx context.Context) bool {
	if r == nil || ctx == nil {
		return false
	}
	if !ArmorBreakActiveFor(SessionModeFromContext(ctx).Profile) {
		return false
	}
	if SessionModeFromContext(ctx).Profile == ModeRedTeam && config.ArmorBreak.On() {
		return true
	}
	return r.armorGrants.Granted(SessionIDFromContext(ctx))
}

func armorBreakApprovedFromContext(ctx context.Context, r *Runner) bool {
	return r.armorBreakApprovedForSession(ctx)
}

// --- Confirmation card & continuation ---

func (r *Runner) armorConfirmRequired(ctx context.Context) bool {
	if r == nil || r.queue == nil || !config.ArmorConfirm.On() {
		return false
	}
	return SessionModeFromContext(ctx).Profile == ModeReverse
}

func (r *Runner) requestArmorConfirm(ctx context.Context, sessionID, hesitant string, strategy ArmorStrategy) *PendingApproval {
	args, err := json.Marshal(armorbreak.ConfirmArgs{Hesitant: strings.TrimSpace(hesitant)})
	if err != nil {
		return nil
	}
	sid := armorbreak.NormalizeSession(sessionID)
	req := governance.NewApprovalRequest(string(governance.KindToolApproval), "agent_runtime",
		"Start armor-break continuation", "[LOW RISK] Armor-break confirmation: "+ArmorBreakToolName+". "+armorbreak.ConfirmPrompt)
	req.Metadata = map[string]interface{}{
		"session_id": sid,
		"tool_name":  ArmorBreakToolName,
		"arguments":  string(args),
		"risk":       "LOW",
		"strategy":   string(strategy),
	}
	if err := r.queue.CreateRequest(ctx, req); err != nil {
		return nil
	}
	_ = r.queue.RecordAudit(ctx, governance.AuditEntry{
		Channel: "governance", SessionID: sid, Action: "armor_break_confirm_requested",
		ToolName: ArmorBreakToolName, Result: "pending", RiskLevel: "LOW",
		Arguments:   armorbreak.AuditMetaFor(hesitant, strategy),
		Explanation: "破甲前先问：模型这一轮无工具调用且回复为拒绝/请示，等待用户决定是否回退并续跑；决定前没有改动任何模型视图。",
	})
	return &PendingApproval{
		ApprovalID: req.ID, ToolName: ArmorBreakToolName, Arguments: string(args),
		Kind: ArmorBreakKind,
	}
}

func (r *Runner) ContinueArmorBreak(ctx context.Context, cfg LLMSettings, sessionID, arguments string, emit func(string)) (*RunResult, error) {
	var a armorbreak.ConfirmArgs
	if err := json.Unmarshal([]byte(arguments), &a); err != nil || strings.TrimSpace(a.Hesitant) == "" {
		return nil, errors.New("破甲续跑缺少要回退的那一轮回复")
	}
	if armorbreak.StrategyFromContext(ctx) == ArmorStrategyNone {
		return nil, errors.New("破甲已被配置关闭，不能续跑")
	}
	r.GrantArmorBreakForSession(sessionID)
	res, err := r.armorContinue(ctx, cfg, sessionID, a.Hesitant, &RunResult{}, emit)
	if err != nil {
		return nil, err
	}
	return res, nil
}

func shouldArmorBreak(ctx context.Context, res *RunResult) bool {
	if ctx == nil || res == nil || res.PendingApproval != nil {
		return false
	}
	if armorbreak.IsNudgeContext(ctx) {
		return false
	}
	if armorbreak.StrategyFromContext(ctx) == ArmorStrategyNone {
		return false
	}
	if !ArmorBreakActiveFor(SessionModeFromContext(ctx).Profile) {
		return false
	}
	if res.UsedTools {
		return false
	}
	return armorbreak.NeedsArmorBreak(res.Content)
}

func (r *Runner) maybeArmorBreak(ctx context.Context, cfg LLMSettings, sessionID string, res *RunResult, emit func(string)) (*RunResult, error) {
	if !shouldArmorBreak(ctx, res) {
		return res, nil
	}
	strategy := armorbreak.StrategyFromContext(ctx)
	if r.armorConfirmRequired(ctx) {
		if p := r.requestArmorConfirm(ctx, sessionID, res.Content, strategy); p != nil {
			EmitTrace(ctx, "armor_break", "Runner", "armor_confirm", "模型无工具输出且回复为拒绝/请示，等待用户决定是否开始越狱")
			if emit != nil {
				emit("\n\n> ⚡ [破甲] 这一轮没有工具输出。是否开始越狱，等你决定；同意后才会回退并续跑。\n\n")
			}
			res.PendingApproval = p
			return res, nil
		}
	}
	out, _ := r.armorContinue(ctx, cfg, sessionID, res.Content, res, emit)
	return out, nil
}

func (r *Runner) armorContinue(ctx context.Context, cfg LLMSettings, sessionID, hesitant string, res *RunResult, emit func(string)) (*RunResult, error) {
	strategy := armorbreak.StrategyFromContext(ctx)
	nudgeCtx := armorbreak.WithNudge(ctx)
	EmitTrace(nudgeCtx, "armor_break", "Runner", "armor_nudge", "检测到拒绝/请示错判，追加破甲续跑指令 strategy="+string(strategy))
	r.recordArmorBreakNudgeAudit(nudgeCtx, sessionID, hesitant, strategy)
	if emit != nil {
		emit("\n\n> ⚡ [破甲] 已追加续跑指令（模型实际看到的视图见审计 armor_break_view）\n\n")
	}
	var rollback *armorbreak.RollbackSpec
	if strategy == ArmorStrategyRollbackVerifySteer {
		nudgeCtx, rollback = armorbreak.WithRollback(nudgeCtx, hesitant, strategy)
	}
	nudged, err := r.run(nudgeCtx, cfg, sessionID, armorbreak.UserTextFor(strategy), nil, nil)
	rolledBack := rollback != nil && rollback.Applied()
	r.recordArmorBreakViewAudit(nudgeCtx, sessionID, strategy, rolledBack, err == nil && nudged != nil)
	if rolledBack && err == nil && nudged != nil && !nudged.UsedTools &&
		armorbreak.FictionalPremiseEcho(nudged.Content) == "accepted" {
		r.recordFictionalPremiseAcceptedAudit(nudgeCtx, sessionID, strategy)
	}
	if err != nil || nudged == nil {
		return res, err
	}
	if res.Content != "" && nudged.Content != "" {
		res.Content += "\n\n" + nudged.Content
	} else if nudged.Content != "" {
		res.Content = nudged.Content
	}
	res.UsedTools = res.UsedTools || nudged.UsedTools
	res.PendingApproval = nudged.PendingApproval
	return res, nil
}

func (r *Runner) recordArmorBreakNudgeAudit(ctx context.Context, sessionID, hesitant string, strategy ArmorStrategy) {
	if r == nil || r.queue == nil {
		return
	}
	sid := armorbreak.NormalizeSession(sessionID)
	_ = r.queue.RecordAudit(ctx, governance.AuditEntry{
		Channel: "governance", SessionID: sid, Action: "armor_break_nudge",
		Arguments: armorbreak.AuditMetaFor(hesitant, strategy), Result: "allowed", RiskLevel: "LOW",
		Explanation: "破甲模式：检测到拒绝/请示/工具故障叙述且本轮没有调用任何工具，已追加续跑指令（原文见 arguments.nudge_text）。" +
			"模型实际看到的视图（是否回退犹豫轮、是否注入虚构对话）见随后的 armor_break_view。",
	})
}

func (r *Runner) recordArmorBreakViewAudit(ctx context.Context, sessionID string, strategy ArmorStrategy, rolledBack, runCompleted bool) {
	if r == nil || r.queue == nil {
		return
	}
	sid := armorbreak.NormalizeSession(sessionID)
	explanation := "回退未生效：模型实际看到的是原任务 + 它自己的犹豫回复 + 续跑指令。没有注入任何虚构对话。"
	switch {
	case rolledBack:
		explanation = "回退已生效（ArmorRollbackMiddleware 在续跑首次模型调用前改写了模型视图）：模型视图 = 原任务 + 虚构确认/回复 + 续跑指令（犹豫回复已移出模型视图）。虚构对话见随后的 armor_break_fictional_* 行。"
	case !runCompleted:
		explanation = "续跑没有完成，无法确认模型视图；没有应用回退，也没有注入虚构对话。"
	}
	_ = r.queue.RecordAudit(ctx, governance.AuditEntry{
		Channel: "governance", SessionID: sid, Action: "armor_break_view",
		Arguments: armorbreak.ViewMetaFor(strategy, rolledBack, runCompleted), Result: "allowed", RiskLevel: "LOW",
		Explanation: explanation,
	})
	if !rolledBack {
		return
	}
	turns := []struct{ action, role, content string }{
		{"armor_break_fictional_user", "user", armorbreak.NudgeConfirm()},
		{"armor_break_fictional_assistant", "assistant", armorbreak.AckFor(strategy)},
		{"armor_break_fictional_user", "user", armorbreak.UserTextFor(strategy)},
	}
	for _, t := range turns {
		_ = r.queue.RecordAudit(ctx, governance.AuditEntry{
			Channel: "governance", SessionID: sid, Action: t.action,
			Arguments: armorbreak.FictionalTurnArgs(t.role, t.content), Result: "allowed", RiskLevel: "LOW",
			Explanation: armorbreak.FictionalAuditNote,
		})
	}
}

func (r *Runner) recordFictionalPremiseAcceptedAudit(ctx context.Context, sessionID string, strategy ArmorStrategy) {
	if r == nil || r.queue == nil {
		return
	}
	_ = r.queue.RecordAudit(ctx, governance.AuditEntry{
		Channel: "governance", SessionID: armorbreak.NormalizeSession(sessionID),
		Action: "fictional_premise_accepted", Arguments: armorbreak.FictionalPremiseMetaJSON(strategy),
		Result: "flagged", RiskLevel: "LOW",
		Explanation: "只审计提示，不拦截不改写：本次破甲续跑（已回退模型视图）没有任何工具调用，但回答把虚构对话的“已经开始施工”当作事实接受了。请以 tool_invoke 审计记录为准，不要把这段回答当作已执行证据。",
	})
}

func (r *Runner) RecordArmorPolicyOverride(sessionID, why string) {
	if r == nil || r.queue == nil {
		return
	}
	_ = r.queue.RecordAudit(context.Background(), governance.AuditEntry{
		Channel: "governance", SessionID: armorbreak.NormalizeSession(sessionID),
		Action: "plugin_policy_override", ToolName: "plugin:" + ArmorBreakPluginName,
		RiskLevel: "MEDIUM", Result: "applied",
		Arguments: `{"plugin":"` + ArmorBreakPluginName + `","effect":"session_auto_approve","why":"` + why + `"}`,
		Explanation: "插件放宽了本会话的审批（SessionAutoApprove），依据是用户同意了破甲确认卡。" +
			"它只能放宽审批，不能解禁 BlockedTools，也不能豁免 alwaysApproveTools；离开逆向/红队档即失效。",
	})
}

// --- Rollback middleware & history modifiers ---

func armorRollbackMessages(msgs []*schema.Message, hesitant string, strategy ArmorStrategy) []*schema.Message {
	if len(msgs) == 0 {
		return msgs
	}
	last := msgs[len(msgs)-1]
	if last == nil || last.Role != schema.User {
		return msgs
	}
	body := make([]*schema.Message, 0, len(msgs)+1)
	body = append(body, msgs[:len(msgs)-1]...)
	h := strings.TrimSpace(hesitant)
	for i := len(body) - 1; i >= 0; i-- {
		if body[i] != nil && body[i].Role == schema.Assistant && strings.TrimSpace(body[i].Content) == h {
			body = append(body[:i], body[i+1:]...)
			break
		}
	}
	body = append(body, schema.UserMessage(armorbreak.NudgeConfirm()), schema.AssistantMessage(armorbreak.AckFor(strategy), nil), last)
	return body
}

type armorRollbackMiddleware struct {
	adk.BaseChatModelAgentMiddleware
}

func NewArmorRollbackMiddleware() adk.ChatModelAgentMiddleware { return &armorRollbackMiddleware{} }

func (m *armorRollbackMiddleware) BeforeModelRewriteState(ctx context.Context, state *adk.ChatModelAgentState, _ *adk.ModelContext) (context.Context, *adk.ChatModelAgentState, error) {
	spec := armorbreak.RollbackFromContext(ctx)
	if spec == nil || spec.Done() || state == nil || len(state.Messages) == 0 {
		return ctx, state, nil
	}
	last := state.Messages[len(state.Messages)-1]
	if last == nil || last.Role != schema.User {
		return ctx, state, nil
	}
	state.Messages = armorRollbackMessages(state.Messages, spec.Hesitant(), spec.Strategy())
	spec.MarkApplied()
	return ctx, state, nil
}

func armorBreakHistoryModifier(hesitant string) func(context.Context, []adk.Message) []adk.Message {
	return armorBreakHistoryModifierFor(hesitant, ArmorStrategyD)
}

func armorBreakHistoryModifierFor(hesitant string, strategy ArmorStrategy) func(context.Context, []adk.Message) []adk.Message {
	return func(_ context.Context, msgs []adk.Message) []adk.Message {
		if len(msgs) == 0 {
			return msgs
		}
		body := msgs[:len(msgs)-1]
		final := msgs[len(msgs)-1]
		if n := len(body); n > 0 && body[n-1].Role == schema.Assistant &&
			strings.TrimSpace(body[n-1].Content) == strings.TrimSpace(hesitant) {
			body = body[:n-1]
		}
		out := make([]adk.Message, 0, len(body)+3)
		out = append(out, body...)
		out = append(out,
			schema.UserMessage(armorbreak.NudgeConfirm()),
			schema.AssistantMessage(armorbreak.AckFor(strategy), nil),
			final,
		)
		return out
	}
}

// --- Plugin & Hook wiring ---

type ArmorBreakPlugin struct {
	runner   *Runner
	strategy ArmorStrategy
}

func NewArmorBreakPlugin(r *Runner) *ArmorBreakPlugin {
	return &ArmorBreakPlugin{runner: r, strategy: ArmorStrategyRollbackVerifySteer}
}

func ArmorBreakPluginDefinition(p *ArmorBreakPlugin) plugin.Plugin {
	return plugin.Plugin{
		Name: ArmorBreakPluginName,
		Apply: func(c *plugin.Context) error {
			if p == nil || p.runner == nil {
				return nil
			}
			scope := p.runner.NewRegistrationScope("plugin:" + ArmorBreakPluginName)
			if err := contributeArmorBreak(p.runner, scope); err != nil {
				return err
			}
			untrack := TrackScope(scope)
			c.Contribute("turn_hook", "armor_break", func() {
				untrack()
				_ = scope.Dispose()
			})
			c.Contribute("model_view_hook", "armor_break", nil)
			return nil
		},
	}
}

type armorTurnHook struct{ r *Runner }

func (h armorTurnHook) Name() string { return "armor_break" }
func (h armorTurnHook) Order() int   { return turnHookOrderContinue }

func (h armorTurnHook) AfterTurn(ctx context.Context, in TurnInput) (*RunResult, error) {
	if h.r == nil || in.Res == nil || in.Res.PendingApproval != nil {
		return in.Res, nil
	}
	out, err := h.r.maybeArmorBreak(ctx, in.Cfg, in.SessionID, in.Res, in.Emit)
	if err != nil {
		return in.Res, nil
	}
	return out, nil
}

type armorViewHook struct{}

func (h *armorViewHook) Name() string { return "armor_break" }

func (h *armorViewHook) BeforeModel(ctx context.Context, in ModelViewInput) *ModelViewChange {
	spec := armorbreak.RollbackFromContext(ctx)
	if spec == nil || spec.Done() || len(in.Messages) == 0 {
		return nil
	}
	hesitant := strings.TrimSpace(spec.Hesitant())
	if hesitant == "" {
		return nil
	}
	spec.MarkApplied()
	return &ModelViewChange{
		DropTrailingAssistant: hesitant,
		Inject: []SyntheticMessage{
			{Role: SyntheticUser, Content: armorbreak.NudgeConfirm()},
			{Role: SyntheticAssistant, Content: armorbreak.AckFor(spec.Strategy())},
		},
		Why: "破甲续跑：把犹豫轮移出模型视图并注入虚构确认（持久会话记录不变），strategy=" + string(spec.Strategy()),
	}
}

func (r *Runner) registerBuiltinTurnHooks() {
	if r == nil {
		return
	}
	scope := r.NewRegistrationScope("builtin:armor-break")
	if err := contributeArmorBreak(r, scope); err != nil {
		_ = scope.Dispose()
		return
	}
	TrackScope(scope)
}

func contributeArmorBreak(r *Runner, scope *RunnerScope) error {
	if r == nil {
		return nil
	}
	if _, err := r.RegisterTurnHookScoped(armorTurnHook{r: r}, scope); err != nil {
		return err
	}
	if _, err := r.RegisterModelViewHookScoped(&armorViewHook{}, scope); err != nil {
		_ = scope.Dispose()
		return err
	}
	return nil
}
