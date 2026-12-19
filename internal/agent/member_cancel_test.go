package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// holdMembers makes every member request wait until the test lets it go, and says when one has arrived.
func holdMembers(t *testing.T, g *memberRig) (arrived <-chan struct{}) {
	t.Helper()
	in, release := make(chan struct{}, 8), make(chan struct{})
	g.up = newFakeUpstream(t, func(body string) map[string]any {
		switch {
		case strings.Contains(body, "[子任务]") || strings.Contains(body, "[子智能体任务]"):
			in <- struct{}{}
			<-release
			return map[string]any{"role": "assistant", "content": "做完了"}
		case hasToolResult(body):
			return map[string]any{"role": "assistant", "content": "知道了，我不再派这项任务"}
		}
		return toolCallMsg("invoke_subagent", `{"task":"整理一份很长的报告","agent_name":"工程师","title":"整理报告"}`)
	})
	// Registered after the server's own cleanup, so it runs first: the server waits for held requests to end.
	t.Cleanup(func() { close(release) })
	g.cfg = LLMSettings{APIBase: g.up.srv.URL + "/v1", APIKey: "test", Model: "member"}
	return in
}

func waitFor(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func TestCancelEndsOnlyTheNamedMembersRunAndFreesItsConversation(t *testing.T) {
	g := newMemberRig(t)
	arrived := holdMembers(t, g)

	type outcome struct {
		report string
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		report, _, err := g.runner.runSubagent(context.Background(), g.cfg, "mgr-c1", engineer, "整理一份很长的报告", "ho_c1")
		done <- outcome{report, err}
	}()
	waitFor(t, "the member's request", arrived)

	if CancelMemberRun("ho_other") {
		t.Fatal("a record nobody is working on has nothing to cancel")
	}
	if !CancelMemberRun("ho_c1") {
		t.Fatal("the running member must be found by its board record")
	}
	select {
	case got := <-done:
		if !errors.Is(got.err, ErrMemberCanceled) {
			t.Fatalf("the member's run must end as canceled by the person, got report=%q err=%v", got.report, got.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("canceling did not stop the member")
	}
	if CancelMemberRun("ho_c1") {
		t.Error("a finished run must be forgotten")
	}
	lease, release := leaseSubagentSession("mgr-c1:sub:工程师")
	defer release()
	if lease != "mgr-c1:sub:工程师" {
		t.Errorf("the canceled member's conversation must be free again, a lease got %q", lease)
	}
}

// The person stops one member's task inside the manager's invoke_subagent call. The manager's turn goes on: it reads
// a plain report (not an error, which would make it hand the task out again), and the board says canceled.
func TestCancelingAMembersTaskLeavesTheManagerRunningWithAClearReport(t *testing.T) {
	g := newMemberRig(t)
	arrived := holdMembers(t, g)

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
	if _, err := subs.Upsert(ctx, SubagentDef{Name: "工程师", SystemPrompt: "你是工程师。", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	g.runner.SetTeamStore(store)
	g.runner.SetSubagentRegistry(subs)
	g.runner.SetSessionModeForSession("mgr-c2", SessionMode{Profile: ModeAssistant, Canvas: CanvasDeep})
	if err := RegisterSubagentTool(g.runner.toolReg, g.runner, func() LLMSettings { return g.cfg }, SessionIDFromContext); err != nil {
		t.Fatal(err)
	}

	final := make(chan *RunResult, 1)
	go func() {
		res, _ := g.runner.Generate(ctx, g.cfg, "mgr-c2", "请工程师整理报告", nil)
		final <- res
	}()
	waitFor(t, "the member's request", arrived)

	project := store.ProjectOfSession(ctx, "mgr-c2")
	list, err := store.ListHandoffs(ctx, project, 10)
	if err != nil || len(list) != 1 || list[0].Status != HandoffRunning {
		t.Fatalf("the board must show the task running: %+v err=%v", list, err)
	}
	if !CancelMemberRun(list[0].ID) {
		t.Fatal("the running task must be cancelable by its board record")
	}

	select {
	case res := <-final:
		if res == nil || !strings.Contains(res.Content, "不再派") {
			t.Fatalf("the manager must carry on after the member was stopped: %+v", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the manager's turn did not go on after the member was canceled")
	}
	got, ok, err := store.GetHandoff(ctx, list[0].ID)
	if err != nil || !ok || got.Status != HandoffCanceled || got.Result != ErrMemberCanceled.Error() {
		t.Fatalf("the board must say canceled by the person: %+v ok=%v err=%v", got, ok, err)
	}
	sawReport := false
	for _, b := range g.up.Bodies() {
		if strings.Contains(b, "用户取消了这项任务，成员已经停下") {
			sawReport = true
		}
	}
	if !sawReport {
		t.Error("the manager's next request must carry the plain cancel report")
	}
}
