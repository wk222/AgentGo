package proactive

import (
	"testing"
	"time"
)

func TestEvaluateIntervention_ThreeBranchesAndTimingExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cfg := DefaultJudgeConfig()

	baseTask := DiscoveredTask{
		Candidate: Candidate{
			Task:        "整理未提交改动摘要",
			Evidence:    []string{"world:workspace_burst"},
			Can:         0.92,
			Want:        0.85,
			BenefitSecs: 240,
			Cost:        Cost{Interrupt: 1, ReviewSecs: 10, Risk: RiskLow},
			Reversible:  true,
		},
		ActionKind: "autonomous",
		ExpiresAt:  now.Add(30 * time.Minute).Unix(),
	}

	// 1. Expired -> Silence.
	expired := baseTask
	expired.ExpiresAt = now.Add(-1 * time.Minute).Unix()
	dExp := EvaluateIntervention(expired, TimingContext{}, cfg, true, now)
	if dExp.Branch != BranchSilence || !dExp.Expired {
		t.Fatalf("expired task should silence: %+v", dExp)
	}

	// 2. High timing cost (fullscreen / quiet hours / low benefit) -> Silence.
	dFS := EvaluateIntervention(DiscoveredTask{
		Candidate: Candidate{
			Task:        "提醒休息一下",
			Evidence:    []string{"world:dwell"},
			Can:         0.85,
			Want:        0.65,
			BenefitSecs: 100,
			Cost:        Cost{Interrupt: 2, ReviewSecs: 15, Risk: RiskLow},
			Reversible:  true,
		},
		ActionKind: "suggest",
	}, TimingContext{InFullscreen: true}, cfg, false, now)
	if dFS.Branch != BranchSilence {
		t.Fatalf("fullscreen low-benefit interruption should silence, got %+v", dFS)
	}

	// 3. Eligible autonomous task when autoAllowed=true -> Autonomous Execution.
	dAuto := EvaluateIntervention(baseTask, TimingContext{OSIdleSecs: 10}, cfg, true, now)
	if dAuto.Branch != BranchAutonomous || dAuto.Action != ActionAct {
		t.Fatalf("expected BranchAutonomous when autoAllowed=true, got %+v", dAuto)
	}

	// 4. Same task when autoAllowed=false -> Recommend (never silently act without opt-in).
	dRec := EvaluateIntervention(baseTask, TimingContext{OSIdleSecs: 10}, cfg, false, now)
	if dRec.Branch != BranchRecommend {
		t.Fatalf("expected BranchRecommend when autoAllowed=false, got %+v", dRec)
	}
}
