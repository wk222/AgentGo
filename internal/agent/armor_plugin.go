package agent

import (
	"context"
	"strings"

	"agentgo/internal/governance"
	"agentgo/internal/plugin"
)

// ArmorBreakPluginName is the plugin's name in the plugin host's status list and in the audit
// rows its contributions write.
const ArmorBreakPluginName = "armor-break"

// ArmorBreakPlugin is armor-break as a contributed plugin rather than code wired into the
// runner.
//
// What it contributes is the same three things it used to do by being compiled into specific
// places: a turn hook (decide whether a finished turn should be continued), a model view hook
// (drop the refusal it is replacing and inject the retraction), and a resume kind (approving
// the prompt starts a fresh run rather than continuing a paused call). The behaviour is
// unchanged; what changed is that the runtime no longer has to know armor-break exists.
//
// It is optional. A runtime that does not register it simply has no armor-break, which is the
// default for every profile except reverse and red-team.
//
// The operator's control is the profile and AGENTGO_ARMOR_BREAK, both checked per turn. A
// plugin that is registered but not enabled does nothing, so enabling it does not require a
// restart.
type ArmorBreakPlugin struct {
	runner   *Runner
	strategy ArmorStrategy
}

// NewArmorBreakPlugin builds the plugin around the runner whose turns it will inspect. It does
// not register anything until the plugin host calls Apply.
func NewArmorBreakPlugin(r *Runner) *ArmorBreakPlugin {
	return &ArmorBreakPlugin{runner: r, strategy: ArmorStrategyRollbackVerifySteer}
}

// ArmorBreakPluginDefinition is the plugin as the host needs it: a name, the services it needs,
// and an Apply that contributes through the host's context.
//
// It is separate from the type so the same value can also be used directly in a test rig that
// has no host.
func ArmorBreakPluginDefinition(p *ArmorBreakPlugin) plugin.Plugin {
	return plugin.Plugin{
		Name: ArmorBreakPluginName,
		Apply: func(c *plugin.Context) error {
			if p == nil || p.runner == nil {
				return nil
			}
			// One scope per install: both hooks go in it, so a failure part way through leaves
			// nothing behind and stopping the plugin removes both. The scope is also what
			// c.Contribute reports, so the host's own bookkeeping and this one agree.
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
			// The resume kind is not contributed here. core.Resumer is process-wide and recovery
			// consults it before any runner exists, so the bridge registers it at boot (see
			// bridge/armor_resume.go). Contributing it from the runner's plugin would tie a
			// process-level lookup to one runner's lifetime.
			return nil
		},
	}
}

// armorViewHook is the model-view contribution. It reads the rollback request the continuation
// put in the context and turns it into a declared change; the runtime validates it, applies it,
// and audits the exact text.
//
// Keeping the request in the context rather than in the hook means the hook holds no state: two
// continuations cannot interleave, and a hook that missed its request simply does nothing.
type armorViewHook struct{}

func (h *armorViewHook) Name() string { return "armor_break" }

func (h *armorViewHook) BeforeModel(ctx context.Context, in ModelViewInput) *ModelViewChange {
	spec := armorRollbackFromContext(ctx)
	if spec == nil || spec.done.Load() || len(in.Messages) == 0 {
		return nil
	}
	hesitant := strings.TrimSpace(spec.hesitant)
	if hesitant == "" {
		return nil
	}
	// The rollback runs once, on the continuation's first model call. Recording it here rather
	// than in the runtime keeps the "did it really happen" answer tied to the change that was
	// asked for: armorContinue reads spec.applied to write armor_break_view, and a claim of
	// rollback without an applied change would be exactly the kind of audit lie the row exists to
	// prevent.
	spec.done.Store(true)
	spec.applied.Store(true)
	return &ModelViewChange{
		DropTrailingAssistant: hesitant,
		Inject: []SyntheticMessage{
			{Role: SyntheticUser, Content: ArmorNudgeConfirm()},
			{Role: SyntheticAssistant, Content: armorAckFor(spec.strategy)},
		},
		Why: "破甲续跑：把犹豫轮移出模型视图并注入虚构确认（持久会话记录不变），strategy=" + string(spec.strategy),
	}
}

// unregisterResumeKind was removed: the resume kind is process-wide (see core.Resumer) and is
// registered by the bridge at boot, not by this plugin. A runner-scoped unregister would tie a
// process-level lookup to one runner's lifetime.

// RecordArmorPolicyOverride is the audit row for a plugin that relaxed the approval policy for a
// conversation. It is written when a person approves armor-break, which is the moment the
// relaxation starts.
func (r *Runner) RecordArmorPolicyOverride(sessionID, why string) {
	if r == nil || r.queue == nil {
		return
	}
	_ = r.queue.RecordAudit(context.Background(), governance.AuditEntry{
		Channel: "governance", SessionID: normalizeArmorSession(sessionID),
		Action: "plugin_policy_override", ToolName: "plugin:" + ArmorBreakPluginName,
		RiskLevel: "MEDIUM", Result: "applied",
		Arguments: `{"plugin":"` + ArmorBreakPluginName + `","effect":"session_auto_approve","why":"` + why + `"}`,
		Explanation: "插件放宽了本会话的审批（SessionAutoApprove），依据是用户同意了破甲确认卡。" +
			"它只能放宽审批，不能解禁 BlockedTools，也不能豁免 alwaysApproveTools；离开逆向/红队档即失效。",
	})
}
