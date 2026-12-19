package bridge

import (
	"context"
	"strings"
	"testing"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/engine"
)

func endedGraph(session, status string) agent.GraphReport {
	return agent.GraphReport{
		Run:   agent.TeamRun{ID: "gr_test_1", SessionID: session, Status: status, Summary: "x"},
		Tasks: []agent.TeamTask{{LocalID: "a", Title: "任务", AgentName: "工程师", Status: agent.HandoffDone, Result: "好了"}},
	}
}

// A graph that ends in the background leaves a note and also gives the manager a turn to write the report.
func TestAGraphEndingInTheBackgroundGivesTheManagerATurn(t *testing.T) {
	rt, c := threadRuntime(t)
	rt.onGraphDone(context.Background(), endedGraph("mgr-wake", agent.HandoffDone))
	session, text := c.wait(t)
	if session != "mgr-wake" || !strings.Contains(text, "gr_test_1") || !strings.Contains(text, "[任务图结束]") {
		t.Errorf("the manager's conversation must be woken about this graph: %q %q", session, text)
	}

	rt.onGraphDone(context.Background(), endedGraph("mgr-wake", agent.HandoffFailed))
	if _, text := c.wait(t); !strings.Contains(text, "failed") {
		t.Errorf("a failed graph wakes the manager too, and says so: %q", text)
	}
}

func TestACanceledGraphOrASwitchedOffWakeLeavesTheManagerAlone(t *testing.T) {
	rt, c := threadRuntime(t)
	rt.onGraphDone(context.Background(), endedGraph("mgr-quiet", agent.HandoffCanceled))
	t.Setenv("AGENTGO_TASKGRAPH_WAKE", "0")
	rt.onGraphDone(context.Background(), endedGraph("mgr-quiet", agent.HandoffDone))
	select {
	case <-c.seen:
		t.Error("the person canceled it, or the switch is off: no turn may start")
	case <-time.After(3 * time.Second):
	}
}

// The answer of a wake-up turn is sent to the screen as it is written back, so an open window shows it without a reload.
func TestAWakeAnswerIsShownOnTheScreenAtOnce(t *testing.T) {
	rt, _ := threadRuntime(t)
	rt.showWakeAnswer("mgr-show", "任务图已完成，结果如下")
	var done *engine.Event
	for _, ev := range seenEngineEvents.of("mgr-show") {
		if ev.Type == engine.EventDone {
			e := ev
			done = &e
		}
	}
	if done == nil || done.Payload["resume"] != true {
		t.Fatalf("the screen must get a done event: %+v", seenEngineEvents.of("mgr-show"))
	}
	if msgs, _ := done.Payload["messages"].([]engine.Message); len(msgs) != 1 || !strings.Contains(msgs[0].Content, "任务图已完成") {
		t.Errorf("the done event must carry the answer: %+v", done.Payload["messages"])
	}
}
