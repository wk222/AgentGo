package bridge

import (
	"context"
	"testing"

	"agentgo/internal/agent"
)

// A graph whose first task waits for the person and whose second has not started.
func (g *memberRig) waitingGraph(t *testing.T) (runID, handoffID string) {
	t.Helper()
	ctx := context.Background()
	_, hid := g.pause(t, memberToolArgs)
	run, err := g.store.CreateRun(ctx, g.parent, "整理再汇总", "hash-bridge", 3, []agent.TeamTask{
		{LocalID: "a", AgentName: "工程师", Title: "整理", Task: "x", DependsOn: []string{}},
		{LocalID: "b", AgentName: "工程师", Title: "汇总", Task: "y", DependsOn: []string{"a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := g.store.StartTask(ctx, run.ID+":a", hid); err != nil || !ok {
		t.Fatalf("start: %v %v", ok, err)
	}
	if err := g.store.FinishHandoff(ctx, hid, agent.HandoffWaiting, "等批准"); err != nil {
		t.Fatal(err)
	}
	if err := g.store.SetRunStatus(ctx, run.ID, agent.GraphWaiting, ""); err != nil {
		t.Fatal(err)
	}
	return run.ID, hid
}

func TestListTaskGraphsReturnsGraphsWithTheirTasks(t *testing.T) {
	g := newMemberRig(t)
	runID, _ := g.waitingGraph(t)

	got := g.s.ListTaskGraphs(10)
	graphs, _ := got["graphs"].([]taskGraphDTO)
	if got["success"] != true || len(graphs) != 1 || graphs[0].Run.ID != runID || len(graphs[0].Tasks) != 2 {
		t.Fatalf("the project's graph with both tasks: %v", got)
	}
	if st := graphs[0].Tasks[0].Status; st != agent.HandoffWaiting {
		t.Errorf("the screen must see the waiting task as waiting, got %q", st)
	}
}

func TestCancelTaskGraphStopsWaitingTasksCancelsTheRestAndClosesTheGraph(t *testing.T) {
	g := newMemberRig(t)
	runID, hid := g.waitingGraph(t)

	got := g.s.CancelTaskGraph(runID)
	if got["success"] != true || got["stopped"] != 1 {
		t.Fatalf("one waiting task is stopped: %v", got)
	}
	ctx := context.Background()
	tasks, _ := g.store.Tasks(ctx, runID)
	if tasks[0].Status != agent.HandoffCanceled || tasks[1].Status != agent.HandoffCanceled {
		t.Errorf("both tasks end canceled: %+v", tasks)
	}
	if h := g.handoff(t, hid); h.Status != agent.HandoffCanceled {
		t.Errorf("the waiting task's board record is canceled too: %+v", h)
	}
	if run, _, _ := g.store.GetRun(ctx, runID); run.Status != agent.HandoffCanceled {
		t.Errorf("the graph is closed as canceled: %+v", run)
	}
	if again := g.s.CancelTaskGraph(runID); again["success"] == true {
		t.Errorf("a closed graph cannot be canceled again: %v", again)
	}
	if bad := g.s.CancelTaskGraph("gr_nope"); bad["success"] == true {
		t.Errorf("an unknown graph cannot be canceled: %v", bad)
	}
}
