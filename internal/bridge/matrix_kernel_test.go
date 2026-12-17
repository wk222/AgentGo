package bridge

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/capability"
	"agentgo/internal/matrixcore"
	"agentgo/internal/taskhub"
)

// The kernel lives on the Runtime: one gate per process, and a test must not
// leak what it admitted into the next one.

func withTestKernel(t *testing.T, maxDepth int) (*Runtime, *matrixcore.Kernel) {
	t.Helper()
	k := matrixcore.NewKernel(t.TempDir(), matrixcore.KernelConfig{MaxDepth: maxDepth, DedupWindow: time.Minute})
	rt := (&Runtime{dataDir: t.TempDir(), matrixHost: matrixHost{matrixKernel: k}}).bindHosts()
	rt.matrixKernelOnce.Do(func() {}) // mark the kernel as already wired
	return rt, k
}

func TestAnEventIsAdmittedOnceAndRecorded(t *testing.T) {
	rt, k := withTestKernel(t, 3)
	ev := capability.Event{Type: "workflow.done", Source: "wf1", SessionID: "s1", Payload: map[string]string{"output": "ok"}}
	o := agent.MatrixEventOrigin(ev.Type, ev.Source, ev.SessionID, ev.Payload)

	tk, err := rt.admitMatrixEvent(ev, o)
	if err != nil || tk == nil {
		t.Fatalf("first admit: %v, %v", tk, err)
	}
	rt.recordMatrixRun(ev, o, "supervisor", matrixcore.OutcomeRan, "", 120*time.Millisecond, 42)
	tk.Release()

	if _, err := rt.admitMatrixEvent(ev, o); err == nil {
		t.Fatal("the same event was admitted twice")
	}

	recs, err := rt.MatrixLedgerRecords(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("%d records, want 2 (the run and the refusal)", len(recs))
	}
	if recs[0].Outcome != matrixcore.OutcomeRan || recs[0].Tier != "supervisor" || recs[0].Chars != 42 {
		t.Fatalf("run record = %+v", recs[0])
	}
	if recs[1].Outcome != matrixcore.OutcomeRefused || !strings.Contains(recs[1].Reason, "already ran") {
		t.Fatalf("refusal record = %+v", recs[1])
	}
	if k.Ledger().Path() == "" {
		t.Fatal("the ledger has no path")
	}
}

func TestABurstOfEventsRunsOneAtATime(t *testing.T) {
	rt, _ := withTestKernel(t, 3)
	first := capability.Event{Type: "workflow.done", Source: "a", SessionID: "s"}
	second := capability.Event{Type: "workflow.done", Source: "b", SessionID: "s"}

	tk, err := rt.admitMatrixEvent(first, agent.MatrixEventOrigin(first.Type, first.Source, first.SessionID, nil))
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	defer tk.Release()

	if _, err = rt.admitMatrixEvent(second, agent.MatrixEventOrigin(second.Type, second.Source, second.SessionID, nil)); err == nil || !strings.Contains(err.Error(), "already holds") {
		t.Fatalf("second event = %v, want a busy refusal", err)
	}
}

func TestAFollowUpOfAFollowUpIsRefusedPastTheLimit(t *testing.T) {
	rt, _ := withTestKernel(t, 1)
	root := agent.MatrixEventOrigin("workflow.done", "wf", "s", nil)

	tk, err := rt.admitMatrixEvent(capability.Event{Type: "workflow.done", Source: "wf", SessionID: "s"}, root)
	if err != nil {
		t.Fatalf("depth 0: %v", err)
	}
	tk.Release()

	gen1 := root.Next()
	tk1, err := rt.admitMatrixEvent(capability.Event{Type: "workflow.done", Source: "wf", SessionID: "s"}, gen1)
	if err != nil {
		t.Fatalf("depth 1: %v", err)
	}
	tk1.Release()

	gen2 := gen1.Next()
	if _, err := rt.admitMatrixEvent(capability.Event{Type: "workflow.done", Source: "wf", SessionID: "s"}, gen2); err == nil {
		t.Fatal("depth 2 was admitted with a limit of 1")
	}
}

func TestPausedRunKeepsTheSessionUntilResume(t *testing.T) {
	rt, k := withTestKernel(t, 3)
	ev := capability.Event{Type: "workflow.done", Source: "wf", SessionID: "s"}
	o := agent.MatrixEventOrigin(ev.Type, ev.Source, ev.SessionID, nil)

	tk, err := rt.admitMatrixEvent(ev, o)
	if err != nil {
		t.Fatal(err)
	}
	k.Park(agent.MatrixCoordinatorSession, tk)

	other := capability.Event{Type: "workflow.done", Source: "other", SessionID: "s"}
	if _, err := rt.admitMatrixEvent(other, agent.MatrixEventOrigin(other.Type, other.Source, other.SessionID, nil)); err == nil {
		t.Fatal("a paused run let another event in; the resume checkpoint would be overwritten")
	}

	rt.resumeMatrixEvent()
	if _, err := rt.admitMatrixEvent(other, agent.MatrixEventOrigin(other.Type, other.Source, other.SessionID, nil)); err != nil {
		t.Fatalf("after resume: %v", err)
	}
}

// Re-queueing the coordinator's own summary as a task made the coordinator run
// its own output as instructions, which could publish another workflow result
// and start the loop again. The summary is published as an event instead.
func TestOrchestratedSummaryIsPublishedNotRequeued(t *testing.T) {
	bus := capability.NewBus()
	var got []capability.Event
	bus.Subscribe(func(ev capability.Event) { got = append(got, ev) })

	rt := (&Runtime{capBus: bus}).bindHosts()
	rt.publishMatrixOrchestrated(capability.Event{Type: "workflow.done", Source: "wf"}, "summary text", "")

	if len(got) != 1 {
		t.Fatalf("%d events published, want 1", len(got))
	}
	if got[0].Type != "matrix.orchestrated" || got[0].Payload["summary"] != "summary text" {
		t.Fatalf("event = %+v", got[0])
	}
}

func TestKernelIsBuiltOnDemandAndWritesUnderTheDataDir(t *testing.T) {
	rt := (&Runtime{dataDir: t.TempDir()}).bindHosts()
	path := rt.MatrixLedgerPath()
	if path == "" {
		t.Fatal("a runtime with a data dir should have a ledger path")
	}
	rt.admitMatrixEvent(capability.Event{Type: "workflow.done", Source: "wf"}, matrixcore.Origin{EventID: "e", RootID: "e"})
	if _, err := os.Stat(path); err != nil && !os.IsNotExist(err) {
		t.Fatalf("ledger path unusable: %v", err)
	}
	if path2 := rt.MatrixLedgerPath(); path2 != path {
		t.Fatalf("kernel rebuilt: %q then %q", path, path2)
	}
}

func TestAnEventFromInsideARunCarriesItsChainDepth(t *testing.T) {
	rt, _ := withTestKernel(t, 1)
	stamped := capability.Event{Type: "workflow.done", Source: "wf", SessionID: "s",
		Payload: map[string]string{"output": "x", matrixcore.KeyRoot: "r1", matrixcore.KeyDepth: "1"}}
	tk, err := rt.admitMatrixEvent(stamped, matrixOrigin(stamped))
	if err != nil {
		t.Fatalf("depth 1 must be admitted under a limit of 1: %v", err)
	}
	tk.Release()

	deeper := capability.Event{Type: "workflow.done", Source: "wf", SessionID: "s",
		Payload: map[string]string{"output": "x", matrixcore.KeyRoot: "r1", matrixcore.KeyDepth: "2"}}
	if _, err := rt.admitMatrixEvent(deeper, matrixOrigin(deeper)); err == nil || !strings.Contains(err.Error(), "too deep") {
		t.Fatalf("depth 2 = %v, want the depth refusal", err)
	}
}

func TestUnstampedEventsStillStartAtDepthZero(t *testing.T) {
	// Even the tightest limit lets a person's own workflow results through.
	rt, _ := withTestKernel(t, 0)
	ev := capability.Event{Type: "workflow.done", Source: "wf", SessionID: "s", Payload: map[string]string{"output": "x"}}
	tk, err := rt.admitMatrixEvent(ev, matrixOrigin(ev))
	if err != nil {
		t.Fatalf("a first-generation event was refused: %v", err)
	}
	tk.Release()
}

func TestThePromptHidesTheChainTags(t *testing.T) {
	ev := capability.Event{Type: "workflow.done", Source: "wf", SessionID: "s",
		Payload: map[string]string{"output": "x", matrixcore.KeyRoot: "r1", matrixcore.KeyDepth: "1"}}
	prompt := matrixEventPromptFromCapability(ev)
	if strings.Contains(prompt, matrixcore.KeyRoot) || strings.Contains(prompt, matrixcore.KeyDepth) {
		t.Fatalf("chain tags leaked into the prompt:\n%s", prompt)
	}
	if !strings.Contains(prompt, "wf") {
		t.Fatalf("the prompt lost the event itself:\n%s", prompt)
	}
}

func TestWakeKindsPassTheSameGate(t *testing.T) {
	rt, _ := withTestKernel(t, 3)
	first := taskhub.Task{ID: "job1", Kind: "cron", SessionID: "sess", Input: "do it"}

	_, release, err := rt.admitAutonomousWake(context.Background(), first)
	if err != nil {
		t.Fatalf("first tick: %v", err)
	}
	// A second tick for the same session while the first runs is refused.
	if _, _, err := rt.admitAutonomousWake(context.Background(), taskhub.Task{ID: "job2", Kind: "cron", SessionID: "sess", Input: "do it"}); err == nil || !strings.Contains(err.Error(), "already holds") {
		t.Fatalf("same-session tick = %v, want the busy refusal", err)
	}
	release()

	// The next tick is a fresh episode with a fresh budget, not a duplicate.
	if _, rel, err := rt.admitAutonomousWake(context.Background(), first); err != nil {
		t.Fatalf("next tick: %v", err)
	} else {
		rel()
	}
}

func TestTheWakeLedgerLineNamesTheKindAndStampsTheContext(t *testing.T) {
	rt, _ := withTestKernel(t, 3)

	ctx, release, err := rt.admitAutonomousWake(context.Background(), taskhub.Task{ID: "t1", Kind: "trigger", SessionID: "s", Input: "file appeared"})
	if err != nil {
		t.Fatal(err)
	}
	if o := matrixcore.OriginFrom(ctx); o.RootID == "" || o.Depth != 1 {
		t.Fatalf("the stamped origin is wrong: %+v — publications of this run must be depth 1 of its chain", o)
	}
	release()

	recs, err := rt.MatrixLedgerRecords(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].EventType != "trigger" || recs[0].Tier != "trigger" || recs[0].Outcome != matrixcore.OutcomeRan {
		t.Fatalf("records = %+v", recs)
	}
	if recs[0].Extra["input"] != "file appeared" {
		t.Fatalf("extra = %v", recs[0].Extra)
	}
}

func TestGateCoreSupervisorRefusesWhileTheSessionIsHeld(t *testing.T) {
	rt, _ := withTestKernel(t, 3)

	release, ok := rt.gateCoreSupervisor(context.Background())
	if !ok {
		t.Fatal("a free session must admit the summarize gate")
	}
	if _, ok2 := rt.gateCoreSupervisor(context.Background()); ok2 {
		t.Fatal("the gate admitted a second run on a held session")
	}
	release()
	if _, ok := rt.gateCoreSupervisor(context.Background()); !ok {
		t.Fatal("after release the session is free again")
	}
}

func TestMatrixFollowupEventCoversEveryAutonomousSource(t *testing.T) {
	for _, typ := range []string{"workflow.done", "tool.compiled", "app.registered", "heartbeat.goal_check", "job.completed", "app.runtime_error"} {
		if !matrixFollowupEvent(typ) {
			t.Errorf("%s is not covered", typ)
		}
	}
	// The pipeline's own result event must never re-enter it.
	if matrixFollowupEvent("matrix.orchestrated") {
		t.Error("matrix.orchestrated would close the loop again")
	}
	if matrixFollowupEvent("job.completed ") || matrixFollowupEvent("") {
		t.Error("prefix or empty confusion")
	}
}

func TestThePromptCarriesTheNewEventSurfaces(t *testing.T) {
	ev := capability.Event{Type: "job.completed", Source: "job_monitor", SessionID: "s",
		Payload: map[string]string{"name": "build", "status": "done", "exit_code": "0"}}
	prompt := matrixEventPromptFromCapability(ev)
	for _, want := range []string{"job", "build", "job_status", "done"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}

	goal := matrixEventPromptFromCapability(capability.Event{Type: "heartbeat.goal_check", Source: "heartbeat_manager",
		Payload: map[string]string{"goal": "让评测通过"}})
	if !strings.Contains(goal, "goal") || !strings.Contains(goal, "让评测通过") {
		t.Fatalf("goal prompt = %s", goal)
	}
}
