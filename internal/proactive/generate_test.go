package proactive

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func fixedAnswer(s string) Completer {
	return func(context.Context, string, string) (string, error) { return s, nil }
}

func signal(session, text string, at int64) Observation {
	return NewObservation(Observation{Kind: KindSteer, SessionID: session, Text: text, At: at})
}

func TestACandidateMustCiteWhatItWasShown(t *testing.T) {
	obs := []Observation{signal("s1", "先跑测试", 100), signal("s2", "先跑测试", 200)}
	g := Generator{Complete: fixedAnswer(`{"candidates":[
		{"task":"改代码前先跑测试","evidence":["E1","E2"],"can":0.9,"want":0.7},
		{"task":"凭空的建议","evidence":["E99"],"can":0.9,"want":0.9},
		{"task":"没有依据的建议","evidence":[],"can":0.9,"want":0.9}]}`)}
	got, stats, err := g.Generate(context.Background(), obs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Task != "改代码前先跑测试" {
		t.Fatalf("kept %+v, want only the candidate that cites real observations", got)
	}
	if stats.Proposed != 3 || stats.Kept != 1 || stats.DroppedNoEvidence != 2 {
		t.Fatalf("stats = %+v", stats)
	}
	// The evidence handed on is the real observation ids, not the aliases.
	if len(got[0].Evidence) != 2 || got[0].Evidence[0] != obs[0].ID || got[0].Evidence[1] != obs[1].ID {
		t.Fatalf("evidence = %v, want the two observation ids %s %s", got[0].Evidence, obs[0].ID, obs[1].ID)
	}
}

func TestAnAnswerInsideAFenceOrProseIsStillRead(t *testing.T) {
	obs := []Observation{signal("s1", "x", 100)}
	g := Generator{Complete: fixedAnswer("好的，结果如下：\n```json\n{\"candidates\":[{\"task\":\"做 x\",\"evidence\":[\"E1\"]}]}\n```\n")}
	got, _, err := g.Generate(context.Background(), obs, nil)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	g.Complete = fixedAnswer(`[{"task":"做 y","evidence":["E1"]}]`)
	got, _, _ = g.Generate(context.Background(), obs, nil)
	if len(got) != 1 || got[0].Task != "做 y" {
		t.Fatalf("a bare array was not read: %+v", got)
	}
}

// A sloppy answer must degrade into silence, never into a confident proposal.
func TestSloppyNumbersDegradeToSilence(t *testing.T) {
	obs := []Observation{signal("s1", "x", 100)}
	g := Generator{Complete: fixedAnswer(`{"candidates":[
		{"task":"没写概率","evidence":["E1"]},
		{"task":"字符串数字","evidence":["E1"],"can":"0.8","want":"0.6","benefit_secs":"90","interrupt":"1","risk":"LOW","reversible":"yes"},
		{"task":"越界","evidence":["E1"],"can":7,"want":-3,"benefit_secs":-5,"interrupt":99,"risk":"whatever"}]}`)}
	got, _, _ := g.Generate(context.Background(), obs, nil)
	if len(got) != 3 {
		t.Fatalf("kept %d, want 3", len(got))
	}
	missing, text, wild := got[0], got[1], got[2]
	if missing.Can != 0.5 || missing.Want != 0.3 || missing.Reversible || missing.Cost.Risk != RiskMid {
		t.Fatalf("missing fields did not take the cautious defaults: %+v", missing)
	}
	if d := Judge(missing, DefaultJudgeConfig()); d.Action != ActionAbstain {
		t.Fatalf("a candidate with no stated confidence was %s, want abstain", d.Action)
	}
	if text.Can != 0.8 || text.Want != 0.6 || text.BenefitSecs != 90 || text.Cost.Interrupt != 1 ||
		text.Cost.Risk != RiskLow || !text.Reversible {
		t.Fatalf("string-typed fields were not read: %+v", text)
	}
	if wild.Can != 1 || wild.Want != 0 || wild.BenefitSecs != 0 || wild.Cost.Interrupt != 5 || wild.Cost.Risk != RiskMid {
		t.Fatalf("out-of-range fields were not clamped: %+v", wild)
	}
}

func TestARepeatOfAnEarlierProposalIsDropped(t *testing.T) {
	obs := []Observation{signal("s1", "x", 100)}
	g := Generator{Complete: fixedAnswer(`{"candidates":[
		{"task":"运行 execute_bash 前先确认参数","evidence":["E1"]},
		{"task":"把测试命令写进工作约定","evidence":["E1"]}]}`)}
	got, stats, _ := g.Generate(context.Background(), obs, []string{"运行 execute_bash 前先确认参数"})
	if len(got) != 1 || got[0].Task != "把测试命令写进工作约定" || stats.DroppedRepeat != 1 {
		t.Fatalf("got %+v stats %+v", got, stats)
	}
}

func TestNothingWorthLookingAtMeansNoModelCall(t *testing.T) {
	calls := 0
	g := Generator{Complete: func(context.Context, string, string) (string, error) { calls++; return "{}", nil }}
	only := []Observation{NewObservation(Observation{Kind: KindTurnEnded, SessionID: "s1", At: 1})}
	if got, stats, err := g.Generate(context.Background(), only, nil); err != nil || got != nil || stats.Shown != 0 {
		t.Fatalf("got %v %+v %v", got, stats, err)
	}
	if calls != 0 {
		t.Fatalf("the model was called %d times with nothing to read", calls)
	}
}

func TestAModelErrorIsReturnedNotSwallowed(t *testing.T) {
	g := Generator{Complete: func(context.Context, string, string) (string, error) { return "", errors.New("boom") }}
	_, _, err := g.Generate(context.Background(), []Observation{signal("s1", "x", 1)}, nil)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

// The candidate is stamped with when the model looked. Stamping with the
// evidence time would let it "predict" something already asked for since.
func TestACandidateIsStampedWhenTheModelLooked(t *testing.T) {
	looked := time.Unix(5000, 0)
	g := Generator{Complete: fixedAnswer(`{"candidates":[{"task":"做 x","evidence":["E1"]}]}`), Now: func() time.Time { return looked }}
	got, _, _ := g.Generate(context.Background(), []Observation{signal("s1", "x", 100)}, nil)
	if len(got) != 1 || got[0].At != 5000 {
		t.Fatalf("At = %v, want 5000 (the moment of the look, not the evidence time 100)", got)
	}
}

func TestOnlyTheMostRecentWindowIsShownAndCitable(t *testing.T) {
	var obs []Observation
	for i := 0; i < 100; i++ {
		obs = append(obs, signal("s1", fmt.Sprintf("纠偏 %d", i), int64(1000+i)))
	}
	var prompt string
	g := Generator{Complete: func(_ context.Context, _, user string) (string, error) {
		prompt = user
		// E1 is the oldest *shown* observation, i.e. number 40 of 100.
		return `{"candidates":[{"task":"做 x","evidence":["E1"]}]}`, nil
	}}
	got, stats, _ := g.Generate(context.Background(), obs, nil)
	if stats.Shown != 60 {
		t.Fatalf("shown %d, want the 60 most recent", stats.Shown)
	}
	if !strings.Contains(prompt, "纠偏 40") || strings.Contains(prompt, "纠偏 39") {
		t.Fatalf("the window did not start at observation 40:\n%s", prompt)
	}
	if len(got) != 1 || got[0].Evidence[0] != obs[40].ID {
		t.Fatalf("E1 resolved to %v, want observation 40's id %s", got, obs[40].ID)
	}
}

func TestTheSessionIsKeptOnlyWhenTheEvidenceIsInOne(t *testing.T) {
	obs := []Observation{signal("s1", "a", 1), signal("s1", "b", 2), signal("s2", "c", 3)}
	g := Generator{Complete: fixedAnswer(`{"candidates":[
		{"task":"只在一个会话里","evidence":["E1","E2"]},
		{"task":"跨了会话","evidence":["E1","E3"]}]}`)}
	got, _, _ := g.Generate(context.Background(), obs, nil)
	if len(got) != 2 || got[0].SessionID != "s1" || got[1].SessionID != "" {
		t.Fatalf("sessions = %q, %q; a cross-session candidate has no single owner", got[0].SessionID, got[1].SessionID)
	}
}

func TestACopiedRealIDIsStillHonest(t *testing.T) {
	o := signal("s1", "x", 1)
	g := Generator{Complete: fixedAnswer(fmt.Sprintf(`{"candidates":[{"task":"做 x","evidence":["%s"]}]}`, o.ID))}
	got, _, _ := g.Generate(context.Background(), []Observation{o}, nil)
	if len(got) != 1 {
		t.Fatalf("a candidate citing a real observation id was dropped: %+v", got)
	}
}

func TestAtMostMaxCandidatesAreKept(t *testing.T) {
	obs := []Observation{signal("s1", "x", 1)}
	var items []string
	for _, w := range []string{"苹果", "香蕉", "葡萄", "西瓜", "橙子", "樱桃", "芒果"} {
		items = append(items, fmt.Sprintf(`{"task":"买%s","evidence":["E1"]}`, w))
	}
	g := Generator{Complete: fixedAnswer(`{"candidates":[` + strings.Join(items, ",") + `]}`)}
	got, _, _ := g.Generate(context.Background(), obs, nil)
	if len(got) != 5 {
		t.Fatalf("kept %d, want the cap of 5", len(got))
	}
}
