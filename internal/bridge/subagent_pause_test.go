package bridge

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"agentgo/internal/agent"
	"agentgo/internal/core"
	agentdb "agentgo/internal/db"
	"agentgo/internal/engine"
	"agentgo/internal/governance"
	"agentgo/internal/sessions"
	"agentgo/internal/tools"
)

// A member that stops for the person must be resumable by the person's answer, and the manager's conversation
// must hear how it ended. These tests drive the host side with a scripted resume (the agent side is covered in
// internal/agent), and make the tool for real through the registry's own create_tool.

const memberToolArgs = `{"tool_name":"tmp_probe_pct","description":"算百分比","parameters":"{}","code":"","env_vars":"PROBE_KEY"}`

type engineLog struct {
	mu  sync.Mutex
	all []engine.Event
}

var seenEngineEvents engineLog

func init() {
	AddEventSink(func(name string, data any) {
		if ev, ok := data.(engine.Event); ok && name == EngineEventName {
			seenEngineEvents.mu.Lock()
			seenEngineEvents.all = append(seenEngineEvents.all, ev)
			seenEngineEvents.mu.Unlock()
		}
	})
}

func (l *engineLog) of(session string) []engine.Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []engine.Event
	for _, e := range l.all {
		if e.SessionID == session {
			out = append(out, e)
		}
	}
	return out
}

type memberRig struct {
	s        *AppService
	queue    *governance.ApprovalQueue
	store    *agent.TeamStore
	reg      *tools.Registry
	dyn      *tools.DynamicStore
	parent   string
	child    string
	released atomic.Int32
	ended    atomic.Int32
}

func newMemberRig(t *testing.T) *memberRig {
	t.Helper()
	conn, err := sql.Open("sqlite", "file:member_rig_"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if err := agentdb.Configure(conn); err != nil {
		t.Fatal(err)
	}
	st, err := sessions.Open(conn)
	if err != nil {
		t.Fatal(err)
	}
	store, err := agent.NewTeamStore(conn)
	if err != nil {
		t.Fatal(err)
	}
	queue, err := governance.NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Close() })

	rt := (&Runtime{sessions: st, engineRouter: engine.NewRouter(), approvals: queue}).bindHosts()
	rt.pending = core.NewDurablePendingStore(st)
	runner := &agent.Runner{}
	runner.SetTeamStore(store)
	rt.agentRunner = runner
	s := &AppService{rt: rt}
	rt.svc.Store(s)

	dyn, err := tools.NewDynamicStore(conn)
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	rt.dynStore, rt.toolReg = dyn, reg
	reg.SetDynamicSandbox(t.TempDir())
	if err := tools.RegisterPyBotModeTools(reg, dyn, t.TempDir(), t.TempDir(), nil,
		func(def tools.DynamicToolDef) error { return reg.RegisterDynamicTool(def) }, nil, nil); err != nil {
		t.Fatal(err)
	}

	sess, err := st.Create(context.Background(), "manager")
	if err != nil {
		t.Fatal(err)
	}
	return &memberRig{s: s, queue: queue, store: store, reg: reg, dyn: dyn, parent: sess.ID, child: sess.ID + ":sub:工程师"}
}

// pause is the member stopping at create_tool, as Runner.runSubagent reports it to the host.
func (g *memberRig) pause(t *testing.T, args string) (approvalID, handoffID string) {
	t.Helper()
	ctx := context.Background()
	req := governance.NewApprovalRequest(string(governance.KindToolApproval), "test", "Approve create_tool", "risk")
	if err := g.queue.CreateRequest(ctx, req); err != nil {
		t.Fatal(err)
	}
	hid, err := g.store.BeginHandoff(ctx, g.parent, "m1", "工程师", "造工具", "给自己造一个算百分比的工具")
	if err != nil {
		t.Fatal(err)
	}
	g.s.rt.onSubagentPause(ctx, agent.SubagentPause{
		ParentSession: g.parent, ChildSession: g.child, Member: agent.SubagentDef{ID: "m1", Name: "工程师"}, HandoffID: hid,
		Approval: &agent.PendingApproval{ApprovalID: req.ID, InterruptID: "ic-" + req.ID, ToolName: "create_tool", Arguments: args},
		Release:  func() { g.released.Add(1) },
	})
	if err := g.store.FinishHandoff(ctx, hid, agent.HandoffWaiting, "等你批准：新建工具 tmp_probe_pct"); err != nil {
		t.Fatal(err)
	}
	return req.ID, hid
}

func (g *memberRig) handoff(t *testing.T, id string) agent.TeamHandoff {
	t.Helper()
	ctx := context.Background()
	list, err := g.store.ListHandoffs(ctx, g.store.ProjectOfSession(ctx, g.parent), 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range list {
		if h.ID == id {
			return h
		}
	}
	t.Fatalf("hand-off %s not on the board: %+v", id, list)
	return agent.TeamHandoff{}
}

// managerSaid is every line the manager's conversation holds.
func (g *memberRig) managerSaid(t *testing.T) string {
	t.Helper()
	msgs, err := g.s.rt.Sessions().GetMessages(context.Background(), g.parent, 100)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Role + ": " + m.Content + "\n")
	}
	return b.String()
}

func (g *memberRig) decide(approvalID string, approved bool) map[string]any {
	return g.s.resolveApproval(context.Background(), approvalID, approved, "再想想", "tester", "")
}

func TestMemberPauseShowsAnApprovalCardWithTheWholeCallUnderTheManagersReply(t *testing.T) {
	g := newMemberRig(t)
	id, _ := g.pause(t, memberToolArgs)

	run, ok := g.s.rt.pending.Get(id)
	if !ok || run.ResumeKind != agent.ResumeKindSubagent || run.SessionID != g.child || run.ParentSession != g.parent || run.Member != "工程师" {
		t.Fatalf("the pause must be filed as a member's, resumed through the member's conversation: %+v", run)
	}
	cards := g.s.rt.takeSubagentCards(g.parent)
	if len(cards) != 1 || cards[0].Type != "approval" || cards[0].Status != "pending" || cards[0].ApprovalID != id {
		t.Fatalf("the manager's reply must carry one pending approval card: %+v", cards)
	}
	if !strings.Contains(cards[0].Content, "工程师") || !strings.Contains(cards[0].Content, "tmp_probe_pct") {
		t.Errorf("the card must say whose call it is and which tool: %q", cards[0].Content)
	}
	if cards[0].ToolName != "create_tool" || !strings.Contains(cards[0].Arguments, "PROBE_KEY") {
		t.Errorf("the card must carry the whole call (code and env vars) for the person to read: %+v", cards[0])
	}
	if again := g.s.rt.takeSubagentCards(g.parent); len(again) != 0 {
		t.Errorf("a card is shown once: %+v", again)
	}
}

func TestMemberApprovalContinuesTheMemberAndTheToolIsFindable(t *testing.T) {
	g := newMemberRig(t)
	id, hid := g.pause(t, memberToolArgs)
	g.s.rt.takeSubagentCards(g.parent)

	g.s.rt.resumeFn = func(ctx context.Context, pr core.PendingRun, rp *governance.ResumePayload) (*agent.RunResult, error) {
		if pr.SessionID != g.child || pr.ResumeKind != agent.ResumeKindSubagent || rp == nil || !rp.Approved {
			t.Errorf("the member must be resumed in its own conversation with a yes: %+v %+v", pr, rp)
		}
		if _, err := g.reg.InvokeJSON(ctx, "create_tool", pr.Arguments); err != nil {
			return nil, err
		}
		return &agent.RunResult{Content: "tmp_probe_pct 造好了，7/20 = 35.0%", UsedTools: true}, nil
	}
	out := g.decide(id, true)
	if out["success"] != true || out["resume_error"] != nil {
		t.Fatalf("approve: %+v", out)
	}

	if !g.reg.IsDynamicCompiled("tmp_probe_pct") {
		t.Fatal("the approved tool was not made")
	}
	found := false
	for _, bt := range agent.RegistryDynamicToolsForMode(g.reg, agent.SessionMode{Profile: agent.ModeAssistant, Canvas: agent.CanvasBalanced}) {
		if info, err := bt.Info(context.Background()); err == nil && info.Name == "tmp_probe_pct" {
			found = true
		}
	}
	if !found {
		t.Error("the new tool must be among the tools tool_search can find")
	}
	if g.released.Load() != 1 {
		t.Errorf("the member's conversation must be freed exactly once, freed %d times", g.released.Load())
	}
	if _, still := g.s.rt.pending.Get(id); still {
		t.Error("a decided pause must not stay pending")
	}
	said := g.managerSaid(t)
	if !strings.Contains(said, "获批后接着做完了") || !strings.Contains(said, "35.0%") {
		t.Errorf("the manager's conversation must hear the member's report:\n%s", said)
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffDone || !strings.Contains(h.Result, "35.0%") {
		t.Errorf("the board record must close as done with the report: %+v", h)
	}
	var done *engine.Event
	for _, ev := range seenEngineEvents.of(g.parent) {
		if ev.Type == engine.EventDone {
			e := ev
			done = &e
		}
	}
	if done == nil || done.Payload["resume"] != true {
		t.Fatalf("the screen must get a done event for the manager's conversation: %+v", seenEngineEvents.of(g.parent))
	}
	if msgs, _ := done.Payload["messages"].([]engine.Message); len(msgs) == 0 || !strings.Contains(msgs[0].Content, "35.0%") {
		t.Errorf("the done event must carry the outcome: %+v", done.Payload["messages"])
	}
}

func TestMemberRefusalClosesTheMemberAndTellsTheManager(t *testing.T) {
	g := newMemberRig(t)
	id, hid := g.pause(t, memberToolArgs)
	g.s.rt.resumeFn = func(context.Context, core.PendingRun, *governance.ResumePayload) (*agent.RunResult, error) {
		t.Error("a refused call must not resume the member")
		return nil, nil
	}
	if out := g.decide(id, false); out["success"] != true {
		t.Fatalf("refuse: %+v", out)
	}
	if g.released.Load() != 1 {
		t.Errorf("a refused member must be freed for the next hand-off, freed %d times", g.released.Load())
	}
	if g.reg.IsDynamicCompiled("tmp_probe_pct") {
		t.Error("a refused tool must not exist")
	}
	said := g.managerSaid(t)
	if !strings.Contains(said, "你拒绝了「工程师」") || !strings.Contains(said, "再想想") {
		t.Errorf("the manager must hear the refusal and the person's reason:\n%s", said)
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffCanceled {
		t.Errorf("a refused hand-off is closed, not left waiting: %+v", h)
	}
}

// A resume that crashes must end like one that fails: the manager is told, the board record is closed and the member
// is freed. The generic resume goroutine only logs a crash, which left the record "waiting" for good.
func TestMemberResumeThatCrashesIsReportedAndClosed(t *testing.T) {
	g := newMemberRig(t)
	id, hid := g.pause(t, memberToolArgs)
	g.s.rt.resumeFn = func(context.Context, core.PendingRun, *governance.ResumePayload) (*agent.RunResult, error) {
		panic("agent 'agentgo' was asked to resume but has no state")
	}
	out := g.decide(id, true)
	if out["success"] != true {
		t.Fatalf("approve: %+v", out)
	}
	if g.released.Load() != 1 {
		t.Errorf("a member whose resume crashed must be freed, freed %d times", g.released.Load())
	}
	if said := g.managerSaid(t); !strings.Contains(said, "获批后继续时出错") || !strings.Contains(said, "has no state") {
		t.Errorf("the manager must hear that the member could not go on:\n%s", said)
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffFailed {
		t.Errorf("the board record must be closed as failed, not left waiting: %+v", h)
	}
}
func TestMemberPauseUnansweredCountsAsARefusalAfterTheTimeout(t *testing.T) {
	old := agent.SubagentApprovalTTL
	agent.SubagentApprovalTTL = 40 * time.Millisecond
	t.Cleanup(func() { agent.SubagentApprovalTTL = old })

	g := newMemberRig(t)
	id, hid := g.pause(t, memberToolArgs)
	g.s.rt.resumeFn = func(context.Context, core.PendingRun, *governance.ResumePayload) (*agent.RunResult, error) {
		t.Error("an expired call must not run")
		return nil, nil
	}
	deadline := time.Now().Add(5 * time.Second)
	for g.released.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if g.released.Load() != 1 {
		t.Fatal("the timeout must free the member")
	}
	if _, still := g.s.rt.pending.Get(id); still {
		t.Error("an expired pause must not stay pending")
	}
	if !strings.Contains(g.managerSaid(t), "按拒绝处理") {
		t.Errorf("the manager must hear the wait ran out:\n%s", g.managerSaid(t))
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffFailed || !strings.Contains(h.Result, "超时") {
		t.Errorf("the board record must close as failed by timeout: %+v", h)
	}
	// A yes that arrives after the timeout finds nothing to resume and runs nothing.
	if out := g.decide(id, true); out["success"] == true && out["resume_error"] == nil {
		t.Errorf("a late approval must be reported as not resumed: %+v", out)
	}
}

func TestMemberApprovalAfterTheWaitHasRunOutIsNotHonoured(t *testing.T) {
	old := agent.SubagentApprovalTTL
	agent.SubagentApprovalTTL = time.Hour // the timer is out of the picture: only the age check can refuse
	t.Cleanup(func() { agent.SubagentApprovalTTL = old })

	g := newMemberRig(t)
	id, _ := g.pause(t, memberToolArgs)
	run, _ := g.s.rt.pending.Get(id)
	run.CreatedAt = time.Now().Add(-2 * time.Hour).Unix() // filed by a process that has since restarted
	g.s.rt.pending.Set(run)
	g.s.rt.resumeFn = func(context.Context, core.PendingRun, *governance.ResumePayload) (*agent.RunResult, error) {
		t.Error("an expired call must not run")
		return nil, nil
	}
	out := g.decide(id, true)
	if out["resume_error"] == nil || g.released.Load() != 1 {
		t.Fatalf("a late yes must be refused and the member freed: %+v released=%d", out, g.released.Load())
	}
}

func TestMemberThatStopsAgainKeepsItsConversationAndGetsANewCard(t *testing.T) {
	g := newMemberRig(t)
	id, hid := g.pause(t, memberToolArgs)
	g.s.rt.takeSubagentCards(g.parent)

	secondID := ""
	g.s.rt.resumeFn = func(ctx context.Context, _ core.PendingRun, _ *governance.ResumePayload) (*agent.RunResult, error) {
		req := governance.NewApprovalRequest(string(governance.KindToolApproval), "test", "Approve execute_bash", "risk")
		if err := g.queue.CreateRequest(ctx, req); err != nil {
			return nil, err
		}
		secondID = req.ID
		return &agent.RunResult{UsedTools: true, PendingApproval: &agent.PendingApproval{
			ApprovalID: req.ID, InterruptID: "ic2", ToolName: "execute_bash", Arguments: `{"command":"echo 7"}`,
		}}, nil
	}
	if out := g.decide(id, true); out["success"] != true || out["resume_error"] != nil {
		t.Fatalf("approve: %+v", out)
	}
	if g.released.Load() != 0 {
		t.Error("the member is still paused, its conversation must stay held")
	}
	next, ok := g.s.rt.pending.Get(secondID)
	if !ok || next.ResumeKind != agent.ResumeKindSubagent || next.SessionID != g.child || next.HandoffID != hid {
		t.Fatalf("the second stop must be filed like the first, on the same record: %+v", next)
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffWaiting {
		t.Errorf("the hand-off waits again: %+v", h)
	}
	g.s.rt.settleSubagentPause(secondID)
	if g.released.Load() != 1 {
		t.Errorf("settling the last pause frees the member once, freed %d times", g.released.Load())
	}
}

func TestMemberQuestionIsAnsweredInTheManagersConversationAndResumesTheMember(t *testing.T) {
	g := newMemberRig(t)
	ctx := context.Background()
	hid, _ := g.store.BeginHandoff(ctx, g.parent, "m1", "工程师", "问问题", "确认口径")
	g.s.rt.onSubagentPause(ctx, agent.SubagentPause{
		ParentSession: g.parent, ChildSession: g.child, Member: agent.SubagentDef{ID: "m1", Name: "工程师"}, HandoffID: hid,
		Approval: &agent.PendingApproval{ApprovalID: "q1", InterruptID: "q1", ToolName: "ask_user", Arguments: "用哪个口径？"},
		Release:  func() { g.released.Add(1) },
	})
	run, _ := g.s.rt.pending.Get("q1")
	if run.ResumeKind != agent.ResumeKindSubagent {
		t.Fatalf("a member's question is a member's pause: %+v", run)
	}
	listed := g.s.ListPendingQuestions()
	if len(listed) != 1 || listed[0].SessionID != g.parent {
		t.Fatalf("the person answers in the manager's conversation, not the member's: %+v", listed)
	}
	if !g.s.DiscardPendingQuestion("q1") {
		t.Fatal("a question can be abandoned")
	}
	if g.released.Load() != 1 || !strings.Contains(g.managerSaid(t), "放弃了「工程师」的提问") {
		t.Errorf("abandoning frees the member and tells the manager:\n%s", g.managerSaid(t))
	}
}
