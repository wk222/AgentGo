package proactive

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDiscoverDeterministic_And_DiscoverWithModel(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	ws := WorldState{
		ActiveApp:           "Code.exe",
		ActiveWindow:        "terminal",
		PreviousApp:         "chrome.exe",
		PreviousWindow:      "Docs",
		AppSwitches5m:       7,
		WorkspaceBranch:     "main",
		WorkspaceDirtyCount: 8,
	}
	diff := StateDiff{
		Significant:      true,
		ErrorAppeared:    "panic: runtime error",
		WorkspaceBurst:   true,
		RapidSwitching:   true,
		ReturnedFromIdle: true,
	}
	um := UserModel{
		Propositions: []UserProposition{
			{ID: "up-1", Category: "goal", Statement: "修复工作区测试并发布版本", Confidence: 0.85},
		},
	}

	det := DiscoverDeterministic(ws, diff, um, now)
	if len(det) != 4 {
		t.Fatalf("expected 4 deterministic tasks, got %d: %+v", len(det), det)
	}
	hasAuto := false
	for _, d := range det {
		if d.ActionKind == "autonomous" && d.Category == "workspace_check" {
			hasAuto = true
		}
	}
	if !hasAuto {
		t.Fatalf("expected autonomous workspace_check task in %+v", det)
	}

	fakeLLM := func(ctx context.Context, system, user string) (string, error) {
		return "```json\n" + `{
			"user_updates": [{"category":"goal","statement":"正在收尾发布前自测","confidence":0.8}],
			"tasks": [{"task":"整理本次分支改动摘要与回归清单","action_kind":"autonomous","execution_prompt":"检查 git diff 并输出测试清单","evidence":["world:workspace"],"can":0.9,"want":0.85,"benefit_secs":240,"interrupt":1,"risk":"low","reversible":true,"ttl_minutes":45}]
		}` + "\n```", nil
	}
	llmTasks, updates, err := DiscoverWithModel(context.Background(), fakeLLM, "branch main dirty", diff, "goal: test", []string{"mem1"}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(updates) != 1 || len(llmTasks) != 1 {
		t.Fatalf("unexpected llm discovery output: updates=%+v tasks=%+v", updates, llmTasks)
	}
	if llmTasks[0].ActionKind != "autonomous" || llmTasks[0].ExpiresAt <= now.Unix() {
		t.Fatalf("unexpected llm task fields: %+v", llmTasks[0])
	}
}

func TestAttachCatalogBindings(t *testing.T) {
	tasks := []DiscoveredTask{
		{Candidate: Candidate{Key: "k1", Task: "报错排查"}, Category: "error_help", ExecutionPrompt: "fix panic"},
		{Candidate: Candidate{Key: "k2", Task: "分支核对"}, Category: "workspace_check", ExecutionPrompt: "check git"},
		{Candidate: Candidate{Key: "k3", Task: "已有绑定"}, Category: "error_help", ActionBinding: "open_app", ActionTarget: "existing-app"},
	}
	cat := CapabilityCatalog{
		Experts:   []CapabilityItem{{ID: "bug-hunter", Name: "Bug Hunter", Description: "排查异常"}},
		Workflows: []CapabilityItem{{ID: "wf-check", Name: "工作区每日巡检", Description: "运行测试检查"}},
	}
	bound := AttachCatalogBindings(tasks, cat)
	if bound[0].ActionBinding != "spawn_expert" || bound[0].ActionTarget != "bug-hunter" {
		t.Fatalf("expected error_help bound to bug-hunter expert, got %+v", bound[0])
	}
	if bound[1].ActionBinding != "run_workflow" || bound[1].ActionTarget != "wf-check" {
		t.Fatalf("expected workspace_check bound to wf-check workflow, got %+v", bound[1])
	}
	if bound[2].ActionBinding != "open_app" || bound[2].ActionTarget != "existing-app" {
		t.Fatalf("expected existing binding preserved, got %+v", bound[2])
	}
}

func TestDiscoverWithCatalog_IncludesExtensionPacks(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	var seenUserPrompt string
	fakeLLM := func(ctx context.Context, system, user string) (string, error) {
		seenUserPrompt = user
		return `{"tasks":[]}`, nil
	}
	cat := CapabilityCatalog{
		Extensions: []CapabilityItem{{ID: "git-release-kit", Name: "Git 发版套件", Description: "生成变更日志与发版准备"}},
	}
	_, _, err := DiscoverWithCatalog(context.Background(), fakeLLM, "branch main", StateDiff{Significant: true}, "goal", nil, nil, cat, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(seenUserPrompt, "[扩展包 extension:git-release-kit]") {
		t.Fatalf("expected extension pack in discovery prompt, got:\n%s", seenUserPrompt)
	}
}

func TestMatchExtensionRules(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	rules := []ExtensionProactiveRule{
		{
			ID:            "ops-error-triage",
			PackID:        "proactive-ops-squad",
			SignalKind:    "error",
			Task:          "运行每日健康巡检与异常分诊工作流",
			ActionKind:    "suggest",
			ActionBinding: "run_workflow",
			ActionTarget:  "wf-proactive-daily-health",
		},
		{
			ID:         "only-panic",
			PackID:     "proactive-ops-squad",
			SignalKind: "error",
			Match:      "panic",
			Task:       "Only match panic",
		},
	}
	ws := WorldState{ActiveApp: "Code.exe", ActiveWindow: "agentgo"}
	diff := StateDiff{Significant: true, ErrorAppeared: "exit status 2: unit test failed"}
	got := MatchExtensionRules(ws, diff, rules, now)
	if len(got) != 1 || got[0].ActionTarget != "wf-proactive-daily-health" {
		t.Fatalf("expected ops-error-triage matched, got %+v", got)
	}
}
