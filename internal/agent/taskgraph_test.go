package agent

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

func spec(id, agent string, deps ...string) TaskSpec {
	return TaskSpec{ID: id, Title: "任务" + id, Agent: agent, Task: "TASK_" + strings.ToUpper(id), DependsOn: deps}
}

func TestValidateTaskGraphRejectsWhatCannotRun(t *testing.T) {
	cases := []struct {
		name  string
		specs []TaskSpec
		want  string
	}{
		{"empty", nil, "不能为空"},
		{"too many", []TaskSpec{spec("a", "x"), spec("b", "x"), spec("c", "x")}, "最多 2 个"},
		{"bad id", []TaskSpec{spec("a b", "x")}, "不合法"},
		{"duplicate id", []TaskSpec{spec("a", "x"), spec("a", "x")}, "重复"},
		{"no member", []TaskSpec{{ID: "a", Task: "t"}}, "没有指定成员"},
		{"no task", []TaskSpec{{ID: "a", Agent: "x"}}, "没有写任务内容"},
		{"self dependency", []TaskSpec{spec("a", "x", "a")}, "依赖了它自己"},
		{"unknown dependency", []TaskSpec{spec("a", "x", "zz")}, "不在这张图里"},
		{"loop", []TaskSpec{spec("a", "x", "b"), spec("b", "x", "a")}, "绕成了圈"},
	}
	for _, c := range cases {
		err := validateTaskGraph(c.specs, 2)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error naming %q, got %v", c.name, c.want, err)
		}
	}
	if err := validateTaskGraph([]TaskSpec{spec("a", "x"), spec("b", "x", "a", "a")}, 2); err != nil {
		t.Errorf("a repeated dependency is harmless: %v", err)
	}
}

func TestGraphHashIgnoresOrderAndTitlesButNotContent(t *testing.T) {
	a := []TaskSpec{spec("a", "x"), spec("b", "x", "a")}
	b := []TaskSpec{{ID: "b", Agent: " x ", Task: "TASK_B", DependsOn: []string{"a"}, Title: "改了标题"}, spec("a", "x")}
	if graphHash("s", a) != graphHash("s", b) {
		t.Error("the same graph in another order with other titles is the same graph")
	}
	c := []TaskSpec{spec("a", "x"), {ID: "b", Agent: "x", Task: "别的内容", DependsOn: []string{"a"}}}
	if graphHash("s", a) == graphHash("s", c) || graphHash("s", a) == graphHash("other", a) {
		t.Error("another task text or another conversation is another graph")
	}
}

// graphRig is a runner with a team of three members whose model answers by what the task says.
type graphRig struct {
	*memberRig
	store    *TeamStore
	members  map[string]SubagentDef
	inflight atomic.Int32
	peak     atomic.Int32
}

// newGraphRig: decide(task body) gives the member's answer; every request takes a moment so overlapping runs show.
func newGraphRig(t *testing.T, decide func(body string) map[string]any) *graphRig {
	t.Helper()
	g := &graphRig{memberRig: newMemberRig(t)}
	g.up = newFakeUpstream(t, func(body string) map[string]any {
		n := g.inflight.Add(1)
		for {
			p := g.peak.Load()
			if n <= p || g.peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(60 * time.Millisecond)
		defer g.inflight.Add(-1)
		return decide(body)
	})
	g.cfg = LLMSettings{APIBase: g.up.srv.URL + "/v1", APIKey: "test", Model: "member"}
	db := teamTestDB(t)
	var err error
	if g.store, err = NewTeamStore(db); err != nil {
		t.Fatal(err)
	}
	subs, err := NewSubagentRegistry(db)
	if err != nil {
		t.Fatal(err)
	}
	g.members = map[string]SubagentDef{}
	for _, name := range []string{"工程师", "分析师", "测试员"} {
		def, err := subs.Upsert(context.Background(), SubagentDef{Name: name, SystemPrompt: "你是" + name + "。", Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		g.members[name] = def
	}
	g.runner.SetTeamStore(g.store)
	g.runner.SetSubagentRegistry(subs)
	return g
}

func (g *graphRig) statuses(t *testing.T, runID string) map[string]string {
	t.Helper()
	tasks, err := g.store.Tasks(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, task := range tasks {
		out[task.LocalID] = task.Status
	}
	return out
}

func answerByTask(body string) map[string]any {
	for _, id := range []string{"TASK_A", "TASK_B", "TASK_C", "TASK_D"} {
		if strings.Contains(body, id) {
			return map[string]any{"role": "assistant", "content": "结果" + id[len(id)-1:]}
		}
	}
	return map[string]any{"role": "assistant", "content": "不认识的任务"}
}

// a → b, c (in parallel) → d. d must be handed what b and c produced.
func TestDiamondGraphRunsInOrderPassesResultsAndRunsSiblingsTogether(t *testing.T) {
	g := newGraphRig(t, func(body string) map[string]any {
		// d's request holds the earlier results; its own task text is the last thing named.
		if strings.Contains(body, "TASK_D") {
			if !strings.Contains(body, "结果B") || !strings.Contains(body, "结果C") {
				return map[string]any{"role": "assistant", "content": "缺上游结果"}
			}
			return map[string]any{"role": "assistant", "content": "汇总了B和C"}
		}
		return answerByTask(body)
	})
	specs := []TaskSpec{spec("a", "工程师"), spec("b", "分析师", "a"), spec("c", "测试员", "a"), spec("d", "工程师", "b", "c")}

	rep, dup, err := g.runner.StartTaskGraph(context.Background(), g.cfg, "mgr-g1", "钻石", specs, 0)
	if err != nil || dup {
		t.Fatalf("start: dup=%v err=%v", dup, err)
	}
	if rep.Run.Status != HandoffDone {
		t.Fatalf("every task finishes, so the graph is done: %+v", rep.Run)
	}
	got := g.statuses(t, rep.Run.ID)
	for _, id := range []string{"a", "b", "c", "d"} {
		if got[id] != HandoffDone {
			t.Errorf("task %s: %v", id, got)
		}
	}
	for _, task := range rep.Tasks {
		if task.LocalID == "d" && task.Result != "汇总了B和C" {
			t.Errorf("d must have been given b's and c's results, it answered %q", task.Result)
		}
		if task.HandoffID == "" {
			t.Errorf("task %s has no board record", task.LocalID)
		}
	}
	if g.peak.Load() < 2 {
		t.Errorf("b and c do not depend on each other and must run together, peak %d", g.peak.Load())
	}
	list, _ := g.store.ListHandoffs(context.Background(), g.store.ProjectOfSession(context.Background(), "mgr-g1"), 20)
	if len(list) != 4 {
		t.Errorf("each task is a board record: %d", len(list))
	}
	if !strings.Contains(GraphReportText(rep), "全部完成") {
		t.Errorf("the manager must be told it is complete:\n%s", GraphReportText(rep))
	}
}

func TestGraphNeverRunsMoreTasksThanTheConcurrencyLimit(t *testing.T) {
	t.Setenv("AGENTGO_TASKGRAPH_MAX_CONCURRENT", "1")
	g := newGraphRig(t, func(body string) map[string]any { return answerByTask(body) })
	specs := []TaskSpec{spec("a", "工程师"), spec("b", "分析师"), spec("c", "测试员")}
	rep, _, err := g.runner.StartTaskGraph(context.Background(), g.cfg, "mgr-g2", "", specs, 0)
	if err != nil || rep.Run.Status != HandoffDone {
		t.Fatalf("%+v err=%v", rep.Run, err)
	}
	if g.peak.Load() != 1 {
		t.Errorf("limit 1 means one at a time, peak %d", g.peak.Load())
	}
}

func TestGraphRejectsAMemberNotOnTheRosterBeforeStartingAnything(t *testing.T) {
	g := newGraphRig(t, func(body string) map[string]any { return answerByTask(body) })
	_, _, err := g.runner.StartTaskGraph(context.Background(), g.cfg, "mgr-g3", "", []TaskSpec{spec("a", "工程师"), spec("b", "不存在的人", "a")}, 0)
	if err == nil || !strings.Contains(err.Error(), "不存在的人") {
		t.Fatalf("an unknown member must be named in the refusal: %v", err)
	}
	if len(g.up.Bodies()) != 0 {
		t.Error("nothing may have started")
	}
	if runs, _ := g.store.ListRuns(context.Background(), g.store.ProjectOfSession(context.Background(), "mgr-g3"), 10); len(runs) != 0 {
		t.Errorf("a refused graph leaves no record: %+v", runs)
	}
}

// The person stops b while it works: b ends canceled, d (which needs b) never starts, c is unaffected, and the same
// graph submitted again meanwhile is not started twice.
func TestStoppedTaskSkipsItsDependentsAndLeavesTheRestAlone(t *testing.T) {
	arrived, release := make(chan struct{}, 4), make(chan struct{})
	g := newGraphRig(t, func(body string) map[string]any {
		if strings.Contains(body, "TASK_B") {
			arrived <- struct{}{}
			<-release
		}
		return answerByTask(body)
	})
	t.Cleanup(func() { close(release) })
	specs := []TaskSpec{spec("a", "工程师"), spec("b", "分析师", "a"), spec("c", "测试员", "a"), spec("d", "工程师", "b", "c")}

	type started struct {
		rep GraphReport
		err error
	}
	first := make(chan started, 1)
	go func() {
		rep, _, err := g.runner.StartTaskGraph(context.Background(), g.cfg, "mgr-g4", "", specs, 0)
		first <- started{rep, err}
	}()
	waitFor(t, "task b", arrived)

	rep2, dup, err := g.runner.StartTaskGraph(context.Background(), g.cfg, "mgr-g4", "", specs, 0)
	if err != nil || !dup || rep2.Run.Status != GraphRunning {
		t.Fatalf("the same graph while it runs is one graph: dup=%v err=%v %+v", dup, err, rep2.Run)
	}
	tasks, _ := g.store.Tasks(context.Background(), rep2.Run.ID)
	for _, task := range tasks {
		if task.LocalID == "b" && !CancelMemberRun(task.HandoffID) {
			t.Fatalf("b is working and must be stoppable by its board record: %+v", task)
		}
	}
	var res started
	select {
	case res = <-first:
	case <-time.After(15 * time.Second):
		t.Fatal("the graph did not settle after b was stopped")
	}
	got := g.statuses(t, res.rep.Run.ID)
	want := map[string]string{"a": HandoffDone, "b": HandoffCanceled, "c": HandoffDone, "d": TaskSkipped}
	for id, st := range want {
		if got[id] != st {
			t.Errorf("task %s: want %s, graph is %v", id, st, got)
		}
	}
	if run, _, _ := g.store.GetRun(context.Background(), res.rep.Run.ID); run.Status != HandoffCanceled {
		t.Errorf("a graph with a stopped task and nothing failed ends canceled: %+v", run)
	}
	if !strings.Contains(GraphReportText(res.rep), "没有全部完成") {
		t.Errorf("the manager must be told it was not completed:\n%s", GraphReportText(res.rep))
	}
}

// A member stops for the person's approval: the graph returns partial and waiting, what depends on it has not
// started; after the approval the host closes the record and asks the graph to go on, which runs the rest and says
// so when it has finished.
func TestPausedTaskHoldsItsDependentsUntilApprovedThenTheGraphFinishes(t *testing.T) {
	g := newGraphRig(t, func(body string) map[string]any {
		switch {
		case strings.Contains(body, "TASK_B"):
			return map[string]any{"role": "assistant", "content": "用上了" + map[bool]string{true: "新工具", false: "没有工具"}[strings.Contains(body, "tmp_probe_done")]}
		case strings.Contains(body, "TASK_A") && hasToolResult(body):
			return map[string]any{"role": "assistant", "content": "tmp_probe_done 造好了"}
		case strings.Contains(body, "TASK_A"):
			return toolCallMsg("create_tool", g0args)
		}
		return answerByTask(body)
	})
	var mu sync.Mutex
	var pauses []SubagentPause
	g.runner.SetSubagentPauseHook(func(_ context.Context, p SubagentPause) { mu.Lock(); pauses = append(pauses, p); mu.Unlock() })
	doneRep := make(chan GraphReport, 1)
	g.runner.SetGraphDoneHook(func(_ context.Context, rep GraphReport) { doneRep <- rep })
	ctx := context.Background()

	rep, _, err := g.runner.StartTaskGraph(ctx, g.cfg, "mgr-g5", "", []TaskSpec{spec("a", "工程师"), spec("b", "分析师", "a")}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.Status != GraphWaiting {
		t.Fatalf("a member waits for the person, so the graph waits: %+v", rep.Run)
	}
	got := g.statuses(t, rep.Run.ID)
	if got["a"] != HandoffWaiting || got["b"] != TaskPending {
		t.Fatalf("a waits, b has not started: %v", got)
	}
	for _, body := range g.up.Bodies() {
		if strings.Contains(body, "TASK_B") {
			t.Fatal("b must not have been asked anything before a is done")
		}
	}
	if !strings.Contains(GraphReportText(rep), "不要重新提交") {
		t.Errorf("the manager must be told not to submit again:\n%s", GraphReportText(rep))
	}
	if again, dup, err := g.runner.StartTaskGraph(ctx, g.cfg, "mgr-g5", "", []TaskSpec{spec("a", "工程师"), spec("b", "分析师", "a")}, 0); err != nil || !dup || again.Run.ID != rep.Run.ID {
		t.Fatalf("submitting the waiting graph again must return it: dup=%v err=%v", dup, err)
	}

	mu.Lock()
	pause := pauses[0]
	mu.Unlock()
	appr := pause.Approval
	res, err := g.runner.ContinueAfterApproval(ctx, g.cfg, pause.ChildSession, appr.InterruptID, appr.ToolName, appr.Arguments, true)
	if err != nil || res == nil || res.PendingApproval != nil {
		t.Fatalf("approved member must finish: %+v err=%v", res, err)
	}
	pause.Release()
	// What the host does when the person's decision has been carried out.
	if err := g.store.FinishHandoff(ctx, pause.HandoffID, HandoffDone, res.Content); err != nil {
		t.Fatal(err)
	}
	if runID := g.runner.RunOfHandoff(ctx, pause.HandoffID); runID != rep.Run.ID {
		t.Fatalf("the record must lead back to its graph: %q", runID)
	}
	if !g.runner.ContinueGraph(rep.Run.ID) {
		t.Fatal("a waiting graph is still known to the scheduler")
	}
	select {
	case final := <-doneRep:
		if final.Run.Status != HandoffDone {
			t.Fatalf("the rest must run to the end: %+v", final.Run)
		}
		for _, task := range final.Tasks {
			if task.LocalID == "b" && !strings.Contains(task.Result, "新工具") {
				t.Errorf("b must be handed a's result: %q", task.Result)
			}
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the graph did not go on after the approval")
	}
	if g.runner.ContinueGraph(rep.Run.ID) {
		t.Error("a finished graph is forgotten")
	}
}

const g0args = `{"tool_name":"tmp_probe_done","description":"算百分比","parameters":"{}","code":"","env_vars":""}`

// A graph is not resumed after a restart: what was being worked on failed with the process, what never started is
// canceled, the graph is closed.
func TestRestartClosesUnfinishedGraphs(t *testing.T) {
	db := teamTestDB(t)
	store, err := NewTeamStore(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	run, err := store.CreateRun(ctx, "mgr-g6", "g", "h1", 3, []TeamTask{
		{LocalID: "a", AgentName: "工程师", Title: "a", Task: "x", DependsOn: []string{}},
		{LocalID: "b", AgentName: "工程师", Title: "b", Task: "x", DependsOn: []string{"a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	hid, err := store.BeginHandoff(ctx, "mgr-g6", "m1", "工程师", "a", "x")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := store.StartTask(ctx, run.ID+":a", hid); err != nil || !ok {
		t.Fatalf("start: %v %v", ok, err)
	}

	if _, err := NewTeamStore(db); err != nil { // the next start of the app
		t.Fatal(err)
	}
	tasks, _ := store.Tasks(ctx, run.ID)
	if tasks[0].Status != HandoffFailed || tasks[1].Status != HandoffCanceled {
		t.Errorf("a was running (failed), b never started (canceled): %+v", tasks)
	}
	if got, _, _ := store.GetRun(ctx, run.ID); got.Status != HandoffFailed {
		t.Errorf("the graph is closed: %+v", got)
	}
}

func TestOnlyTheManagerCanSubmitAGraphAndTheToolSaysHowToRead(t *testing.T) {
	g := newGraphRig(t, func(body string) map[string]any { return answerByTask(body) })
	reg := tools.NewRegistry()
	if err := RegisterTaskGraphTools(reg, g.runner, func() LLMSettings { return g.cfg }, func(context.Context) string { return "mgr-g7" }); err != nil {
		t.Fatal(err)
	}
	args := `{"tasks":[{"id":"a","agent":"工程师","task":"TASK_A"}]}`

	member := governance.WithSubagentDepth(context.Background(), 1)
	out, err := reg.InvokeJSON(member, "run_task_graph", args)
	if err != nil || !strings.Contains(out, "只有经理能提交任务图") {
		t.Fatalf("a member must be refused: %q err=%v", out, err)
	}
	if len(g.up.Bodies()) != 0 {
		t.Error("a refused call starts nothing")
	}
	out, err = reg.InvokeJSON(context.Background(), "run_task_graph", args)
	if err != nil || !strings.Contains(out, "全部完成") {
		t.Fatalf("the manager's graph must run: %q err=%v", out, err)
	}
	out, err = reg.InvokeJSON(context.Background(), "get_task_graph", `{}`)
	if err != nil || !strings.Contains(out, "结果A") {
		t.Fatalf("get_task_graph without an id reads the latest graph of the conversation: %q err=%v", out, err)
	}
	if other := tools.NewRegistry(); RegisterTaskGraphTools(other, g.runner, func() LLMSettings { return g.cfg }, func(context.Context) string { return "someone-else" }) != nil {
		t.Fatal("register")
	} else if out, _ := other.InvokeJSON(context.Background(), "get_task_graph", `{}`); strings.Contains(out, "结果A") {
		t.Errorf("another conversation must not read this graph: %q", out)
	}
}

func TestGraphTokenBudgetSkipsWhatHasNotStarted(t *testing.T) {
	t.Setenv("AGENTGO_TASKGRAPH_MAX_TOKENS", "1")
	g := newGraphRig(t, func(body string) map[string]any { return answerByTask(body) })
	var seen atomic.Int64
	ctx := WithUsageObserver(context.Background(), usageFunc(func(p, c int) { seen.Add(int64(p + c)) }))
	rep, _, err := g.runner.StartTaskGraph(ctx, g.cfg, "mgr-g8", "", []TaskSpec{spec("a", "工程师"), spec("b", "分析师", "a")}, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := g.statuses(t, rep.Run.ID)
	if got["a"] != HandoffDone || got["b"] != TaskSkipped {
		t.Errorf("a spent the budget, so b is skipped: %v", got)
	}
	if seen.Load() == 0 {
		t.Error("the caller's own observer must still be told")
	}
}

type usageFunc func(prompt, completion int)

func (f usageFunc) ModelUsage(prompt, completion int) { f(prompt, completion) }

// The graph tools are held behind tool_search (the first turn has a byte budget): found by the manager where
// delegation is on, never offered in the read-only canvas.
func TestGraphToolsAreSearchableNotOnTheFirstTurnAndHiddenWhenReadOnly(t *testing.T) {
	g := newGraphRig(t, func(body string) map[string]any { return answerByTask(body) })
	reg := tools.NewRegistry()
	if err := RegisterTaskGraphTools(reg, g.runner, func() LLMSettings { return g.cfg }, func(context.Context) string { return "mgr-v" }); err != nil {
		t.Fatal(err)
	}
	decl := reg.Declarations()
	deep := SessionMode{Profile: ModeAssistant, Canvas: CanvasDeep}.toolAccessIn(true, decl)
	focused := SessionMode{Profile: ModeAssistant, Canvas: CanvasFocused}.toolAccessIn(true, decl)
	for _, name := range []string{runTaskGraphTool, getTaskGraphTool} {
		if got := deep.visibilityOf(name); got != toolSearchable {
			t.Errorf("%s in the deep canvas: want searchable, got %v", name, got)
		}
	}
	if got := focused.visibilityOf(runTaskGraphTool); got != toolHidden {
		t.Errorf("run_task_graph must not be offered in the read-only canvas, got %v", got)
	}
}
