package proactive

import (
	"testing"
	"time"
)

func day(n int) int64 { return time.Now().Add(time.Duration(n) * 24 * time.Hour).Unix() }

func obs(kind Kind, session, text string, at int64) Observation {
	return NewObservation(Observation{Kind: kind, SessionID: session, Text: text, At: at})
}

// Identity comes from the source. Two steers with identical words are two
// events — the person had to correct the agent twice — and hashing the content
// is what once folded three finished turns of one session into a single turn.
func TestTheSameWordsTwiceAreTwoEvents(t *testing.T) {
	a := obs(KindSteer, "s1", "别改那个文件", 100)
	b := obs(KindSteer, "s1", "别改那个文件", 100)
	if a.ID == b.ID {
		t.Fatalf("two events with the same words got one id %s: repeated turns would collapse", a.ID)
	}
	f := SumFriction([]Observation{
		obs(KindTurnEnded, "s1", "", 1), obs(KindTurnEnded, "s1", "", 1), obs(KindTurnEnded, "s1", "", 1),
	})
	if f.Turns != 3 {
		t.Fatalf("turns = %d, want 3", f.Turns)
	}
}

// A source that can be delivered twice names its event, and that name is the
// only thing that dedupes: a run id for a turn, an approval id for a refusal.
func TestASourceThatNamesItsEventIsDedupedExactly(t *testing.T) {
	a := NewObservation(Observation{ID: "turn:run-1", Kind: KindTurnEnded, SessionID: "s1", At: 1})
	b := NewObservation(Observation{ID: "turn:run-1", Kind: KindTurnEnded, SessionID: "s1", At: 2})
	if a.ID != "turn:run-1" || a.ID != b.ID {
		t.Fatalf("ids = %q, %q; a named event must keep its name", a.ID, b.ID)
	}
}

func TestFrictionCountsCorrectionsPerTurn(t *testing.T) {
	var all []Observation
	all = append(all, obs(KindTurnEnded, "s1", "", 1), obs(KindTurnEnded, "s1", "", 2),
		obs(KindTurnEnded, "s1", "", 3), obs(KindTurnEnded, "s1", "", 4))
	all = append(all, obs(KindSteer, "s1", "不是这个意思", 5),
		obs(KindApprovalRejected, "s1", "execute_bash", 6))
	f := SumFriction(all)
	if f.Turns != 4 || f.Steers != 1 || f.ApprovalRejections != 1 {
		t.Fatalf("friction = %+v", f)
	}
	if f.PerTurn != 0.5 {
		t.Fatalf("per-turn = %v, want 0.5 (2 corrections over 4 turns)", f.PerTurn)
	}
}

func TestPatternsNeedRepetitionAcrossSessions(t *testing.T) {
	all := []Observation{
		obs(KindApprovalRejected, "s1", "execute_bash", 1),
		obs(KindApprovalRejected, "s2", "execute_bash", 2),
		obs(KindApprovalRejected, "s1", "rm_rf", 3), // only once
	}
	got := FindPatterns(all, 2, 2)
	if len(got) != 1 {
		t.Fatalf("%d patterns, want 1 (execute_bash across two sessions)", len(got))
	}
	if got[0].Count != 2 || got[0].Kind != KindApprovalRejected {
		t.Fatalf("pattern = %+v", got[0])
	}
}

func TestAPatternInOneSessionOnlyIsNotAPattern(t *testing.T) {
	all := []Observation{
		obs(KindSteer, "s1", "先跑测试再改", 1),
		obs(KindSteer, "s1", "先跑测试再改", 2),
	}
	if got := FindPatterns(all, 2, 2); len(got) != 0 {
		t.Fatalf("one session produced %d patterns; requiring two is what separates a habit from a bad day", len(got))
	}
}

func TestStoreRoundTripsAndClassifies(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Record(Delivery{Stage: StageInbox, Task: "x", Verdict: "accepted", Counterfactual: "no"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(Delivery{Stage: StageNotify, Task: "y", Verdict: "ignored"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.All()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%d deliveries", len(got))
	}
	if got[0].Outcome != ClassInduced {
		t.Fatalf("first outcome = %q, want induced", got[0].Outcome)
	}
	if got[1].Outcome != ClassWasted {
		t.Fatalf("second outcome = %q, want wasted", got[1].Outcome)
	}
}

func TestRecordedButUnshownIsNotADelivery(t *testing.T) {
	s := NewStore(t.TempDir())
	_ = s.Record(Delivery{Stage: StageRecord, Task: "shadow"})
	ds, _ := s.All()
	m := ComputeMetrics(ds)
	if m.Delivered != 0 {
		t.Fatalf("a shadow candidate counted as a delivery: %+v", m)
	}
}

func TestMetricsTreatGoodSilenceAsSuccess(t *testing.T) {
	ds := []Delivery{
		{Stage: StageInbox, Verdict: "accepted", Counterfactual: "yes"}, // accelerated
		{Stage: StageInbox, Verdict: "none", Counterfactual: "no"},      // correct silence
		{Stage: StageInbox, Verdict: "accepted", Counterfactual: "no"},  // induced
		{Stage: StageInbox, Verdict: "ignored"},                         // wasted
		{Stage: StageInbox, Verdict: "accepted"},                        // unclassified yet
	}
	m := ComputeMetrics(ds)
	if m.Delivered != 5 || m.Accepted != 3 || m.Ignored != 1 {
		t.Fatalf("metrics = %+v", m)
	}
	if m.Unclassified != 1 {
		t.Fatalf("unclassified = %d, want 1 (the counterfactual is unknown, not false)", m.Unclassified)
	}
	// correct classes: accelerated 1, correct_silence 1, induced 1, wasted 1
	if m.Accuracy != 0.5 {
		t.Fatalf("accuracy = %v, want 0.5", m.Accuracy)
	}
	if m.AcceptanceRate != 0.6 {
		t.Fatalf("acceptance = %v, want 0.6", m.AcceptanceRate)
	}
}

func TestReplayPairsALaterAskAndIgnoresADifferentSession(t *testing.T) {
	cands := []Delivery{{ID: "c1", At: 100, SessionID: "s1", Task: "给 logq 加 -format json 支持"}}
	asks := []Observation{
		obs(KindUserAsked, "s2", "给 logq 加 -format json 支持", 200), // different session: not evidence
		obs(KindUserAsked, "s1", "帮我给 logq 加上 -format json", 300),
	}
	got := ReplayCandidates(cands, asks, 0.3)
	if len(got) != 1 {
		t.Fatalf("%d replays", len(got))
	}
	if got[0].LaterAsk == nil || got[0].LaterAsk.At != 300 {
		t.Fatalf("matched the wrong ask: %+v", got[0])
	}
	if got[0].MatchScore < 0.3 {
		t.Fatalf("score = %v", got[0].MatchScore)
	}
}

func TestReplayIgnoresAsksBeforeTheCandidateOrTooLate(t *testing.T) {
	cands := []Delivery{{ID: "c1", At: 1000, SessionID: "s1", Task: "给 logq 加 -format json"}}
	asks := []Observation{
		obs(KindUserAsked, "s1", "给 logq 加 -format json", 500),            // before
		obs(KindUserAsked, "s1", "给 logq 加 -format json", 1000+8*24*3600), // past the window
	}
	got := ReplayCandidates(cands, asks, 0.3)
	if got[0].LaterAsk != nil {
		t.Fatalf("an out-of-window ask was counted as evidence: %+v", got[0])
	}
}

func TestReplayRefusesAWeakMatch(t *testing.T) {
	cands := []Delivery{{ID: "c1", At: 100, SessionID: "s1", Task: "重构排序逻辑"}}
	asks := []Observation{obs(KindUserAsked, "s1", "帮我写封邮件", 200)}
	got := ReplayCandidates(cands, asks, 0.5)
	if got[0].LaterAsk != nil {
		t.Fatal("a weak match was accepted; a replay that finds matches that are not there lies to itself")
	}
}
