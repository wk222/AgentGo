package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentgo/internal/proactive"
)

// The proactive loop is wired to events the runtime already produces. These
// tests exercise the path end to end without a model: observe, find a pattern,
// judge it, record it, and replay it against what the person later asked for.

func withProactive(t *testing.T) *Runtime {
	t.Helper()
	t.Setenv("AGENTGO_PROACTIVE", "1")
	dir := t.TempDir()
	rt := (&Runtime{dataDir: dir}).bindProactive()
	t.Cleanup(func() {
		// leave no state behind for the next test
		_ = os.RemoveAll(filepath.Join(dir, "proactive"))
	})
	return rt
}

func TestASteerBecomesAnObservation(t *testing.T) {
	rt := withProactive(t)
	rt.ObserveSteer("s1", "先跑测试再改代码")
	f := rt.proactiveFriction(time.Now().Add(-time.Hour))
	if f.Steers != 1 {
		t.Fatalf("steers = %d, want 1", f.Steers)
	}
}

// A person who has to steer the same way twice has steered twice. This test
// used to assert the opposite — that identical words dedupe — which is the bug
// that folded every finished turn of a session into one.
func TestTheSameWordsTwiceAreTwoCorrections(t *testing.T) {
	rt := withProactive(t)
	rt.ObserveSteer("s1", "先跑测试再改代码")
	rt.ObserveSteer("s1", "先跑测试再改代码") // the same words, same session
	f := rt.proactiveFriction(time.Now().Add(-time.Hour))
	if f.Steers != 2 {
		t.Fatalf("steers = %d, want 2: two corrections are two corrections", f.Steers)
	}
}

// The only dedupe is by the source's own name for the event: a decision that is
// delivered twice is still one refusal.
func TestADecisionDeliveredTwiceIsOneRefusal(t *testing.T) {
	rt := withProactive(t)
	rt.ObserveApprovalRejected("s1", "approval-1", "execute_bash", "太危险")
	rt.ObserveApprovalRejected("s1", "approval-1", "execute_bash", "太危险")
	rt.ObserveApprovalRejected("s1", "approval-2", "execute_bash", "太危险")
	f := rt.proactiveFriction(time.Now().Add(-time.Hour))
	if f.ApprovalRejections != 2 {
		t.Fatalf("refusals = %d, want 2 (approval-1 once, approval-2 once)", f.ApprovalRejections)
	}
}

// Three turns of one session are three turns. The per-turn rate every report
// divides by was wrong while the turn id was a content hash.
func TestThreeTurnsOfOneSessionAreThreeTurns(t *testing.T) {
	rt := withProactive(t)
	rt.ObserveTurnEnded("s1", "r1")
	rt.ObserveTurnEnded("s1", "r2")
	rt.ObserveTurnEnded("s1", "r3")
	rt.ObserveTurnEnded("s1", "r3") // the same run reported twice
	f := rt.proactiveFriction(time.Now().Add(-time.Hour))
	if f.Turns != 3 {
		t.Fatalf("turns = %d, want 3", f.Turns)
	}
}

func TestRepeatedCorrectionsAcrossSessionsBecomeAPattern(t *testing.T) {
	rt := withProactive(t)
	rt.ObserveApprovalRejected("s1", "a1", "execute_bash", "太危险")
	rt.ObserveApprovalRejected("s2", "a2", "execute_bash", "太危险")
	pats := rt.proactivePatterns(2, 2)
	if len(pats) != 1 {
		t.Fatalf("%d patterns, want 1", len(pats))
	}
	if pats[0].Count != 2 || !strings.Contains(pats[0].Objection, "execute_bash") {
		t.Fatalf("pattern = %+v", pats[0])
	}
}

func TestShadowPassRecordsButShowsNothing(t *testing.T) {
	rt := withProactive(t)
	for _, s := range []string{"s1", "s2", "s3"} {
		rt.ObserveApprovalRejected(s, "a-"+s, "execute_bash", "太危险")
	}
	out := rt.proactiveShadowPass()
	if len(out) == 0 {
		t.Fatal("no candidates were produced from a three-session pattern")
	}
	for _, d := range out {
		if d.Stage != proactive.StageRecord {
			t.Fatalf("a shadow candidate was staged as %q; nothing may be shown yet", d.Stage)
		}
		if len(d.Evidence) == 0 {
			t.Fatal("a candidate without evidence was recorded")
		}
		if d.Task == "" {
			t.Fatal("an empty task was recorded")
		}
	}
	// The record stage does not count as a delivery, so the metrics stay empty
	// until something is actually shown.
	m := rt.proactiveMetrics()
	if m.Delivered != 0 {
		t.Fatalf("shadow candidates counted as deliveries: %+v", m)
	}
}

func TestReplayFindsALaterAskThatMatches(t *testing.T) {
	rt := withProactive(t)
	// A shadow candidate about bash permission.
	for _, s := range []string{"s1", "s2"} {
		rt.ObserveApprovalRejected(s, "a-"+s, "execute_bash", "太危险")
	}
	cands := rt.proactiveShadowPass()
	if len(cands) == 0 {
		t.Fatal("no candidates")
	}
	// The person later asks for exactly this, in the same session. The candidate
	// was recorded moments ago, so the ask is stamped a moment after it.
	askAt := time.Now().Unix() + 60
	rt.proactive.mu.Lock()
	rt.proactive.obs = append(rt.proactive.obs, proactive.NewObservation(proactive.Observation{
		Kind: proactive.KindUserAsked, SessionID: "s1",
		Text: "以后运行 execute_bash 前先确认参数", At: askAt,
	}))
	rt.proactive.mu.Unlock()

	reps := rt.proactiveReplay()
	hits := 0
	for _, r := range reps {
		if r.LaterAsk != nil {
			hits++
		}
	}
	if hits == 0 {
		t.Fatalf("a matching later ask was not found: %+v", reps)
	}
}

func TestAnUnrelatedAskIsNotACounterfactual(t *testing.T) {
	rt := withProactive(t)
	for _, s := range []string{"s1", "s2"} {
		rt.ObserveApprovalRejected(s, "a-"+s, "execute_bash", "太危险")
	}
	cands := rt.proactiveShadowPass()
	if len(cands) == 0 {
		t.Fatal("no candidates")
	}
	askAt := time.Now().Unix() + 60
	rt.proactive.mu.Lock()
	rt.proactive.obs = append(rt.proactive.obs, proactive.NewObservation(proactive.Observation{
		Kind: proactive.KindUserAsked, SessionID: "s1",
		Text: "帮我写一封给客户的邮件", At: askAt,
	}))
	rt.proactive.mu.Unlock()

	reps := rt.proactiveReplay()
	for _, r := range reps {
		if r.LaterAsk != nil {
			t.Fatalf("an unrelated ask was counted as evidence: %+v", r)
		}
	}
}

func TestReportLeadsWithFrictionAndSaysHowToTurnItOn(t *testing.T) {
	rt := withProactive(t)
	rt.ObserveSteer("s1", "先跑测试")
	rt.ObserveTurnEnded("s1", "r1")
	doc, err := rt.ProactiveReportText(7)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc, "纠偏 1 次 / 1 轮") {
		t.Fatalf("the correction rate is missing:\n%s", doc)
	}
	if !strings.Contains(doc, "影子模式") {
		t.Fatalf("the report must say nothing is shown:\n%s", doc)
	}
}

func TestReportSaysOffWithoutTheSwitch(t *testing.T) {
	t.Setenv("AGENTGO_PROACTIVE", "0")
	rt := (&Runtime{dataDir: t.TempDir()}).bindProactive()
	doc, err := rt.ProactiveReportText(7)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(doc, "未开启") || !strings.Contains(doc, "AGENTGO_PROACTIVE=1") {
		t.Fatalf("a disabled report must say so and how to enable:\n%s", doc)
	}
}

// A rollback is the clearest statement that a turn was wrong, and the runtime
// already knows it happened when RollbackToTurn succeeds.
func TestARollbackIsRecordedAsACorrection(t *testing.T) {
	rt := withProactive(t)
	rt.ObserveRollback("s1", "cp_123")
	f := rt.proactiveFriction(time.Now().Add(-time.Hour))
	if f.Rollbacks != 1 {
		t.Fatalf("rollbacks = %d, want 1", f.Rollbacks)
	}
	// It is also a correction seed: the same scope undone twice is a pattern.
	rt.ObserveRollback("s2", "cp_123")
	pats := rt.proactivePatterns(2, 2)
	if len(pats) != 1 || pats[0].Kind != proactive.KindRollback {
		t.Fatalf("patterns = %+v, want one rollback pattern", pats)
	}
}

// The completion gate catches an unfinished answer before the person has to.
func TestAGateHitIsRecordedAsACorrection(t *testing.T) {
	rt := withProactive(t)
	rt.ObserveGateHit("s1", "self_admitted_unfinished", "修复尚未完成")
	f := rt.proactiveFriction(time.Now().Add(-time.Hour))
	if f.GateHits != 1 {
		t.Fatalf("gate hits = %d, want 1", f.GateHits)
	}
}
