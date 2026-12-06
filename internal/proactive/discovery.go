package proactive

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// CapabilityItem describes one callable Workflow, Expert, or Micro-App exposed to Task Discovery.
type CapabilityItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// CapabilityCatalog provides the agent's registered automation & UI capabilities during discovery.
type CapabilityCatalog struct {
	Workflows  []CapabilityItem `json:"workflows,omitempty"`
	Experts    []CapabilityItem `json:"experts,omitempty"`
	Apps       []CapabilityItem `json:"apps,omitempty"`
	Extensions []CapabilityItem `json:"extensions,omitempty"`
}

// ExtensionProactiveRule lets an installed Extension Pack subscribe to proactive world state
// diffs or error signals and emit structured DiscoveredTasks without editing Go code.
type ExtensionProactiveRule struct {
	ID              string `json:"id"`
	PackID          string `json:"pack_id,omitempty"`
	SignalKind      string `json:"signal_kind,omitempty"` // "" | "error" | "hook_blocked" | "terminal_exit" | "workflow_error" | "workspace_burst" | "idle_return"
	Match           string `json:"match,omitempty"`       // case-insensitive substring match against diff/error/window context
	Task            string `json:"task"`
	ActionKind      string `json:"action_kind,omitempty"`    // suggest | prepare | autonomous
	ActionBinding   string `json:"action_binding,omitempty"` // "" | run_workflow | spawn_expert | open_app
	ActionTarget    string `json:"action_target,omitempty"`
	ExecutionPrompt string `json:"execution_prompt,omitempty"`
}

// MatchExtensionRules evaluates dynamically loaded extension proactive rules against current
// WorldState + StateDiff and returns high-precision DiscoveredTask candidates.
func MatchExtensionRules(world WorldState, diff StateDiff, rules []ExtensionProactiveRule, now time.Time) []DiscoveredTask {
	if len(rules) == 0 {
		return nil
	}
	ts := now.Unix()
	reasonsText := strings.Join(diff.Reasons, "\n")
	haystack := strings.ToLower(strings.TrimSpace(strings.Join([]string{
		diff.ErrorAppeared,
		reasonsText,
		world.ActiveApp,
		world.ActiveWindow,
		world.WorkspaceBranch,
	}, "\n")))

	var out []DiscoveredTask
	for _, r := range rules {
		id := strings.TrimSpace(r.ID)
		taskTitle := strings.TrimSpace(r.Task)
		if id == "" || taskTitle == "" {
			continue
		}
		sig := strings.ToLower(strings.TrimSpace(r.SignalKind))
		matchedSignal := false
		switch sig {
		case "":
			matchedSignal = strings.TrimSpace(r.Match) != "" && (diff.Significant || diff.ErrorAppeared != "")
		case "error":
			matchedSignal = strings.TrimSpace(diff.ErrorAppeared) != ""
		case "hook_blocked", "terminal_exit", "workflow_error":
			matchedSignal = strings.TrimSpace(diff.ErrorAppeared) != "" || strings.Contains(strings.ToLower(reasonsText), sig)
		case "workspace_burst":
			matchedSignal = diff.WorkspaceBurst
		case "idle_return":
			matchedSignal = diff.ReturnedFromIdle
		default:
			matchedSignal = strings.Contains(haystack, sig)
		}
		if !matchedSignal {
			continue
		}
		needle := strings.ToLower(strings.TrimSpace(r.Match))
		if needle != "" && !strings.Contains(haystack, needle) {
			continue
		}

		kind := strings.ToLower(strings.TrimSpace(r.ActionKind))
		switch kind {
		case "autonomous", "prepare", "suggest":
		default:
			kind = "suggest"
		}
		packID := nonEmpty(r.PackID, "extpack")
		prompt := strings.TrimSpace(r.ExecutionPrompt)
		if prompt == "" {
			prompt = taskTitle
			if diff.ErrorAppeared != "" {
				prompt += "\n关联上下文：" + truncate(oneLine(diff.ErrorAppeared), 240)
			}
		}
		out = append(out, DiscoveredTask{
			Candidate: Candidate{
				Key:         fmt.Sprintf("extrule|%s|%s|%d", packID, id, ts/900),
				At:          ts,
				Task:        taskTitle,
				Evidence:    []string{"extpack:" + packID + ":" + id},
				Can:         0.84,
				Want:        0.78,
				BenefitSecs: 180,
				Cost:        Cost{Interrupt: 2, ReviewSecs: 15, Risk: RiskLow},
				Reversible:  true,
			},
			ActionKind:      kind,
			Category:        "state_task",
			ActionBinding:   strings.TrimSpace(r.ActionBinding),
			ActionTarget:    strings.TrimSpace(r.ActionTarget),
			ExecutionPrompt: prompt,
			ExpiresAt:       ts + 60*60,
			SourceState:     "extpack:" + packID,
		})
	}
	return out
}

// DiscoveredTask represents a latent task synthesized from WorldState + StateDiff + UserModel
// before intervention policy decides Silence vs Recommend vs Autonomous Execution.
type DiscoveredTask struct {
	Candidate
	ActionKind      string   `json:"action_kind"` // suggest | prepare | autonomous
	Category        string   `json:"category"`    // error_help | workspace_check | context_synthesis | goal_followup | state_task | habit_promote
	ExecutionPrompt string   `json:"execution_prompt,omitempty"`
	ActionBinding   string   `json:"action_binding,omitempty"` // "" | run_workflow | spawn_expert | open_app | habit_promote
	ActionTarget    string   `json:"action_target,omitempty"`  // workflow ID / expert ID / app name
	ActionInput     string   `json:"action_input,omitempty"`
	ExpiresAt       int64    `json:"expires_at,omitempty"`
	TargetPropIDs   []string `json:"target_prop_ids,omitempty"`
	SourceState     string   `json:"source_state,omitempty"`
}

// DiscoverDeterministic discovers high-precision tasks directly from StateDiff without LLM calls.
func DiscoverDeterministic(world WorldState, diff StateDiff, user UserModel, now time.Time) []DiscoveredTask {
	ts := now.Unix()
	var propIDs []string
	var goalStmt string
	for _, p := range user.Propositions {
		if p.Category == "goal" && goalStmt == "" && p.Confidence >= 0.45 {
			goalStmt = p.Statement
			propIDs = append(propIDs, p.ID)
		}
		if len(propIDs) >= 3 {
			break
		}
	}

	var out []DiscoveredTask

	if diff.ErrorAppeared != "" {
		errLine := truncate(oneLine(diff.ErrorAppeared), 90)
		out = append(out, DiscoveredTask{
			Candidate: Candidate{
				Key:         "err|" + strings.ToLower(truncate(errLine, 60)),
				At:          ts,
				Task:        "检测到异常：「" + errLine + "」，是否为你定位原因并给出修复方案？",
				Evidence:    []string{"world:error:" + truncate(errLine, 40)},
				Can:         0.86,
				Want:        0.74,
				BenefitSecs: 240,
				Cost:        Cost{Interrupt: 2, ReviewSecs: 15, Risk: RiskLow},
				Reversible:  true,
			},
			ActionKind:      "suggest",
			Category:        "error_help",
			ExecutionPrompt: "结合当前工作区上下文，分析最近出现的新报错并提出最小修复方案：\n" + diff.ErrorAppeared,
			ExpiresAt:       ts + 20*60,
			TargetPropIDs:   propIDs,
			SourceState:     nonEmpty(world.ActiveApp, "workspace"),
		})
	}

	if diff.WorkspaceBurst {
		branch := nonEmpty(world.WorkspaceBranch, "当前分支")
		out = append(out, DiscoveredTask{
			Candidate: Candidate{
				Key:         fmt.Sprintf("wsburst|%s|%d", branch, world.WorkspaceDirtyCount/5),
				At:          ts,
				Task:        fmt.Sprintf("分支 %s 已有 %d 个未提交文件，整理变更摘要与测试核对", branch, world.WorkspaceDirtyCount),
				Evidence:    []string{"world:workspace_burst"},
				Can:         0.92,
				Want:        0.84,
				BenefitSecs: 300,
				Cost:        Cost{Interrupt: 1, ReviewSecs: 15, Risk: RiskLow},
				Reversible:  true,
			},
			ActionKind:      "autonomous",
			Category:        "workspace_check",
			ExecutionPrompt: fmt.Sprintf("对当前分支 %s 的 %d 个未提交修改做只读变更归纳与风险提示。", branch, world.WorkspaceDirtyCount),
			ExpiresAt:       ts + 60*60,
			TargetPropIDs:   propIDs,
			SourceState:     branch,
		})
	}

	if diff.RapidSwitching {
		out = append(out, DiscoveredTask{
			Candidate: Candidate{
				Key:         fmt.Sprintf("switch|%d", ts/900),
				At:          ts,
				Task:        fmt.Sprintf("你在过去 5 分钟切换窗口 %d 次（%s ↔ %s），需要帮你汇总当前上下文和下一步清单吗？", world.AppSwitches5m, nonEmpty(world.PreviousApp, "前窗口"), nonEmpty(world.ActiveApp, "当前窗口")),
				Evidence:    []string{"world:rapid_switching"},
				Can:         0.85,
				Want:        0.58,
				BenefitSecs: 180,
				Cost:        Cost{Interrupt: 2, ReviewSecs: 10, Risk: RiskLow},
				Reversible:  true,
			},
			ActionKind:      "suggest",
			Category:        "context_synthesis",
			ExecutionPrompt: fmt.Sprintf("结合近期窗口轨迹（%s → %s）和工作区状态，梳理当前待办与下一步建议。", world.PreviousWindow, world.ActiveWindow),
			ExpiresAt:       ts + 15*60,
			TargetPropIDs:   propIDs,
			SourceState:     world.ActiveApp,
		})
	}

	if diff.ReturnedFromIdle && goalStmt != "" {
		out = append(out, DiscoveredTask{
			Candidate: Candidate{
				Key:         "return|" + truncate(goalStmt, 40),
				At:          ts,
				Task:        "欢迎回来，上次聚焦目标：「" + truncate(goalStmt, 60) + "」，是否继续衔接处理？",
				Evidence:    []string{"world:idle_return", "user_model:goal"},
				Can:         0.88,
				Want:        0.68,
				BenefitSecs: 200,
				Cost:        Cost{Interrupt: 1, ReviewSecs: 10, Risk: RiskLow},
				Reversible:  true,
			},
			ActionKind:      "suggest",
			Category:        "goal_followup",
			ExecutionPrompt: "衔接用户此前关注的目标，列出当前状态与下一步可执行方案：\n" + goalStmt,
			ExpiresAt:       ts + 30*60,
			TargetPropIDs:   propIDs,
			SourceState:     "idle_return",
		})
	}

	return out
}

const discoverySystemPrompt = `你是一个主动式桌面智能体的 Task Discovery 与 User Model 推理模块。
输入是当前的环境状态（World State）、刚刚发生的显著变化（State Diff）、已推断的用户画像（User Model）和相关长期记忆，而不是用户的显式指令。

职责：
1. 判断状态变化是否暴露出“用户尚未开口但极可能有帮助”的具体潜在任务（tasks）。
2. 如从当前上下文能明确更新用户目标、习惯或进度偏好，输出简短的 user_updates（仅当证据明确时输出）。
3. 严禁臆造；如果没有高价值任务，请输出 {"user_updates":[],"tasks":[]}。
4. 对可逆、低风险、无副作用的只读分析任务可标记 action_kind="autonomous" 或 "prepare"，其余写 "suggest"。
5. 若候选任务可直接调用「可直接调用的能力目录」中的工作流、专家或微应用，请填写 action_binding（run_workflow | spawn_expert | open_app | start_durable_task）、action_target（对应 ID/名称）及 action_input（可选输入）；其中耗时多步后台目标可用 start_durable_task。

只输出 JSON：
{"user_updates":[{"category":"goal|habit|preference|knowledge|progress","statement":"简短陈述","confidence":0.7}],"tasks":[{"task":"一句话说明做什么","action_kind":"suggest|prepare|autonomous","action_binding":"run_workflow|spawn_expert|open_app|start_durable_task|","action_target":"可选目标ID","action_input":"可选输入","execution_prompt":"若执行的具体指令","evidence":["world:..."],"can":0.85,"want":0.7,"benefit_secs":180,"interrupt":2,"risk":"low|mid|high","reversible":true,"ttl_minutes":30}]}`

type discoveryModelPayload struct {
	UserUpdates []struct {
		Category   string    `json:"category"`
		Statement  string    `json:"statement"`
		Confidence flexFloat `json:"confidence"`
	} `json:"user_updates"`
	Tasks []struct {
		Task            string    `json:"task"`
		ActionKind      string    `json:"action_kind"`
		ActionBinding   string    `json:"action_binding"`
		ActionTarget    string    `json:"action_target"`
		ActionInput     string    `json:"action_input"`
		ExecutionPrompt string    `json:"execution_prompt"`
		Evidence        []string  `json:"evidence"`
		Can             flexFloat `json:"can"`
		Want            flexFloat `json:"want"`
		BenefitSecs     flexFloat `json:"benefit_secs"`
		Interrupt       flexFloat `json:"interrupt"`
		Risk            string    `json:"risk"`
		Reversible      flexBool  `json:"reversible"`
		TTLMinutes      flexFloat `json:"ttl_minutes"`
	} `json:"tasks"`
}

// DiscoverWithModel runs one LLM Task Discovery pass from current World State + User Model.
func DiscoverWithModel(
	ctx context.Context,
	complete Completer,
	worldSummary string,
	diff StateDiff,
	userSummary string,
	memorySnippets []string,
	existing []string,
	now time.Time,
) ([]DiscoveredTask, []UserProposition, error) {
	return DiscoverWithCatalog(ctx, complete, worldSummary, diff, userSummary, memorySnippets, existing, CapabilityCatalog{}, now)
}

// DiscoverWithCatalog runs LLM Task Discovery with access to registered Workflows, Experts, and Micro-Apps.
func DiscoverWithCatalog(
	ctx context.Context,
	complete Completer,
	worldSummary string,
	diff StateDiff,
	userSummary string,
	memorySnippets []string,
	existing []string,
	catalog CapabilityCatalog,
	now time.Time,
) ([]DiscoveredTask, []UserProposition, error) {
	if complete == nil {
		return nil, nil, fmt.Errorf("proactive discovery: no completer")
	}

	var ub strings.Builder
	ub.WriteString("## 当前 World State\n")
	ub.WriteString(worldSummary)
	if len(diff.Reasons) > 0 {
		ub.WriteString("\n## 刚刚发生的状态变化 (State Diff)\n- " + strings.Join(diff.Reasons, "\n- ") + "\n")
	}
	ub.WriteString("\n## 当前 User Model\n")
	ub.WriteString(userSummary)
	if len(memorySnippets) > 0 {
		ub.WriteString("\n## 相关历史记忆\n")
		for _, m := range memorySnippets {
			ub.WriteString("- " + truncate(oneLine(m), 140) + "\n")
		}
	}
	if len(catalog.Workflows) > 0 || len(catalog.Experts) > 0 || len(catalog.Apps) > 0 || len(catalog.Extensions) > 0 {
		ub.WriteString("\n## 可直接调用的能力目录\n")
		for _, wf := range catalog.Workflows {
			fmt.Fprintf(&ub, "- [工作流 workflow:%s] %s：%s\n", wf.ID, wf.Name, truncate(oneLine(wf.Description), 80))
		}
		for _, ex := range catalog.Experts {
			fmt.Fprintf(&ub, "- [专家 expert:%s] %s：%s\n", ex.ID, ex.Name, truncate(oneLine(ex.Description), 80))
		}
		for _, ap := range catalog.Apps {
			fmt.Fprintf(&ub, "- [微应用 app:%s] %s：%s\n", ap.ID, ap.Name, truncate(oneLine(ap.Description), 80))
		}
		for _, ext := range catalog.Extensions {
			fmt.Fprintf(&ub, "- [扩展包 extension:%s] %s：%s\n", ext.ID, ext.Name, truncate(oneLine(ext.Description), 80))
		}
	}
	if len(existing) > 0 {
		ub.WriteString("\n## 已经存在或近期提过的任务（不要重复）\n")
		for _, e := range existing {
			ub.WriteString("- " + truncate(oneLine(e), 120) + "\n")
		}
	}

	raw, err := complete(ctx, discoverySystemPrompt, ub.String())
	if err != nil {
		return nil, nil, err
	}

	raw = strings.TrimSpace(raw)
	i, j := strings.Index(raw, "{"), strings.LastIndex(raw, "}")
	if i < 0 || j <= i {
		return nil, nil, nil
	}
	var parsed discoveryModelPayload
	if err := json.Unmarshal([]byte(raw[i:j+1]), &parsed); err != nil {
		return nil, nil, nil
	}

	ts := now.Unix()
	var props []UserProposition
	for _, u := range parsed.UserUpdates {
		stmt := truncate(oneLine(u.Statement), 140)
		if stmt == "" {
			continue
		}
		props = append(props, UserProposition{
			Category:   normalizePropCategory(u.Category),
			Statement:  stmt,
			Confidence: clamp(u.Confidence, 0.2, 0.95, 0.6),
			Evidence:   []string{"discovery:llm"},
		})
	}

	seen := append([]string(nil), existing...)
	var tasks []DiscoveredTask
	for _, rt := range parsed.Tasks {
		task := truncate(oneLine(rt.Task), 160)
		if task == "" || repeats(task, seen, 0.85) || len(rt.Evidence) == 0 {
			continue
		}
		ak := strings.ToLower(strings.TrimSpace(rt.ActionKind))
		if ak != "suggest" && ak != "prepare" && ak != "autonomous" {
			ak = "suggest"
		}
		risk := strings.ToLower(strings.TrimSpace(rt.Risk))
		if risk != RiskLow && risk != RiskMid && risk != RiskHigh {
			risk = RiskMid
		}
		ttlMin := clamp(rt.TTLMinutes, 5, 24*60, 30)
		binding := strings.ToLower(strings.TrimSpace(rt.ActionBinding))
		if binding != "run_workflow" && binding != "spawn_expert" && binding != "open_app" && binding != "start_durable_task" {
			binding = ""
		}
		target := strings.TrimSpace(rt.ActionTarget)
		if target == "" && binding != "start_durable_task" {
			binding = ""
		}
		tasks = append(tasks, DiscoveredTask{
			Candidate: Candidate{
				At:          ts,
				Task:        task,
				Evidence:    append([]string(nil), rt.Evidence...),
				Can:         clamp(rt.Can, 0, 1, 0.5),
				Want:        clamp(rt.Want, 0, 1, 0.4),
				BenefitSecs: clamp(rt.BenefitSecs, 0, 3600, 120),
				Cost: Cost{
					Interrupt:  int(math.Round(clamp(rt.Interrupt, 1, 5, 2))),
					ReviewSecs: 10,
					Risk:       risk,
				},
				Reversible: rt.Reversible.ok && rt.Reversible.v,
			},
			ActionKind:      ak,
			Category:        "state_task",
			ExecutionPrompt: strings.TrimSpace(rt.ExecutionPrompt),
			ActionBinding:   binding,
			ActionTarget:    target,
			ActionInput:     strings.TrimSpace(rt.ActionInput),
			ExpiresAt:       ts + int64(ttlMin*60),
			SourceState:     "llm_discovery",
		})
		seen = append(seen, task)
		if len(tasks) >= 3 {
			break
		}
	}

	return tasks, props, nil
}

// AttachCatalogBindings enriches deterministic tasks that lack an explicit binding
// with matching Experts or Workflows from the live CapabilityCatalog.
func AttachCatalogBindings(tasks []DiscoveredTask, catalog CapabilityCatalog) []DiscoveredTask {
	if len(tasks) == 0 {
		return tasks
	}
	out := make([]DiscoveredTask, len(tasks))
	copy(out, tasks)

	findExpert := func() (CapabilityItem, bool) {
		for _, ex := range catalog.Experts {
			idLow := strings.ToLower(strings.TrimSpace(ex.ID))
			hay := strings.ToLower(ex.ID + " " + ex.Name + " " + ex.Description)
			if idLow == "bug-hunter" || idLow == "code-reviewer" ||
				strings.Contains(hay, "debug") || strings.Contains(hay, "排查") || strings.Contains(hay, "审查") {
				return ex, true
			}
		}
		return CapabilityItem{}, false
	}

	findWorkflow := func() (CapabilityItem, bool) {
		for _, wf := range catalog.Workflows {
			hay := strings.ToLower(wf.ID + " " + wf.Name + " " + wf.Description)
			if strings.Contains(hay, "巡检") || strings.Contains(hay, "测试") ||
				strings.Contains(hay, "检查") || strings.Contains(hay, "review") {
				return wf, true
			}
		}
		return CapabilityItem{}, false
	}

	for i := range out {
		if out[i].ActionBinding != "" {
			continue
		}
		switch out[i].Category {
		case "error_help":
			if ex, ok := findExpert(); ok {
				out[i].ActionBinding = "spawn_expert"
				out[i].ActionTarget = ex.ID
				out[i].ActionInput = out[i].ExecutionPrompt
			}
		case "workspace_check":
			if wf, ok := findWorkflow(); ok {
				out[i].ActionBinding = "run_workflow"
				out[i].ActionTarget = wf.ID
				out[i].ActionInput = out[i].ExecutionPrompt
			}
		}
	}
	return out
}
