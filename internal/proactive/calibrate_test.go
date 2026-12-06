package proactive

import (
	"math"
	"testing"
	"time"
)

var calNow = time.Unix(10_000_000, 0)

func replayAt(ageDays float64, want, can float64, ask *Observation) Replay {
	at := calNow.Add(-time.Duration(ageDays*24) * time.Hour).Unix()
	return Replay{Candidate: Delivery{At: at, Want: want, Can: can}, LaterAsk: ask}
}

func TestAnOpenWindowIsPendingNotANo(t *testing.T) {
	c := Calibrate([]Replay{replayAt(1, 0.9, 0.9, nil)}, nil, calNow)
	if c.Pending != 1 || c.Resolved != 0 || c.Want.N != 0 {
		t.Fatalf("%+v: a candidate whose window is open and unmatched is not a 'no' yet", c)
	}
}

func TestAnUnmatchedCandidateAfterTheWholeWindowIsANo(t *testing.T) {
	c := Calibrate([]Replay{replayAt(8, 0.9, 0.9, nil)}, nil, calNow)
	if c.Resolved != 1 || c.Want.N != 1 || c.Want.Buckets["9"].Actual != 0 {
		t.Fatalf("%+v: an unmatched candidate past its window must count as a no", c)
	}
}

func TestAMatchedCandidateIsResolvedEarly(t *testing.T) {
	ask := &Observation{Kind: KindUserAsked, SessionID: "s1", At: calNow.Unix() - 3600}
	c := Calibrate([]Replay{replayAt(1, 0.4, 0.9, ask)}, nil, calNow)
	if c.Resolved != 1 || c.Pending != 0 || c.Want.Buckets["4"].Actual != 1 {
		t.Fatalf("%+v: a match is a yes the moment it exists, whatever the window", c)
	}
}

func TestWantIsCheckedAgainstWhatPeopleLaterAsked(t *testing.T) {
	var reps []Replay
	for i := 0; i < 25; i++ {
		var ask *Observation
		if i < 5 { // 5 of 25 were later asked for
			ask = &Observation{Kind: KindUserAsked, SessionID: "s", At: calNow.Unix() - 100}
		}
		reps = append(reps, replayAt(9, 0.9, 0.9, ask))
	}
	c := Calibrate(reps, nil, calNow)
	if c.Want.N != 25 || !c.Want.Ready() {
		t.Fatalf("N=%d ready=%v", c.Want.N, c.Want.Ready())
	}
	// Said 90%, was right 20% of the time: the track record must say so.
	if e := c.Want.ECE(); math.Abs(e-0.7) > 1e-9 {
		t.Fatalf("ECE = %.3f, want 0.7", e)
	}
	// Shrunk toward the prediction: (5 + 5*0.9)/(25+5) = 0.3167, not 0.2 and not 0.9.
	if a := c.Want.Adjust(0.9); math.Abs(a-9.5/30) > 1e-9 {
		t.Fatalf("Adjust(0.9) = %.4f, want %.4f", a, 9.5/30)
	}
	// A decile with no data is left alone.
	if a := c.Want.Adjust(0.1); math.Abs(a-0.1*5/(0+5)) > 1e-9 {
		t.Fatalf("Adjust(0.1) = %.4f, want it unchanged", a)
	}
}

func TestAdjustIsTheIdentityBelowTheMinimum(t *testing.T) {
	var cal Calibration
	for i := 0; i < MinCalibrationN-1; i++ {
		cal.Add(0.9, false)
	}
	if cal.Ready() || cal.Adjust(0.9) != 0.9 {
		t.Fatalf("a correction learned from %d points must not move a prediction", cal.N)
	}
}

func TestCanIsLabelledOnlyWhenTheFollowingTurnFinished(t *testing.T) {
	now := calNow.Unix()
	finished := Observation{Kind: KindUserAsked, SessionID: "s1", TurnID: "r1", At: now - 1000}
	unfinished := Observation{Kind: KindUserAsked, SessionID: "s2", TurnID: "r2", At: now - 1000}
	obs := []Observation{
		finished, unfinished,
		{Kind: KindTurnEnded, SessionID: "s1", TurnID: "r1", At: now - 900},
		// r2 never ended: the process was killed, or the person is still waiting.
	}
	c := Calibrate([]Replay{replayAt(1, 0.5, 0.9, &finished), replayAt(1, 0.5, 0.9, &unfinished)}, obs, calNow)
	if c.CanLabelled != 1 || c.Can.N != 1 {
		t.Fatalf("%+v: a turn not seen to finish has no label, clean or otherwise", c)
	}
	if c.Can.Buckets["9"].Actual != 1 {
		t.Fatalf("the finished, uncorrected turn must be a clean (true) label: %+v", c.Can.Buckets)
	}
}

func TestCleanTurnReadsTheAftermathUntilTheNextAsk(t *testing.T) {
	ask := Observation{Kind: KindUserAsked, SessionID: "s1", TurnID: "r1", At: 1000}
	end := Observation{Kind: KindTurnEnded, SessionID: "s1", TurnID: "r1", At: 1100}
	next := Observation{Kind: KindUserAsked, SessionID: "s1", TurnID: "r2", At: 2000}
	at := func(k Kind, s string, t int64) Observation { return Observation{Kind: k, SessionID: s, At: t} }

	cases := []struct {
		name      string
		obs       []Observation
		wantClean bool
		wantKnown bool
	}{
		{"nothing went wrong", []Observation{ask, end}, true, true},
		{"a steer during the turn", []Observation{ask, end, at(KindSteer, "s1", 1050)}, false, true},
		{"a refusal during the turn", []Observation{ask, end, at(KindApprovalRejected, "s1", 1050)}, false, true},
		{"a gate hit", []Observation{ask, end, at(KindGateHit, "s1", 1050)}, false, true},
		{"a rollback after the turn, before the next ask", []Observation{ask, end, at(KindRollback, "s1", 1500)}, false, true},
		{"a rollback after the next ask is the next turn's", []Observation{ask, end, next, at(KindRollback, "s1", 2500)}, true, true},
		{"another session's correction is not this turn's", []Observation{ask, end, at(KindSteer, "s2", 1050)}, true, true},
		{"a correction before the ask is not its aftermath", []Observation{ask, end, at(KindSteer, "s1", 900)}, true, true},
		{"never finished", []Observation{ask}, false, false},
		{"another session's finish is not this turn's", []Observation{ask, Observation{Kind: KindTurnEnded, SessionID: "s2", TurnID: "r1", At: 1100}}, false, false},
	}
	for _, c := range cases {
		clean, known := CleanTurn(ask, c.obs)
		if clean != c.wantClean || known != c.wantKnown {
			t.Errorf("%s: clean=%v known=%v, want clean=%v known=%v", c.name, clean, known, c.wantClean, c.wantKnown)
		}
	}
}

func TestCleanTurnWithoutATurnIDFallsBackToTheSessionWindow(t *testing.T) {
	ask := Observation{Kind: KindUserAsked, SessionID: "s1", At: 1000}
	obs := []Observation{ask, {Kind: KindTurnEnded, SessionID: "s1", At: 1100}}
	if clean, known := CleanTurn(ask, obs); !clean || !known {
		t.Fatalf("clean=%v known=%v", clean, known)
	}
}

func TestTheAftermathWindowIsBounded(t *testing.T) {
	ask := Observation{Kind: KindUserAsked, SessionID: "s1", TurnID: "r1", At: 1000}
	obs := []Observation{
		ask, {Kind: KindTurnEnded, SessionID: "s1", TurnID: "r1", At: 1100},
		// 7 hours later, with no ask in between: past the bound, not this turn's.
		{Kind: KindRollback, SessionID: "s1", At: 1000 + 7*3600},
	}
	if clean, known := CleanTurn(ask, obs); !clean || !known {
		t.Fatalf("clean=%v known=%v: a rollback a working day later is not this turn's aftermath", clean, known)
	}
}

func TestBucketRowsAreOrderedAndCarryMeans(t *testing.T) {
	var cal Calibration
	cal.Add(0.9, true)
	cal.Add(0.95, false)
	cal.Add(0.1, false)
	rows := cal.BucketRows()
	if len(rows) != 2 || rows[0].Decile != "1" || rows[1].Decile != "9" {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[1].N != 2 || math.Abs(rows[1].Predicted-0.925) > 1e-9 || rows[1].Actual != 0.5 {
		t.Fatalf("decile 9 = %+v", rows[1])
	}
}

func TestCalibrateWithVerdictsFoldsExplicitFeedback(t *testing.T) {
	ds := []Delivery{
		{ID: "shadow", Stage: StageRecord, Want: 0.7, Verdict: "accepted"},
		{ID: "inbox-1", Stage: StageInbox, Want: 0.8, Verdict: "accepted"},
		{ID: "inbox-2", Stage: StagePrepare, Want: 0.9, Verdict: "rejected"},
		{ID: "inbox-3", Stage: StageInbox, Want: 0.6, Verdict: "none"},
	}
	c := CalibrateWithVerdicts(nil, ds, nil, calNow)
	if c.Resolved != 2 || c.Want.N != 2 {
		t.Fatalf("expected 2 resolved verdicts from non-shadow deliveries, got %+v", c)
	}
	if c.Want.Buckets["8"].Actual != 1 || c.Want.Buckets["9"].Actual != 0 {
		t.Fatalf("unexpected buckets: %+v", c.Want.Buckets)
	}
}
