package governance

import (
	"strings"
	"sync"
)

// Process apps are programs the agent calls, and some of what they do cannot be taken back: a report sent
// to a WeChat group stays sent. The tools that reach them (invoke_inner_app, invoke_app_capability) are
// the same tools that call a workflow or a UI, and a policy that looks only at the tool name cannot tell
// the two apart. This stage reads what the app declared about the action being called and asks a person
// before one that changes something, and only then.
//
// What an app declared lives in the apps package, which this package must not import; the runtime
// installs lookups instead (SetAppFacts), the same way plugin tools install their traits.

const (
	invokeInnerAppTool      = "invoke_inner_app"
	invokeAppCapabilityTool = "invoke_app_capability"

	// StartProcessAppTool starts the program of a process app. It runs code that is on disk, so it is held for
	// approval in every mode, like a shell.
	StartProcessAppTool = "start_process_app"
	// VerifyProcessAppTool checks a running process app. It previews the app's changing actions with their own
	// examples, which is only safe if the app keeps its promise that a preview changes nothing.
	VerifyProcessAppTool = "verify_process_app"
)

// AppActionFacts is what an app declared about the consequences of one action.
type AppActionFacts struct {
	Mutating    bool
	Risk        RiskLevel
	Description string
	DryRunParam string
}

// AppStartFacts is what a person needs to see before agreeing to run an app's program.
type AppStartFacts struct {
	CommandLine string
	Dir         string
	EnvNames    []string
}

// AppFacts is where the policy learns what an app declared. Any member may be nil, which makes the part of
// the policy that needs it say nothing.
type AppFacts struct {
	// Action reports the declared facts of an action. ok is false when the app or the action is not a
	// declared process action - the built-in info and discover actions, or an app of another kind -
	// which means there is nothing here to ask about.
	Action func(app, action string) (AppActionFacts, bool)
	// Start reports how an app is started; ok is false for an app that cannot be.
	Start func(app string) (AppStartFacts, bool)
	// Previewed lists the changing actions of an app whose declared risk is high or critical: the ones a
	// verification would preview and a person should therefore agree to.
	Previewed func(app string) []string
}

type appFactsHolder struct {
	mu    sync.RWMutex
	facts AppFacts
}

func (h *appFactsHolder) set(f AppFacts) (restore func()) {
	h.mu.Lock()
	prev := h.facts
	h.facts = f
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		h.facts = prev
		h.mu.Unlock()
	}
}

func (h *appFactsHolder) get() AppFacts {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.facts
}

// SetAppFacts installs where the policy learns what an app declared. It returns a function that puts back
// what was there, which is for tests and for a runtime that stops. It writes the process-wide grants; an
// owner uses Grants.SetAppFacts.
func SetAppFacts(f AppFacts) (restore func()) { return defaultGrants.SetAppFacts(f) }

// AppActionStage asks before an action of a process app that changes something.
//
// A read never asks, in any mode: asking before every lookup would teach people to approve without
// reading, which is worse than not asking. A change asks in balanced and strict mode. In open mode, where
// the person has said they do not want to be asked, only an action the app itself calls high or critical
// does - the app's author knows which of its actions cannot be recalled, and "open" means "stop asking
// about the ordinary ones", not "stop asking about the ones that cannot be undone".
type AppActionStage struct{}

func (AppActionStage) Name() string { return "app_action" }

func (AppActionStage) Evaluate(ctx ToolPolicyContext) *ToolControlDecision {
	switch ctx.ToolName {
	case StartProcessAppTool:
		return evaluateAppStart(ctx)
	case VerifyProcessAppTool:
		return evaluateAppVerify(ctx)
	case invokeInnerAppTool, invokeAppCapabilityTool:
	default:
		return nil
	}
	facts := ctx.grants().facts.get()
	if facts.Action == nil {
		return nil
	}
	args := parseToolArgsJSON(ctx.Arguments)
	app, _ := args["app_name"].(string)
	action, _ := args["capability"].(string)
	app, action = strings.TrimSpace(app), strings.TrimSpace(action)
	if app == "" || action == "" {
		return nil
	}
	declared, ok := facts.Action(app, action)
	if !ok || !declared.Mutating {
		return nil
	}
	risk := declared.Risk
	if risk == "" || risk == RiskLow {
		risk = RiskMedium // a change is never low; the declaration may have said so by mistake
	}
	if ctx.Control.ModeFor(surfaceOfIn(ctx.registry(), ctx.ToolName)) == ControlOpen && maxRisk(risk, RiskHigh) != risk {
		return nil
	}
	body, _ := args["payload_json"].(string)
	if body == "" {
		body, _ = args["input"].(string)
	}
	return &ToolControlDecision{
		Allowed: true, Risk: risk, RequiresApproval: true,
		Reason:      describeAppCall(app, action, declared, body),
		ControlTags: []string{"app-action", "app-mutating"},
	}
}

func describeAppCall(app, action string, facts AppActionFacts, body string) string {
	var b strings.Builder
	b.WriteString("调用应用「" + app + "」的动作 " + action)
	if facts.DryRunParam != "" && payloadIsDryRun(body, facts.DryRunParam) {
		b.WriteString("（预演：应用声明预演不会真正执行）")
	} else {
		b.WriteString("，它会改变应用之外的东西，真正执行后可能无法收回")
	}
	b.WriteString("。")
	if d := strings.TrimSpace(facts.Description); d != "" {
		b.WriteString("应用的说明：" + clip(d, 200) + "。")
	}
	if body = strings.TrimSpace(body); body != "" {
		b.WriteString("请求内容：" + clip(body, 300))
	}
	return b.String()
}

// payloadIsDryRun reports whether a request body asks for a preview in the way the app declared.
func payloadIsDryRun(body, param string) bool {
	if strings.TrimSpace(body) == "" || param == "" {
		return false
	}
	v, _ := parseToolArgsJSON(body)[param].(bool)
	return v
}

func appNameArg(ctx ToolPolicyContext) string {
	app, _ := parseToolArgsJSON(ctx.Arguments)["name"].(string)
	return strings.TrimSpace(app)
}

func evaluateAppStart(ctx ToolPolicyContext) *ToolControlDecision {
	facts := ctx.grants().facts.get()
	if facts.Start == nil {
		return nil
	}
	app := appNameArg(ctx)
	started, ok := facts.Start(app)
	if !ok {
		return nil
	}
	reason := "启动应用「" + app + "」的程序：" + started.CommandLine + "（目录 " + started.Dir + "）。这会运行磁盘上的代码。"
	if len(started.EnvNames) > 0 {
		reason += "附加环境变量：" + strings.Join(started.EnvNames, "、") + "。"
	}
	return &ToolControlDecision{
		Allowed: true, Risk: RiskHigh, RequiresApproval: true,
		Reason:      reason,
		ControlTags: []string{"app-start", "host-exec"},
	}
}

func evaluateAppVerify(ctx ToolPolicyContext) *ToolControlDecision {
	facts := ctx.grants().facts.get()
	if facts.Previewed == nil {
		return nil
	}
	app := appNameArg(ctx)
	names := facts.Previewed(app)
	if len(names) == 0 {
		return nil
	}
	return &ToolControlDecision{
		Allowed: true, Risk: RiskMedium, RequiresApproval: true,
		Reason: "验证应用「" + app + "」会用各自的示例请求预演这些高风险动作：" + strings.Join(names, "、") +
			"。预演不应改变任何东西，但这只是应用自己的承诺；刚写好的应用还没有被验证过。",
		ControlTags: []string{"app-verify", "app-preview"},
	}
}

func clip(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}
