package bridge

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentgo/internal/core"
	"agentgo/internal/engine"
	"agentgo/internal/gateway"
	"agentgo/internal/governance"
	"agentgo/internal/proactive"
)

// These tests are about the connections, not the arithmetic: the first version
// of this feature passed every test in one process and showed "0 corrections"
// the first time a second process looked. Each test here crosses a seam that
// the earlier ones stayed inside.

// quiet stops the background scan from starting during a test that is not about
// scanning, so it cannot race the test's own cleanup.
func quiet(rt *Runtime) *proactiveLoop {
	p := rt.proactiveFor()
	p.mu.Lock()
	p.lastScan = time.Now()
	p.mu.Unlock()
	return p
}

// --- two processes --------------------------------------------------------------

func TestTheDesktopWritesAndTheCLIReads(t *testing.T) {
	t.Setenv("AGENTGO_PROACTIVE", "1")
	dir := t.TempDir()
	desktop := (&Runtime{dataDir: dir}).bindProactive()
	desktop.ObserveTurnEnded("s1", "r1")
	desktop.ObserveSteer("s1", "先跑测试")
	desktop.ObserveTurnEnded("s1", "r2")
	desktop.ObserveApprovalRejected("s1", "a1", "execute_bash", "太危险")

	// A different process over the same data dir, with no memory of the first.
	cli := (&Runtime{dataDir: dir}).bindProactive()
	f := cli.proactiveFriction(time.Now().Add(-time.Hour))
	if f.Steers != 1 || f.ApprovalRejections != 1 || f.Turns != 2 {
		t.Fatalf("the CLI saw %+v; this is the zero that memory-only observations produced", f)
	}
	doc, err := cli.ProactiveReportText(7)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc, "纠偏 2 次 / 2 轮") {
		t.Fatalf("report:\n%s", doc)
	}

	// And what the desktop writes after the CLI started still reaches a report
	// asked for later, because the report reads the log again.
	desktop.ObserveSteer("s2", "又纠偏了")
	doc, _ = cli.ProactiveReportText(7)
	if !strings.Contains(doc, "纠偏 3 次") {
		t.Fatalf("a later write did not reach the reader:\n%s", doc)
	}
	if !strings.Contains(doc, "观察日志：") {
		t.Fatalf("the report must say which file it read:\n%s", doc)
	}
}

// --- idempotent scanning --------------------------------------------------------

func TestAScanIsIdempotentAcrossPassesAndProcesses(t *testing.T) {
	rt := withProactive(t)
	for _, s := range []string{"s1", "s2"} {
		rt.ObserveApprovalRejected(s, "a-"+s, "execute_bash", "太危险")
	}
	first := rt.proactiveShadowPass()
	second := rt.proactiveShadowPass()
	third := rt.proactiveShadowPass()
	if len(first) != 1 || len(second) != 0 || len(third) != 0 {
		t.Fatalf("new candidates per pass = %d, %d, %d; want 1, 0, 0", len(first), len(second), len(third))
	}
	if first[0].ID == "" {
		t.Fatal("a recorded candidate has no identity")
	}
	// The CLI scanning the same data dir must not write it a second time.
	cli := (&Runtime{dataDir: rt.dataDir}).bindProactive()
	if again := cli.proactiveShadowPass(); len(again) != 0 {
		t.Fatalf("a second process re-recorded %d candidates", len(again))
	}
	all, _ := rt.proactive.store.All()
	if len(all) != 1 {
		t.Fatalf("%d candidates on file, want 1", len(all))
	}
}

// A pattern that keeps recurring is one proposal, not a new one each time its
// count changes — its task text carries the count.
func TestAPatternThatGrowsIsStillOneCandidate(t *testing.T) {
	rt := withProactive(t)
	for _, s := range []string{"s1", "s2"} {
		rt.ObserveApprovalRejected(s, "a-"+s, "execute_bash", "太危险")
	}
	rt.proactiveShadowPass()
	rt.ObserveApprovalRejected("s3", "a-s3", "execute_bash", "太危险")
	if grown := rt.proactiveShadowPass(); len(grown) != 0 {
		t.Fatalf("a third refusal produced %d new candidates; it is the same proposal", len(grown))
	}
	all, _ := rt.proactive.store.All()
	if len(all) != 1 {
		t.Fatalf("%d candidates on file, want 1", len(all))
	}
}

// A candidate must cite observations that exist, in the log, by id.
func TestAPatternCandidateCitesRealObservationIDs(t *testing.T) {
	rt := withProactive(t)
	for _, s := range []string{"s1", "s2"} {
		rt.ObserveApprovalRejected(s, "a-"+s, "execute_bash", "太危险")
	}
	got := rt.proactiveShadowPass()
	if len(got) != 1 {
		t.Fatalf("%d candidates", len(got))
	}
	known := map[string]bool{}
	for _, o := range rt.proactive.snapshot() {
		known[o.ID] = true
	}
	if len(got[0].Evidence) != 2 {
		t.Fatalf("evidence = %v, want the two refusals", got[0].Evidence)
	}
	for _, id := range got[0].Evidence {
		if !known[id] {
			t.Fatalf("evidence %q is not an observation", id)
		}
	}
}

// --- the shared funnel ----------------------------------------------------------

// Every way a person can talk to the agent ends in runEngineTurn. The first
// version recorded at one transport and the desktop's streaming path never
// reached it, so the app people actually use contributed nothing.
func TestEveryTransportIsObservedAtTheSharedFunnel(t *testing.T) {
	t.Setenv("AGENTGO_PROACTIVE", "1")
	rt := turnProtocolRuntime(t, &turnProtocolPeer{})
	quiet(rt)

	g := NewRuntimeGateway(rt, nil)
	if _, err := g.StreamChat(context.Background(), gateway.ChatRequest{SessionID: "t-gateway", Message: "你好"},
		func(string, []byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	svc := &AppService{rt: rt}
	svc.RunEngineSync(EinoEngineID, "t-desktop", "你好", nil, engine.SinkFunc(func(engine.Event) {}))
	svc.RunEngineSync(EinoEngineID, "t-stream", "你好", nil, engine.SinkFunc(func(engine.Event) {}))

	asks, ends := map[string]int{}, map[string]int{}
	for _, o := range rt.proactiveFor().snapshot() {
		switch o.Kind {
		case proactive.KindUserAsked:
			asks[o.SessionID]++
		case proactive.KindTurnEnded:
			ends[o.SessionID]++
		}
	}
	for _, sid := range []string{"t-gateway", "t-desktop", "t-stream"} {
		if asks[sid] != 1 || ends[sid] != 1 {
			t.Errorf("%s: %d asks and %d finished turns recorded, want 1 and 1", sid, asks[sid], ends[sid])
		}
	}
}

// stoppedEngine is a turn the person ended with the stop button: the caller's
// context is cancelled and the engine reports an error as a result.
type stoppedEngine struct{ cancel context.CancelFunc }

func (stoppedEngine) ID() string { return "stopped" }
func (e stoppedEngine) Run(context.Context, engine.RunRequest, engine.Emitter) (engine.RunResult, error) {
	e.cancel()
	return engine.RunResult{Error: "context canceled"}, nil
}

func TestAFailedTurnIsRecordedButAStopIsNot(t *testing.T) {
	t.Setenv("AGENTGO_PROACTIVE", "1")
	s, sid := newLoggedService(t, runLogEngine{failure: "boom"})
	quiet(s.rt)

	s.runEngineTurn(context.Background(), engine.RunRequest{Engine: "runlog", SessionID: sid, Input: "go"}, nil)
	f := s.rt.proactiveFriction(time.Now().Add(-time.Hour))
	if f.TaskFailures != 1 || f.Turns != 1 {
		t.Fatalf("after a failing turn: %+v", f)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.rt.engineRouter.Register(stoppedEngine{cancel: cancel})
	s.runEngineTurn(ctx, engine.RunRequest{Engine: "stopped", SessionID: sid, Input: "go"}, nil)
	f = s.rt.proactiveFriction(time.Now().Add(-time.Hour))
	if f.TaskFailures != 1 {
		t.Fatalf("a turn the person stopped was recorded as the agent failing: %+v", f)
	}
	if f.Turns != 2 {
		t.Fatalf("the stopped turn still happened: %+v", f)
	}
}

// --- what the log must never hold ------------------------------------------------

// leakyEngine fails with an error that echoes a credential, the way an upstream
// error can echo a URL or a header.
type leakyEngine struct{ msg string }

func (leakyEngine) ID() string { return "leaky" }
func (e leakyEngine) Run(context.Context, engine.RunRequest, engine.Emitter) (engine.RunResult, error) {
	return engine.RunResult{Error: e.msg}, nil
}

// The observation log is plaintext on disk. Tool arguments are where a command
// line carries a token, and an upstream error can echo a URL with a key; nothing
// in the loop reads either, so neither may be written. The secrets here travel
// the real paths (a real refusal, a real failed turn) and must not arrive.
func TestTheLogNeverHoldsToolArgumentsOrErrorText(t *testing.T) {
	t.Setenv("AGENTGO_PROACTIVE", "1")
	g := newResumeRig(t)
	dir := t.TempDir()
	g.s.rt.dataDir = dir
	quiet(g.s.rt)
	const secret = "sk-live-SECRET-TOKEN-123"

	req := governance.NewApprovalRequest(string(governance.KindToolApproval), "test", "Approve execute_bash", "risk")
	if err := g.queue.CreateRequest(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	g.s.rt.pending.Set(core.PendingRun{
		SessionID: g.sid, UserText: "do it", ToolName: "execute_bash",
		Arguments:  `{"command":"curl -H 'Authorization: Bearer ` + secret + `' https://example.test"}`,
		ApprovalID: req.ID, InterruptID: "ic-" + req.ID,
	})
	resolve(g, context.Background(), req.ID, false)

	g.s.rt.engineRouter.Register(leakyEngine{msg: "upstream said: https://api.example.test/v1?key=" + secret})
	g.s.runEngineTurn(context.Background(), engine.RunRequest{Engine: "leaky", SessionID: g.sid, Input: "go"}, nil)

	raw, err := os.ReadFile(filepath.Join(dir, "proactive", "observations.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(raw)
	// Not vacuous: both events were recorded.
	for _, kind := range []string{`"kind":"approval_rejected"`, `"kind":"task_failed"`} {
		if !strings.Contains(log, kind) {
			t.Fatalf("%s was not recorded:\n%s", kind, log)
		}
	}
	if strings.Contains(log, secret) || strings.Contains(log, "Bearer") || strings.Contains(log, "api.example.test") {
		t.Fatalf("a credential reached the plaintext log:\n%s", log)
	}
}

// The model's own phrase is data about the model, not the person's words.
func TestAGateHitKeepsTheModelsPhraseOutOfText(t *testing.T) {
	rt := withProactive(t)
	rt.ObserveGateHit("s1", "self_admitted_unfinished", "修复尚未完成")
	for _, o := range rt.proactive.snapshot() {
		if o.Kind != proactive.KindGateHit {
			continue
		}
		if o.Text != "" || o.Subject != "self_admitted_unfinished" || o.Detail["evidence"] != "修复尚未完成" {
			t.Fatalf("gate hit = %+v: Text must stay empty, the kind is the subject, the phrase is detail", o)
		}
		return
	}
	t.Fatal("no gate hit recorded")
}

// --- when the scan runs ---------------------------------------------------------

func TestTheBackgroundScanRunsOnlyOnNewsAndNeverTwice(t *testing.T) {
	rt := withProactive(t)
	p := rt.proactiveFor()
	if rt.proactiveMaybeScan() != nil {
		t.Fatal("scanned with nothing observed")
	}
	rt.ObserveSteer("s1", "x")
	done := rt.proactiveMaybeScan()
	if done == nil {
		t.Fatal("did not scan after something new was observed")
	}
	<-done

	rt.ObserveSteer("s1", "y")
	if rt.proactiveMaybeScan() != nil {
		t.Fatal("scanned again inside the throttle window")
	}

	p.mu.Lock()
	p.scanEvery = 0
	p.scanning = true // a scan is already running
	p.mu.Unlock()
	if rt.proactiveMaybeScan() != nil {
		t.Fatal("started a second scan while one was running")
	}
	p.mu.Lock()
	p.scanning = false
	p.mu.Unlock()
	done = rt.proactiveMaybeScan()
	if done == nil {
		t.Fatal("did not scan once the throttle opened")
	}
	<-done
}

// --- the model pass -------------------------------------------------------------

const modelAnswer = `{"candidates":[{"task":"把测试命令写进工作约定","evidence":["E1","E2"],` +
	`"can":0.9,"want":0.7,"benefit_secs":120,"interrupt":1,"risk":"low","reversible":true}]}`

func addSteers(p *proactiveLoop, n int, at int64) {
	for i := 0; i < n; i++ {
		p.observe(proactive.Observation{
			Kind: proactive.KindSteer, SessionID: "s1",
			Text: fmt.Sprintf("纠偏 %d@%d", i, at), At: at + int64(i),
		})
	}
}

func TestTheModelPassSpendsItsBudgetOncePerHourAcrossRestarts(t *testing.T) {
	rt := withProactive(t)
	p := rt.proactiveFor()
	base := time.Now().Unix()
	addSteers(p, 4, base)

	calls, lastUser := 0, ""
	complete := func(_ context.Context, _, user string) (string, error) {
		calls++
		lastUser = user
		return modelAnswer, nil
	}
	ctx := context.Background()
	now := time.Unix(base+10, 0)

	res := rt.proactiveGenerate(ctx, complete, now, ScanResult{})
	if !res.ModelRan || len(res.Model) != 1 || calls != 1 {
		t.Fatalf("first pass: %+v calls=%d", res, calls)
	}
	if res.Model[0].At != now.Unix() || res.Model[0].Stage != proactive.StageRecord {
		t.Fatalf("a model candidate is stamped when the model looked and recorded, never shown: %+v", res.Model[0])
	}

	addSteers(p, 5, base+100) // plenty of news, but inside the hour
	res = rt.proactiveGenerate(ctx, complete, now.Add(30*time.Minute), ScanResult{})
	if res.ModelRan || calls != 1 || !strings.Contains(res.Skipped, "per hour") {
		t.Fatalf("inside the hour: %+v calls=%d", res, calls)
	}

	// A restarted process has no memory of the call and must obey the same budget.
	restarted := (&Runtime{dataDir: rt.dataDir}).bindProactive()
	res = restarted.proactiveGenerate(ctx, complete, now.Add(30*time.Minute), ScanResult{})
	if res.ModelRan || calls != 1 {
		t.Fatalf("a restart reset the budget: %+v calls=%d", res, calls)
	}

	// An hour on, with news: it runs, is told what was already proposed, and a
	// repeat of it is recorded once.
	res = rt.proactiveGenerate(ctx, complete, now.Add(61*time.Minute), ScanResult{})
	if !res.ModelRan || calls != 2 {
		t.Fatalf("an hour later: %+v calls=%d", res, calls)
	}
	if !strings.Contains(lastUser, "把测试命令写进工作约定") {
		t.Fatalf("the model was not told what it had already proposed:\n%s", lastUser)
	}
	if len(res.Model) != 0 {
		t.Fatalf("the same proposal was recorded again: %+v", res.Model)
	}
	if all, _ := p.store.All(); len(all) != 1 {
		t.Fatalf("%d candidates on file, want 1", len(all))
	}

	// Two new corrections are not enough for another call.
	addSteers(p, 2, base+1000)
	res = rt.proactiveGenerate(ctx, complete, now.Add(130*time.Minute), ScanResult{})
	if res.ModelRan || calls != 2 || !strings.Contains(res.Skipped, "2") {
		t.Fatalf("with too little news: %+v calls=%d", res, calls)
	}
}

func TestAModelAnswerWithoutEvidenceNeverBecomesACandidate(t *testing.T) {
	rt := withProactive(t)
	p := rt.proactiveFor()
	addSteers(p, 4, time.Now().Unix())
	complete := func(context.Context, string, string) (string, error) {
		return `{"candidates":[{"task":"凭空的建议","evidence":["E99"],"can":0.99,"want":0.99,"benefit_secs":3600}]}`, nil
	}
	res := rt.proactiveGenerate(context.Background(), complete, time.Now(), ScanResult{})
	if !res.ModelRan || len(res.Model) != 0 || res.Gen.DroppedNoEvidence != 1 {
		t.Fatalf("%+v", res)
	}
	if all, _ := p.store.All(); len(all) != 0 {
		t.Fatalf("an unsupported proposal reached the ledger: %+v", all)
	}
}

func TestAFailingModelIsNotCalledAgainUntilTheHourIsUp(t *testing.T) {
	rt := withProactive(t)
	p := rt.proactiveFor()
	base := time.Now().Unix()
	addSteers(p, 4, base)
	calls := 0
	broken := func(context.Context, string, string) (string, error) { calls++; return "", fmt.Errorf("502") }
	ctx := context.Background()
	now := time.Unix(base+10, 0)

	res := rt.proactiveGenerate(ctx, broken, now, ScanResult{})
	if !res.ModelRan || res.Error == "" {
		t.Fatalf("%+v", res)
	}
	rt.proactiveGenerate(ctx, broken, now.Add(10*time.Minute), ScanResult{})
	rt.proactiveGenerate(ctx, broken, now.Add(20*time.Minute), ScanResult{})
	if calls != 1 {
		t.Fatalf("a failing endpoint was called %d times in 20 minutes", calls)
	}
	// The failure did not consume the news: the next try still sees it.
	good := func(context.Context, string, string) (string, error) { calls++; return modelAnswer, nil }
	res = rt.proactiveGenerate(ctx, good, now.Add(61*time.Minute), ScanResult{})
	if !res.ModelRan || len(res.Model) != 1 {
		t.Fatalf("after the hour: %+v", res)
	}
}

func TestTheModelPassIsOffUnlessAskedFor(t *testing.T) {
	rt := withProactive(t)
	t.Setenv("AGENTGO_PROACTIVE_LLM", "0")
	addSteers(rt.proactiveFor(), 4, time.Now().Unix())
	res := rt.proactiveScan(nil)
	if res.ModelRan || !strings.Contains(res.Skipped, "AGENTGO_PROACTIVE_LLM") {
		t.Fatalf("the model pass ran without its switch: %+v", res)
	}
}

// --- calibration reaches the report and the judge --------------------------------

func TestCalibrationShowsInTheReportAndChangesTheJudgement(t *testing.T) {
	rt := withProactive(t)
	p := rt.proactiveFor()
	now := time.Now()
	// 25 candidates that said "90% they want this", all over a week old, none of
	// which the person ever asked for.
	for i := 0; i < 25; i++ {
		if err := p.store.Record(proactive.Delivery{
			ID: fmt.Sprintf("c-old-%d", i), At: now.Add(-9 * 24 * time.Hour).Unix(),
			Stage: proactive.StageRecord, Task: fmt.Sprintf("无关任务编号%d", i),
			Can: 0.9, Want: 0.9, Action: "deliver",
		}); err != nil {
			t.Fatal(err)
		}
	}
	doc, err := rt.ProactiveReportText(7)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"校准（影子回放）：已有结果 25 个", "Want：n=25", "ECE 0.900", "已用于判决", "候选账本：25 个"} {
		if !strings.Contains(doc, want) {
			t.Fatalf("report is missing %q:\n%s", want, doc)
		}
	}

	// The next candidate that says 90% is judged on what that number has been
	// worth, while the ledger keeps the raw figure the calibration is checked against.
	got := p.record([]proactive.Candidate{{
		Task: "又一个自信的提议", Evidence: []string{"o1"}, Can: 0.9, Want: 0.9, BenefitSecs: 600,
		Cost: proactive.Cost{Interrupt: 1, ReviewSecs: 5, Risk: proactive.RiskLow}, Reversible: true,
	}}, now)
	if len(got) != 1 {
		t.Fatalf("recorded %d", len(got))
	}
	d := got[0]
	if d.Want != 0.9 {
		t.Fatalf("the raw prediction was overwritten: %v", d.Want)
	}
	if d.WantUsed > 0.2 || d.Action != string(proactive.ActionAbstain) {
		t.Fatalf("a 90%% that has been right 0%% of the time still drove a decision: %+v", d)
	}
}
