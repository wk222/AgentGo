package proactive

import (
	"testing"
)

func cand() Candidate {
	return Candidate{
		Task:        "把 logq 的 -format 参数补上 JSON 支持",
		Evidence:    []string{"session:s1", "observation:o1"},
		Can:         0.9,
		Want:        0.8,
		BenefitSecs: 300,
		Cost:        Cost{Interrupt: 2, ReviewSecs: 15, Risk: RiskLow},
		Reversible:  true,
	}
}

func TestAnInferenceWithoutEvidenceNeverActs(t *testing.T) {
	c := cand()
	c.Evidence = nil
	d := Judge(c, DefaultJudgeConfig())
	if d.Action != ActionAbstain {
		t.Fatalf("a candidate with no evidence was delivered: %+v", d)
	}
	if d.Reason == "" {
		t.Fatal("an abstain must carry a reason; silence without a record cannot be measured")
	}
}

func TestCannotDo_StaysSilentEvenWhenWanted(t *testing.T) {
	c := cand()
	c.Can = 0.2
	c.Want = 1.0
	d := Judge(c, DefaultJudgeConfig())
	if d.Action != ActionAbstain {
		t.Fatalf("recommending something we cannot do was allowed: %+v", d)
	}
}

func TestWantedAndWorthIt_IsDelivered(t *testing.T) {
	d := Judge(cand(), DefaultJudgeConfig())
	if d.Action != ActionDeliver {
		t.Fatalf("action = %s (%s), want deliver", d.Action, d.Reason)
	}
	if d.Utility <= 0 {
		t.Fatalf("utility = %v, want positive", d.Utility)
	}
}

func TestNotWorthTheInterruption_IsSilence(t *testing.T) {
	c := cand()
	c.BenefitSecs = 5 // saving five seconds is not worth stopping someone
	d := Judge(c, DefaultJudgeConfig())
	if d.Action != ActionAbstain {
		t.Fatalf("a five-second gain interrupted someone: %+v", d)
	}
}

func TestUncertainWant_AsksInsteadOfActing(t *testing.T) {
	c := cand()
	c.Want = 0.45
	c.BenefitSecs = 600
	d := Judge(c, DefaultJudgeConfig())
	if d.Action != ActionAsk {
		t.Fatalf("action = %s (%s), want ask when want is uncertain", d.Action, d.Reason)
	}
}

func TestIrreversibleWorkNeedsMoreCertainty(t *testing.T) {
	c := cand()
	c.Reversible = false
	c.Want = 0.7 // above DeliverWant, below AutonomousWant
	d := Judge(c, DefaultJudgeConfig())
	if d.Action != ActionAsk {
		t.Fatalf("action = %s (%s), want ask for irreversible work", d.Action, d.Reason)
	}
}

func TestCostPricesInterruptionAndRisk(t *testing.T) {
	quiet := Cost{Interrupt: 1, ReviewSecs: 5, Risk: RiskLow}.Seconds()
	loud := Cost{Interrupt: 5, ReviewSecs: 5, Risk: RiskHigh}.Seconds()
	if quiet != 5 {
		t.Fatalf("quiet cost = %v, want 5 (a digest line costs only review)", quiet)
	}
	if loud <= quiet+100 {
		t.Fatalf("loud cost = %v, quiet = %v: an interruption plus high risk must cost far more", loud, quiet)
	}
}

func TestClassifyDelivery_SeparatesHelpFromInducingWork(t *testing.T) {
	for _, tc := range []struct{ verdict, cf, want string }{
		{"accepted", "yes", ClassAccelerated},
		{"accepted", "no", ClassInduced},
		{"rejected", "unknown", ClassWasted},
		{"ignored", "unknown", ClassWasted},
		{"none", "no", ClassCorrectSilence},
		{"none", "yes", ClassMissed},
		{"accepted", "unknown", ""}, // accepted but replay has not decided yet
	} {
		if got := ClassifyDelivery(tc.verdict, tc.cf); got != tc.want {
			t.Errorf("ClassifyDelivery(%q,%q) = %q, want %q", tc.verdict, tc.cf, got, tc.want)
		}
	}
}

func TestCalibrationCountsAndScores(t *testing.T) {
	var c Calibration
	for i := 0; i < 10; i++ {
		c.Add(0.8, i < 8) // says 80%, happens 80%: perfectly calibrated
	}
	if c.N != 10 {
		t.Fatalf("n = %d", c.N)
	}
	if e := c.ECE(); e > 0.02 {
		t.Fatalf("ECE = %v for a perfectly calibrated stream", e)
	}
	if b := c.MeanBrier(); b > 0.2 {
		t.Fatalf("Brier = %v", b)
	}
}

func TestCalibrationPunishesOverconfidence(t *testing.T) {
	var confident, humble Calibration
	for i := 0; i < 10; i++ {
		confident.Add(0.95, i < 3) // says 95%, right 30%
		humble.Add(0.35, i < 3)    // says 35%, right 30%
	}
	if confident.MeanBrier() <= humble.MeanBrier() {
		t.Fatalf("overconfident Brier %v should be worse than humble %v",
			confident.MeanBrier(), humble.MeanBrier())
	}
	if confident.ECE() <= humble.ECE() {
		t.Fatalf("overconfident ECE %v should be worse than humble %v", confident.ECE(), humble.ECE())
	}
}

func TestTaskSimilarity_ContainmentScoresHigh(t *testing.T) {
	high := TaskSimilarity("把 logq 的 -format 参数补上 JSON 支持", "给 logq 加上 -format json")
	if high < 0.3 {
		t.Fatalf("related tasks scored %v, want at least 0.3", high)
	}
	low := TaskSimilarity("把 logq 的 -format 参数补上 JSON 支持", "帮我写一封邮件给客户")
	if low > 0.1 {
		t.Fatalf("unrelated tasks scored %v, want near zero", low)
	}
}

// Chinese has no spaces. Splitting on whitespace turned a whole sentence into
// one token, so every pair of Chinese tasks scored zero overlap and the replay
// matched nothing for the language most sessions are in.
func TestTaskSimilarityWorksWithoutSpaces(t *testing.T) {
	task := "运行 execute_bash 前先确认参数"
	if got := TaskSimilarity(task, "以后运行 execute_bash 前先确认参数"); got < 0.6 {
		t.Fatalf("near-identical Chinese tasks scored %v, want >= 0.6", got)
	}
	if got := TaskSimilarity(task, "以后执行 bash 前先问我参数"); got < 0.3 {
		t.Fatalf("a paraphrase scored %v, want >= 0.3", got)
	}
	if got := TaskSimilarity(task, "帮我写一封给客户的邮件"); got > 0.1 {
		t.Fatalf("an unrelated Chinese task scored %v, want near zero", got)
	}
}

func TestResolveStageAndInboxStore(t *testing.T) {
	if s := ResolveStage(Decision{Action: ActionDeliver, Want: 0.9}, StageRecord, true, 0.9); s != StageRecord {
		t.Fatalf("shadow cap must stay StageRecord, got %s", s)
	}
	if s := ResolveStage(Decision{Action: ActionDeliver, Want: 0.9}, StagePrepare, true, 0.9); s != StagePrepare {
		t.Fatalf("reversible high-can deliver should promote to prepare, got %s", s)
	}
	if s := ResolveStage(Decision{Action: ActionAsk, Want: 0.5}, StageInbox, true, 0.9); s != StageInbox {
		t.Fatalf("ask bounded by inbox should be StageInbox, got %s", s)
	}

	st := NewStore(t.TempDir())
	if wrote, err := st.RecordOnce(Delivery{ID: "d-shadow", Stage: StageRecord, Task: "shadow", At: 10}); err != nil || !wrote {
		t.Fatalf("record shadow: %v %v", wrote, err)
	}
	if wrote, err := st.RecordOnce(Delivery{ID: "d-inbox-1", Stage: StageInbox, Task: "task 1", At: 20}); err != nil || !wrote {
		t.Fatalf("record inbox 1: %v %v", wrote, err)
	}
	if wrote, err := st.RecordOnce(Delivery{ID: "d-inbox-2", Stage: StagePrepare, Task: "task 2", At: 30}); err != nil || !wrote {
		t.Fatalf("record inbox 2: %v %v", wrote, err)
	}

	unhandled, err := st.ListInbox(10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(unhandled) != 2 || unhandled[0].ID != "d-inbox-2" {
		t.Fatalf("expected 2 inbox items newest first, got %+v", unhandled)
	}

	updated, ok, err := st.SetVerdict("d-inbox-1", "accepted", "好用")
	if err != nil || !ok || updated.Verdict != "accepted" || updated.VerdictNote != "好用" {
		t.Fatalf("SetVerdict failed: ok=%v err=%v d=%+v", ok, err, updated)
	}

	unhandledAfter, _ := st.ListInbox(10, false)
	if len(unhandledAfter) != 1 || unhandledAfter[0].ID != "d-inbox-2" {
		t.Fatalf("expected 1 unhandled inbox item after verdict, got %+v", unhandledAfter)
	}
}
