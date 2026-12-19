package agent

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentgo/internal/tools"
)

func TestInboxHoldsAMessageUntilItIsReadOnceAndRefusesWhenFull(t *testing.T) {
	store, err := NewTeamStore(teamTestDB(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	post := func(project, to, body string, max int) error {
		_, err := store.PostMessage(ctx, TeamMessage{ProjectID: project, FromID: "m1", FromName: "工程师", ToID: to, ToName: to, Kind: MailMessage, Body: body}, max)
		return err
	}
	if err := post("p", "m2", "第一条", 2); err != nil {
		t.Fatal(err)
	}
	if err := post("p", "m2", "第二条", 2); err != nil {
		t.Fatal(err)
	}
	if err := post("p", "m2", "第三条", 2); err != ErrInboxFull {
		t.Fatalf("a full inbox refuses: %v", err)
	}
	if err := post("p", "m3", "别人的", 2); err != nil {
		t.Fatalf("another recipient has its own inbox: %v", err)
	}
	if err := post("other", "m2", "别的项目", 2); err != nil {
		t.Fatalf("another project has its own inbox: %v", err)
	}
	if err := post("p", "m2", "   ", 2); err == nil {
		t.Fatal("an empty message is refused")
	}

	got, err := store.TakeInbox(ctx, "p", "m2", time.Hour)
	if err != nil || len(got) != 2 || got[0].Body != "第一条" || got[1].Body != "第二条" {
		t.Fatalf("both messages, oldest first: %+v err=%v", got, err)
	}
	if again, _ := store.TakeInbox(ctx, "p", "m2", time.Hour); len(again) != 0 {
		t.Errorf("a message is read once: %+v", again)
	}
	if err := post("p", "m2", "读空之后又能收了", 2); err != nil {
		t.Errorf("reading made room: %v", err)
	}
	if other, _ := store.TakeInbox(ctx, "other", "m2", time.Hour); len(other) != 1 || other[0].Body != "别的项目" {
		t.Errorf("the other project's message stayed in its own inbox: %+v", other)
	}

	// Questions and answers are a record, never inbox mail.
	if _, err := store.PostMessage(ctx, TeamMessage{ProjectID: "p", FromID: "m1", ToID: "m4", Kind: MailQuestion, Body: "问"}, 0); err != nil {
		t.Fatal(err)
	}
	if q, _ := store.TakeInbox(ctx, "p", "m4", time.Hour); len(q) != 0 {
		t.Errorf("a question is not mail: %+v", q)
	}
	if all, _ := store.ListMessages(ctx, "p", 50); len(all) != 5 {
		t.Errorf("everything is on the record: %d", len(all))
	}

	// Mail nobody read for longer than the retention is dropped.
	if err := post("p", "m5", "太旧了", 2); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2100 * time.Millisecond)
	if old, _ := store.TakeInbox(ctx, "p", "m5", time.Second); len(old) != 0 {
		t.Errorf("stale mail is dropped, not delivered: %+v", old)
	}
}

// mailRig is a graph rig whose members may talk to each other.
type mailRig struct {
	*graphRig
	reg    *tools.Registry
	bodies func() []string
}

func newMailRig(t *testing.T, decide func(body string) map[string]any) *mailRig {
	t.Helper()
	g := newGraphRig(t, decide)
	reg := tools.NewRegistry()
	if err := RegisterMemberMailTools(reg, g.runner, func() LLMSettings { return g.cfg }); err != nil {
		t.Fatal(err)
	}
	return &mailRig{graphRig: g, reg: reg, bodies: g.up.Bodies}
}

func (m *mailRig) as(name string, chain ...string) context.Context {
	def := m.members[name]
	if len(chain) == 0 {
		chain = []string{def.ID}
	}
	return withMember(context.Background(), memberIdentity{Parent: "mgr-m", ID: def.ID, Name: name, Chain: chain})
}

func (m *mailRig) call(t *testing.T, ctx context.Context, tool, args string) string {
	t.Helper()
	out, err := m.reg.InvokeJSON(ctx, tool, args)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	return out
}

func TestAMessageReachesItsRecipientAtTheNextStartAndOnlyOnce(t *testing.T) {
	m := newMailRig(t, func(body string) map[string]any { return map[string]any{"role": "assistant", "content": "好的"} })
	out := m.call(t, m.as("工程师"), "send_member_message", `{"to":"分析师","text":"接口约定改成 v2，别再用 v1 字段"}`)
	if !strings.Contains(out, "已留言给「分析师」") {
		t.Fatalf("the sender is told it was left: %s", out)
	}

	run := func(task string) {
		t.Helper()
		if _, _, _, err := m.runner.runSubagentFull(context.Background(), m.cfg, "mgr-m", m.members["分析师"], task, ""); err != nil {
			t.Fatal(err)
		}
	}
	run("TASK_ONE")
	run("TASK_TWO")
	var first, second string
	for _, b := range m.bodies() {
		switch {
		case strings.Contains(b, "TASK_ONE"):
			first = b
		case strings.Contains(b, "TASK_TWO"):
			second = b
		}
	}
	if !strings.Contains(first, "接口约定改成 v2") || !strings.Contains(first, "「工程师」") {
		t.Errorf("the first task must carry the message and who left it:\n%s", first)
	}
	if strings.Contains(second, "接口约定改成 v2") {
		t.Error("a message already read must not come again")
	}
	if !strings.Contains(first, "ask_member") || !strings.Contains(first, "工程师、测试员") {
		t.Errorf("a member is told who its colleagues are and how to reach them:\n%s", first)
	}
}

func TestToolsRefuseNonMembersUnknownNamesSelfAndAFullInbox(t *testing.T) {
	t.Setenv("AGENTGO_MEMBER_INBOX_MAX", "1")
	m := newMailRig(t, func(body string) map[string]any { return map[string]any{"role": "assistant", "content": "好的"} })
	manager := context.Background()
	for _, tool := range []struct{ name, args string }{
		{"send_member_message", `{"to":"分析师","text":"x"}`}, {"check_inbox", `{}`}, {"ask_member", `{"to":"分析师","question":"x"}`},
	} {
		if out := m.call(t, manager, tool.name, tool.args); !strings.Contains(out, "只有团队成员") {
			t.Errorf("%s: the manager is pointed at its own tools: %s", tool.name, out)
		}
	}
	eng := m.as("工程师")
	if out := m.call(t, eng, "send_member_message", `{"to":"不存在","text":"x"}`); !strings.Contains(out, "分析师") || !strings.Contains(out, "测试员") {
		t.Errorf("an unknown name lists who can be reached: %s", out)
	}
	if out := m.call(t, eng, "send_member_message", `{"to":"工程师","text":"x"}`); !strings.Contains(out, "不能给自己") {
		t.Errorf("not to oneself: %s", out)
	}
	if out := m.call(t, eng, "send_member_message", `{"to":"分析师","text":"一"}`); !strings.Contains(out, "已留言") {
		t.Fatalf("%s", out)
	}
	if out := m.call(t, eng, "send_member_message", `{"to":"分析师","text":"二"}`); !strings.Contains(out, "收件箱满了") {
		t.Errorf("a full inbox is said plainly: %s", out)
	}
	ana := m.as("分析师")
	if out := m.call(t, ana, "check_inbox", `{}`); !strings.Contains(out, "一") || !strings.Contains(out, "工程师") {
		t.Errorf("check_inbox shows the message and who left it: %s", out)
	}
	if out := m.call(t, ana, "check_inbox", `{}`); !strings.Contains(out, "没有新留言") {
		t.Errorf("and only once: %s", out)
	}
}

func TestAskMemberRunsTheOtherMemberAndKeepsTheQuestionAndAnswer(t *testing.T) {
	m := newMailRig(t, func(body string) map[string]any {
		if strings.Contains(body, "向你提问") {
			return map[string]any{"role": "assistant", "content": "答案是 42"}
		}
		return map[string]any{"role": "assistant", "content": "好的"}
	})
	out := m.call(t, m.as("工程师"), "ask_member", `{"to":"分析师","question":"生命的意义？"}`)
	if !strings.Contains(out, "「分析师」的回答") || !strings.Contains(out, "答案是 42") {
		t.Fatalf("the asker gets the answer: %s", out)
	}
	var asked string
	for _, b := range m.bodies() {
		if strings.Contains(b, "生命的意义") {
			asked = b
		}
	}
	if !strings.Contains(asked, "「工程师」向你提问") || !strings.Contains(asked, "你是分析师") {
		t.Errorf("the other member is run as itself and told who asks:\n%s", asked)
	}
	list, _ := m.store.ListMessages(context.Background(), "", 10)
	if len(list) != 2 || list[1].Kind != MailQuestion || list[1].FromName != "工程师" || list[0].Kind != MailAnswer || list[0].FromName != "分析师" || !strings.Contains(list[0].Body, "42") {
		t.Errorf("the record has the question and the answer: %+v", list)
	}
	if lease, release := leaseSubagentSession("mgr-m:sub:分析师"); lease != "mgr-m:sub:分析师" {
		t.Errorf("the asked member's conversation is free again: %q", lease)
	} else {
		release()
	}
}

func TestAskMemberRefusesCirclesTooDeepChainsAndTheSlowAnswer(t *testing.T) {
	m := newMailRig(t, func(body string) map[string]any {
		if strings.Contains(body, "慢问题") {
			time.Sleep(1800 * time.Millisecond)
		}
		return map[string]any{"role": "assistant", "content": "好的"}
	})
	eng, ana := m.members["工程师"].ID, m.members["分析师"].ID
	before := len(m.bodies())

	if out := m.call(t, m.as("分析师", eng, ana), "ask_member", `{"to":"工程师","question":"绕回去"}`); !strings.Contains(out, "已经在这条提问链上") {
		t.Errorf("a question cannot come back to someone waiting for the answer: %s", out)
	}
	t.Setenv("AGENTGO_ASK_MAX_DEPTH", "1")
	if out := m.call(t, m.as("分析师", eng, ana), "ask_member", `{"to":"测试员","question":"再往下"}`); !strings.Contains(out, "不能再往下问") {
		t.Errorf("a question is passed on only so far: %s", out)
	}
	if got := len(m.bodies()); got != before {
		t.Errorf("a refused question starts nothing (%d requests before, %d after)", before, got)
	}

	t.Setenv("AGENTGO_ASK_TIMEOUT_SEC", "1")
	start := time.Now()
	out := m.call(t, m.as("工程师"), "ask_member", `{"to":"分析师","question":"慢问题"}`)
	if !strings.Contains(out, "没有回答") {
		t.Errorf("a slow answer is given up on: %s", out)
	}
	if took := time.Since(start); took > 1700*time.Millisecond {
		t.Errorf("the wait is bounded by the timeout, took %s", took)
	}
	if answers, _ := m.store.ListMessages(context.Background(), "", 10); len(answers) != 1 || answers[0].Kind != MailQuestion {
		t.Errorf("only the question is on the record: %+v", answers)
	}
}

// The asked member stops at something only the person can approve: nobody could answer that card, so it is not
// filed, the asker is told so, and the asked member's conversation is usable again.
func TestAskMemberDoesNotFileAnApprovalNobodyCanAnswer(t *testing.T) {
	m := newMailRig(t, func(body string) map[string]any {
		if strings.Contains(body, "向你提问") && !hasToolResult(body) {
			return toolCallMsg("create_tool", g0args)
		}
		return map[string]any{"role": "assistant", "content": "好的"}
	})
	var mu sync.Mutex
	var filed atomic.Int32
	m.runner.SetSubagentPauseHook(func(context.Context, SubagentPause) { mu.Lock(); filed.Add(1); mu.Unlock() })

	out := m.call(t, m.as("工程师"), "ask_member", `{"to":"分析师","question":"帮我造个工具再回答"}`)
	if !strings.Contains(out, "批准") || !strings.Contains(out, "没有完成") {
		t.Errorf("the asker is told the answer needs an approval: %s", out)
	}
	if filed.Load() != 0 {
		t.Error("no pause may be filed for a question")
	}
	if list, _ := m.store.ListMessages(context.Background(), "", 10); len(list) != 1 {
		t.Errorf("no answer is recorded: %+v", list)
	}
	if lease, release := leaseSubagentSession("mgr-m:sub:分析师"); lease != "mgr-m:sub:分析师" {
		t.Errorf("the conversation must be free: %q", lease)
	} else {
		release()
	}
}

func TestMailToolsAreSearchableAndTheAskingOneIsHiddenWhenReadOnly(t *testing.T) {
	m := newMailRig(t, func(body string) map[string]any { return map[string]any{"role": "assistant", "content": "好的"} })
	decl := m.reg.Declarations()
	deep := SessionMode{Profile: ModeAssistant, Canvas: CanvasDeep}.toolAccessIn(true, decl)
	focused := SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}.toolAccessIn(true, decl)
	for _, name := range []string{sendMemberMessageTool, checkInboxTool, askMemberTool} {
		if got := deep.visibilityOf(name); got != toolSearchable {
			t.Errorf("%s in the deep canvas: want searchable, got %v", name, got)
		}
	}
	for _, name := range []string{sendMemberMessageTool, askMemberTool} {
		if got := focused.visibilityOf(name); got != toolHidden {
			t.Errorf("%s must not be offered in the read-only canvas, got %v", name, got)
		}
	}
}

func TestAResumedMemberKeepsItsIdentityForTheMailTools(t *testing.T) {
	m := newMailRig(t, func(body string) map[string]any { return map[string]any{"role": "assistant", "content": "好的"} })
	def := m.members["工程师"]
	ctx := m.runner.ResumedMemberContext(context.Background(), "mgr-m", "工程师")
	if id, ok := memberFrom(ctx); !ok || id.ID != def.ID || id.Parent != "mgr-m" {
		t.Fatalf("the resumed run knows who it is: %+v ok=%v", id, ok)
	}
	if out := m.call(t, ctx, "send_member_message", `{"to":"分析师","text":"批准后继续"}`); !strings.Contains(out, "已留言给「分析师」") {
		t.Fatalf("a resumed member can still leave a message: %s", out)
	}
	if _, ok := memberFrom(m.runner.ResumedMemberContext(context.Background(), "mgr-m", "没有这个人")); ok {
		t.Error("an unknown member gets no identity")
	}
}
