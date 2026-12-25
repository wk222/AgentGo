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
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

type appCallInput struct {
	AppName     string `json:"app_name"`
	Capability  string `json:"capability"`
	PayloadJSON string `json:"payload_json"`
}

// appMemberRig is a runner whose invoke_app_capability records the calls it gets. With gate set, the first call stops
// for the person as governance does, and runs once approved. The model upstream must never be asked anything.
type appMemberRig struct {
	runner *Runner
	reg    *SubagentRegistry
	cfg    LLMSettings
	up     *fakeUpstream
	mu     sync.Mutex
	calls  []appCallInput
	member SubagentDef

	probeCalls []probeInput
}

type probeInput struct {
	Dataset string `json:"dataset"`
	Date    string `json:"date,omitempty"`
}

func newAppMemberRig(t *testing.T, gate bool) *appMemberRig {
	t.Helper()
	t.Setenv("AGENTGO_LLM_API", "chat")
	g := &appMemberRig{}
	app, err := utils.InferTool(appMemberTool, "Invoke an app action.", func(ctx context.Context, in appCallInput) (string, error) {
		raw, _ := json.Marshal(in)
		if gate {
			if isResume, hasData, payload := tool.GetResumeContext[*governance.ResumePayload](ctx); !(isResume && hasData && payload != nil && payload.Approved) {
				return "", tool.StatefulInterrupt(ctx, governance.ToolApprovalPause{ApprovalID: "appr-app", ToolName: appMemberTool, Arguments: string(raw)}, "pending")
			}
		}
		g.mu.Lock()
		g.calls = append(g.calls, in)
		g.mu.Unlock()
		return `{"output":"今日破零 0 人","ok":true}`, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	probe, err := utils.InferTool("probe_data", "A read-only tool of the host.", func(_ context.Context, in probeInput) (string, error) {
		g.mu.Lock()
		g.probeCalls = append(g.probeCalls, in)
		g.mu.Unlock()
		return `{"rows":[{"分局":"新区","完成率":"67.5%"}],"stale":false}`, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	registry := tools.NewRegistry()
	registry.AddTool(app)
	registry.AddTool(probe)

	_, db := testRuntimeStore(t, filepath.Join(t.TempDir(), "run.db"))
	g.runner = contextEntryRunner(t, registry, db)
	regDB, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "subagents.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = regDB.Close() })
	if g.reg, err = NewSubagentRegistry(regDB); err != nil {
		t.Fatal(err)
	}
	g.runner.SetSubagentRegistry(g.reg)
	g.member, err = g.reg.Upsert(context.Background(), SubagentDef{
		Name: "取数应用", Role: "取今日数据", Enabled: true, Kind: SubagentKindApp, App: "data-fetch", Action: "fetch_pack",
		Args: `{"county":"示例县","pack":"lineone"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	g.up = newFakeUpstream(t, func(string) map[string]any {
		t.Error("an app member asked the language model")
		return map[string]any{"role": "assistant", "content": "不该有这句"}
	})
	g.cfg = LLMSettings{APIBase: g.up.srv.URL + "/v1", APIKey: "test", Model: "member"}
	return g
}

func TestAnAppMemberMakesTheCallWithoutTheModelAndReturnsWhatTheAppSaid(t *testing.T) {
	g := newAppMemberRig(t, false)
	report, pause, err := g.runner.runSubagent(context.Background(), g.cfg, "mgr-app", g.member, `{"pack":"product","date":"2026-12-22"}`, "")
	if err != nil || pause != nil {
		t.Fatalf("report=%q pause=%v err=%v", report, pause, err)
	}
	if report != `{"output":"今日破零 0 人","ok":true}` {
		t.Errorf("the manager must read exactly what the app returned: %q", report)
	}
	if len(g.calls) != 1 || g.calls[0].AppName != "data-fetch" || g.calls[0].Capability != "fetch_pack" {
		t.Fatalf("calls = %+v", g.calls)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(g.calls[0].PayloadJSON), &body); err != nil {
		t.Fatal(err)
	}
	if body["county"] != "示例县" || body["pack"] != "product" || body["date"] != "2026-12-22" {
		t.Errorf("the task's fields go over the member's defaults: %v", body)
	}
	if n := len(g.up.Bodies()); n != 0 {
		t.Errorf("the language model was called %d times", n)
	}
}

func TestAnAppMemberStoppedAtAnApprovalIsFiledAndResumesWithoutTheModel(t *testing.T) {
	g := newAppMemberRig(t, true)
	var pauses []SubagentPause
	g.runner.SetSubagentPauseHook(func(_ context.Context, p SubagentPause) { pauses = append(pauses, p) })

	report, pause, err := g.runner.runSubagent(context.Background(), g.cfg, "mgr-app2", g.member, `{}`, "ho_app")
	if err != nil || pause == nil || len(pauses) != 1 {
		t.Fatalf("the call must stop at the approval: report=%q pause=%v err=%v", report, pause, err)
	}
	if pauses[0].Approval.ToolName != appMemberTool || pauses[0].Member.ID != g.member.ID {
		t.Fatalf("the pause names the app call and the member: %+v", pauses[0])
	}
	if len(g.calls) != 0 {
		t.Fatal("nothing may run before the person agrees")
	}
	pause.Release()

	ctx := g.runner.ResumedMemberContext(context.Background(), "mgr-app2", g.member.ID)
	p := pauses[0].Approval
	res, err := g.runner.ContinueAfterApproval(ctx, g.cfg, pauses[0].ChildSession, p.InterruptID, p.ToolName, p.Arguments, true)
	if err != nil || res == nil || res.PendingApproval != nil {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if !strings.Contains(res.Content, "今日破零 0 人") || len(g.calls) != 1 {
		t.Errorf("the approved call runs once and its result is the report: content=%q calls=%d", res.Content, len(g.calls))
	}
	if n := len(g.up.Bodies()); n != 0 {
		t.Errorf("the language model was called %d times", n)
	}
}

// Seen on a live run: after the tool result the host appends a context message of its own, so the result is not the
// last message. The member must still answer with the result instead of calling the app again until the step limit.
func TestAnAppMemberModelAnswersWithTheResultEvenWhenTheHostAppendsAfterIt(t *testing.T) {
	ask := schema.UserMessage(appMemberMarker + `{"app_name":"a","capability":"b"}`)
	note := schema.UserMessage("运行上下文（宿主提供的参考数据）")
	call := schema.AssistantMessage("", []schema.ToolCall{{ID: "app-member-call", Function: schema.FunctionCall{Name: appMemberTool}}})
	result := schema.ToolMessage(`{"ok":true}`, "app-member-call")

	first, err := appMemberModel{}.Generate(context.Background(), []*schema.Message{schema.SystemMessage("rules"), ask, note})
	if err != nil || len(first.ToolCalls) != 1 || first.ToolCalls[0].Function.Name != appMemberTool {
		t.Fatalf("the first turn asks for the call even with a note behind the request: %+v %v", first, err)
	}
	for name, in := range map[string][]*schema.Message{
		"result last":              {ask, call, result},
		"a note appended after it": {schema.SystemMessage("rules"), ask, call, result, note},
	} {
		got, err := appMemberModel{}.Generate(context.Background(), in)
		if err != nil || len(got.ToolCalls) != 0 || got.Content != `{"ok":true}` {
			t.Errorf("%s: must answer with the result, got %+v %v", name, got, err)
		}
	}
}

func TestAnAppMemberRefusesATaskThatIsNotAJSONObject(t *testing.T) {
	g := newAppMemberRig(t, false)
	_, _, err := g.runner.runSubagent(context.Background(), g.cfg, "mgr-app3", g.member, "帮我取一下今天的数据", "")
	if err == nil || !strings.Contains(err.Error(), "JSON 对象") || !strings.Contains(err.Error(), "取数应用") {
		t.Fatalf("the manager must be told to write the request as JSON: %v", err)
	}
	if len(g.calls) != 0 {
		t.Error("a task that is not a request must not call the app")
	}
	for _, task := range []string{"```json\n{\"pack\":\"x\"}\n```", " {\"pack\":\"x\"} "} {
		if _, err := taskObject(task); err != nil {
			t.Errorf("%q must be read: %v", task, err)
		}
	}
}

func TestAppMemberFieldsAreCheckedAndStoredAndAnOldCatalogOpens(t *testing.T) {
	g := newAppMemberRig(t, false)
	ctx := context.Background()
	got, ok, err := g.reg.Get(ctx, "取数应用")
	if err != nil || !ok || got.Kind != SubagentKindApp || got.App != "data-fetch" || got.Action != "fetch_pack" || got.Args != `{"county":"示例县","pack":"lineone"}` || got.SystemPrompt == "" {
		t.Fatalf("an app member keeps its binding and gets a description: %+v ok=%v err=%v", got, ok, err)
	}
	for name, d := range map[string]SubagentDef{
		"no action":    {Name: "a", Kind: SubagentKindApp, App: "x"},
		"no app":       {Name: "b", Kind: SubagentKindApp, Action: "y"},
		"bad args":     {Name: "c", Kind: SubagentKindApp, App: "x", Action: "y", Args: "[1]"},
		"unknown kind": {Name: "d", Kind: "robot", SystemPrompt: "p"},
	} {
		if _, err := g.reg.Upsert(ctx, d); err == nil {
			t.Errorf("%s: the member must be refused", name)
		}
	}
	plain, err := g.reg.Upsert(ctx, SubagentDef{Name: "写稿", SystemPrompt: "你是写稿员", Enabled: true, App: "ignored", Args: "{}"})
	if err != nil || plain.Kind != "" || plain.App != "" || plain.Args != "" {
		t.Errorf("an agent member carries no app binding: %+v err=%v", plain, err)
	}

	old, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = old.Close() })
	if _, err := old.Exec(`CREATE TABLE subagents (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, role TEXT, system_prompt TEXT NOT NULL, model_hint TEXT, enabled INTEGER NOT NULL DEFAULT 1, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
		INSERT INTO subagents VALUES ('s1','老成员',NULL,'老提示词',NULL,1,1,1)`); err != nil {
		t.Fatal(err)
	}
	reg, err := NewSubagentRegistry(old)
	if err != nil {
		t.Fatal(err)
	}
	m, ok, err := reg.Get(ctx, "s1")
	if err != nil || !ok || m.SystemPrompt != "老提示词" || m.Kind != "" || !m.Enabled {
		t.Fatalf("a catalog from before app members still opens: %+v ok=%v err=%v", m, ok, err)
	}
}
