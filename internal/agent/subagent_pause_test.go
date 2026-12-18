package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	_ "modernc.org/sqlite"

	"agentgo/internal/governance"
	"agentgo/internal/interactive"
	"agentgo/internal/tools"
)

var declareMemberToolMaker = sync.OnceFunc(func() {
	tools.Declare(tools.Spec{Name: "create_tool", Source: "member-pause-test", Static: true, Mutating: true, Risk: governance.RiskHigh})
})

type memberToolInput struct {
	ToolName    string `json:"tool_name"`
	Description string `json:"description"`
	Parameters  string `json:"parameters"`
	Code        string `json:"code"`
	EnvVars     string `json:"env_vars"`
}

// memberRig is a runner whose create_tool stops for the person (as governance does) and, once approved, makes the
// tool for real through the registry's own create_tool. The scripted model is the member: it asks for the tool,
// then reports.
type memberRig struct {
	runner *Runner
	cfg    LLMSettings
	real   *tools.Registry
	up     *fakeUpstream
	args   string
}

func newMemberRig(t *testing.T) *memberRig {
	t.Helper()
	t.Setenv("AGENTGO_LLM_API", "chat")
	declareMemberToolMaker()

	conn, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "member.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	dyn, err := tools.NewDynamicStore(conn)
	if err != nil {
		t.Fatal(err)
	}
	real := tools.NewRegistry()
	real.SetDynamicSandbox(t.TempDir())
	if err := tools.RegisterPyBotModeTools(real, dyn, t.TempDir(), t.TempDir(), nil,
		func(def tools.DynamicToolDef) error { return real.RegisterDynamicTool(def) }, nil, nil); err != nil {
		t.Fatal(err)
	}

	g := &memberRig{real: real}
	maker, err := utils.InferTool("create_tool", "Make a tool; needs the person's approval.", func(ctx context.Context, in memberToolInput) (string, error) {
		raw, _ := json.Marshal(in)
		if isResume, hasData, payload := tool.GetResumeContext[*governance.ResumePayload](ctx); isResume && hasData && payload != nil && payload.Approved {
			return real.InvokeJSON(ctx, "create_tool", string(raw))
		}
		return "", tool.StatefulInterrupt(ctx, governance.ToolApprovalPause{ApprovalID: "appr-make-tool", ToolName: "create_tool", Arguments: string(raw)}, "pending")
	})
	if err != nil {
		t.Fatal(err)
	}
	registry := tools.NewRegistry()
	registry.AddTool(maker)

	_, db := testRuntimeStore(t, filepath.Join(t.TempDir(), "memberrun.db"))
	g.runner = contextEntryRunner(t, registry, db)
	g.args = `{"tool_name":"tmp_probe_pct","description":"算百分比","parameters":"{}","code":"","env_vars":"PROBE_KEY"}`
	g.up = newFakeUpstream(t, func(body string) map[string]any {
		if hasToolResult(body) {
			return map[string]any{"role": "assistant", "content": "tmp_probe_pct 已造好"}
		}
		return toolCallMsg("create_tool", g.args)
	})
	g.cfg = LLMSettings{APIBase: g.up.srv.URL + "/v1", APIKey: "test", Model: "member"}
	return g
}

var engineer = SubagentDef{ID: "m1", Name: "工程师", SystemPrompt: "你是工程师。"}

func TestMemberStoppedAtCreateToolIsFiledReportedAndResumable(t *testing.T) {
	g := newMemberRig(t)
	var pauses []SubagentPause
	g.runner.SetSubagentPauseHook(func(_ context.Context, p SubagentPause) { pauses = append(pauses, p) })

	report, pause, err := g.runner.runSubagent(context.Background(), g.cfg, "mgr", engineer, "给自己造一个算百分比的工具", "ho_1")
	if err != nil || pause == nil {
		t.Fatalf("the member must stop at the approval, not finish: report=%q pause=%v err=%v", report, pause, err)
	}
	if len(pauses) != 1 || pauses[0].ParentSession != "mgr" || pauses[0].ChildSession != "mgr:sub:工程师" || pauses[0].HandoffID != "ho_1" || pauses[0].Approval.ToolName != "create_tool" {
		t.Fatalf("the host must be handed the pause with both conversations and the board record: %+v", pauses)
	}

	// What the manager reads: a structured line with the whole call, and what to do with it.
	line := report[strings.Index(report, "{"):]
	line = line[:strings.Index(line, "}\n")+1]
	var brief map[string]string
	if err := json.Unmarshal([]byte(line), &brief); err != nil {
		t.Fatalf("the report must carry a JSON line: %v\n%s", err, report)
	}
	if brief["kind"] != "subagent_pending_approval" || brief["tool"] != "create_tool" || brief["tool_name"] != "tmp_probe_pct" ||
		brief["env_vars"] != "PROBE_KEY" || brief["member"] != "工程师" || brief["approval_id"] != "appr-make-tool" {
		t.Errorf("the line must name the call, its tool and env vars: %v", brief)
	}
	if !strings.Contains(report, "不要重复派发") {
		t.Errorf("the manager must be told not to hand the task out again:\n%s", report)
	}

	// Until the pause is settled the member's conversation is held: a second task for it takes a fresh one.
	again, release := leaseSubagentSession("mgr:sub:工程师")
	if again != "mgr:sub:工程师~2" {
		t.Errorf("a paused member's conversation must stay held, a second lease got %q", again)
	}
	release()
	pause.Release()
	if again, release = leaseSubagentSession("mgr:sub:工程师"); again != "mgr:sub:工程师" {
		t.Errorf("settling the pause frees the conversation, a lease got %q", again)
	}
	release()

	// The person's yes resumes the member, which makes the tool and reports.
	if g.real.IsDynamicCompiled("tmp_probe_pct") {
		t.Fatal("the tool must not exist before the person approves")
	}
	p := pauses[0].Approval
	res, err := g.runner.ContinueAfterApproval(context.Background(), g.cfg, pauses[0].ChildSession, p.InterruptID, p.ToolName, p.Arguments, true)
	if err != nil || res == nil || res.PendingApproval != nil || !strings.Contains(res.Content, "已造好") {
		t.Fatalf("the member must go on to its report: res=%+v err=%v", res, err)
	}
	if !g.real.IsDynamicCompiled("tmp_probe_pct") {
		t.Fatal("the approved tool was not made")
	}
	found := false
	for _, bt := range RegistryDynamicToolsForMode(g.real, SessionMode{Profile: ModeAssistant, Canvas: CanvasBalanced}) {
		if info, err := bt.Info(context.Background()); err == nil && info.Name == "tmp_probe_pct" {
			found = true
		}
	}
	if !found {
		t.Error("the new tool must be among the tools tool_search can find")
	}
}

func TestMemberWithoutAHostHookKeepsTheOldReport(t *testing.T) {
	g := newMemberRig(t)
	report, pause, err := g.runner.runSubagent(context.Background(), g.cfg, "mgr2", engineer, "造工具", "")
	if err != nil || pause != nil {
		t.Fatalf("with no host to file the pause there is no pause to resume: pause=%v err=%v", pause, err)
	}
	if !strings.Contains(report, "create_tool") || !strings.Contains(report, "没有完成") {
		t.Errorf("the plain report must still say the member stopped: %q", report)
	}
	if lease, release := leaseSubagentSession("mgr2:sub:工程师"); lease != "mgr2:sub:工程师" {
		t.Errorf("an unfiled stop must not hold the conversation, a lease got %q", lease)
	} else {
		release()
	}
}

func TestPausedReportForAQuestionAndForAnotherTool(t *testing.T) {
	q := subagentPausedReport(SubagentPause{Member: engineer, Approval: &PendingApproval{
		ApprovalID: "q1", ToolName: "ask_user", Question: &interactive.QuestionPayload{Prompt: "用哪个口径？"},
	}})
	if !strings.Contains(q, `"kind":"subagent_pending_question"`) || !strings.Contains(q, "用哪个口径") || !strings.Contains(q, "在问用户一个问题") {
		t.Errorf("a member's question is reported as a question:\n%s", q)
	}
	other := subagentPausedReport(SubagentPause{Member: engineer, Approval: &PendingApproval{
		ApprovalID: "a1", ToolName: "execute_bash", Arguments: `{"command":"rm x"}`,
	}})
	if !strings.Contains(other, `"tool":"execute_bash"`) || !strings.Contains(other, "rm x") {
		t.Errorf("another tool's call is reported with its arguments:\n%s", other)
	}
}

func TestPausedReportClipsAHugeToolBodyButTheCardKeepsIt(t *testing.T) {
	big := strings.Repeat("x", subagentCodeRunes+500)
	args, _ := json.Marshal(map[string]string{"tool_name": "t_big", "description": "d", "code": big})
	report := subagentPausedReport(SubagentPause{Member: engineer, Approval: &PendingApproval{ApprovalID: "a", ToolName: "create_tool", Arguments: string(args)}})
	if strings.Contains(report, big) || !strings.Contains(report, strings.Repeat("x", subagentCodeRunes)+"…") {
		t.Errorf("the manager's copy of the code is capped at %d characters", subagentCodeRunes)
	}
}

func TestWaitingNoteSaysWhatTheBoardIsWaitingFor(t *testing.T) {
	cases := map[string]SubagentPause{
		"等你批准：新建工具 abc": {Approval: &PendingApproval{ToolName: "create_tool", Arguments: `{"tool_name":"abc"}`}},
		"等你批准：execute_bash": {Approval: &PendingApproval{ToolName: "execute_bash"}},
		"等你回答：几点？":            {Approval: &PendingApproval{ToolName: "ask_user", Question: &interactive.QuestionPayload{Prompt: "几点？"}}},
	}
	for want, p := range cases {
		if got := SubagentWaitingNote(p); got != want {
			t.Errorf("note = %q, want %q", got, want)
		}
	}
}

// The manager hands the task over with invoke_subagent; the member stops at create_tool inside that call. The
// manager must read the structured report (not a bare failure) and the board must show the task as waiting.
func TestManagerHandOffToAMemberThatStopsLeavesAWaitingRecordAndAStructuredReport(t *testing.T) {
	t.Setenv("AGENTGO_LLM_API", "chat")
	declareMemberToolMaker()
	g := newMemberRig(t)

	db := teamTestDB(t)
	store, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	subs, err := NewSubagentRegistry(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	member, err := subs.Upsert(ctx, SubagentDef{Name: "工程师", SystemPrompt: "你是工程师。", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	g.runner.SetTeamStore(store)
	g.runner.SetSubagentRegistry(subs)
	g.runner.SetSessionModeForSession("mgr-e2e", SessionMode{Profile: ModeAssistant, Canvas: CanvasDeep})
	var pauses []SubagentPause
	g.runner.SetSubagentPauseHook(func(_ context.Context, p SubagentPause) { pauses = append(pauses, p) })
	if err := RegisterSubagentTool(g.runner.toolReg, g.runner, func() LLMSettings { return g.cfg }, SessionIDFromContext); err != nil {
		t.Fatal(err)
	}

	// The member asks for the tool; the manager first hands the task over, then says what is waiting.
	g.up = newFakeUpstream(t, func(body string) map[string]any {
		switch {
		case strings.Contains(body, "[子任务]") && hasToolResult(body):
			return map[string]any{"role": "assistant", "content": "tmp_probe_pct 已造好"}
		case strings.Contains(body, "[子任务]"):
			return toolCallMsg("create_tool", g.args)
		case hasToolResult(body):
			return map[string]any{"role": "assistant", "content": "工程师在等你批准一个新工具"}
		}
		return toolCallMsg("invoke_subagent", `{"task":"给自己造一个算百分比的工具","agent_name":"工程师","title":"造工具"}`)
	})
	g.cfg = LLMSettings{APIBase: g.up.srv.URL + "/v1", APIKey: "test", Model: "member"}

	res, err := g.runner.Generate(ctx, g.cfg, "mgr-e2e", "请让工程师给自己造个工具", nil)
	if err != nil || res == nil || !strings.Contains(res.Content, "在等你批准") {
		t.Fatalf("the manager must carry on and report: res=%+v err=%v", res, err)
	}
	if len(pauses) != 1 || pauses[0].HandoffID == "" || pauses[0].Member.ID != member.ID {
		t.Fatalf("the member's stop must reach the host with its board record: %+v", pauses)
	}
	sawReport := false
	for _, b := range g.up.Bodies() {
		if strings.Contains(b, "subagent_pending_approval") && strings.Contains(b, "tmp_probe_pct") {
			sawReport = true
		}
	}
	if !sawReport {
		t.Error("the manager's next request must carry the member's structured report")
	}
	list, err := store.ListHandoffs(ctx, store.ProjectOfSession(ctx, "mgr-e2e"), 10)
	if err != nil || len(list) != 1 || list[0].Status != HandoffWaiting || !strings.Contains(list[0].Result, "tmp_probe_pct") {
		t.Fatalf("the board must show the task waiting for the person: %+v err=%v", list, err)
	}

	// The member ran inside the manager's tool call. Its pause must still be resumable on its own later, from the
	// top, as the person's yes does: a run nested in the manager's graph would keep the manager's place in its
	// checkpoint and fail with "was asked to resume but has no state".
	p := pauses[0].Approval
	resumed, err := g.runner.ContinueAfterApproval(ctx, g.cfg, pauses[0].ChildSession, p.InterruptID, p.ToolName, p.Arguments, true)
	if err != nil || resumed == nil || !strings.Contains(resumed.Content, "已造好") {
		t.Fatalf("a member that stopped inside the manager's call must resume on its own: res=%+v err=%v", resumed, err)
	}
	pauses[0].Release()
}
