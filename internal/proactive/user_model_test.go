package proactive

import (
	"testing"
	"time"
)

func TestUserModelStore_DecayFeedbackAndInfer(t *testing.T) {
	dir := t.TempDir()
	um := NewUserModelStore(dir)
	now := time.Unix(1_700_000_000, 0)

	m, err := um.Upsert([]UserProposition{
		{Category: "goal", Statement: "完成主动式智能体架构重构", Confidence: 0.7, Evidence: []string{"ask:r1"}},
		{Category: "habit", Statement: "改动 Go 代码后习惯先跑单元测试", Confidence: 0.75, Evidence: []string{"steer:s1"}},
	}, now)
	if err != nil || len(m.Propositions) != 2 {
		t.Fatalf("upsert failed: err=%v m=%+v", err, m)
	}

	goalID := m.Propositions[1].ID
	if m.Propositions[0].Category == "goal" {
		goalID = m.Propositions[0].ID
	}

	// Positive feedback raises confidence.
	before := um.Load(now)
	var beforeConf float64
	for _, p := range before.Propositions {
		if p.ID == goalID {
			beforeConf = p.Confidence
		}
	}
	if _, err := um.ApplyFeedback([]string{goalID}, true, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	afterPos := um.Load(now.Add(time.Minute))
	var afterPosConf float64
	for _, p := range afterPos.Propositions {
		if p.ID == goalID {
			afterPosConf = p.Confidence
		}
	}
	if afterPosConf <= beforeConf {
		t.Fatalf("positive feedback should increase confidence: before=%.2f after=%.2f", beforeConf, afterPosConf)
	}

	// Decay after 30 days drops non-pinned 7-day-decay goal significantly.
	decayed := um.Load(now.Add(30 * 24 * time.Hour))
	for _, p := range decayed.Propositions {
		if p.ID == goalID {
			t.Fatalf("7-day goal should decay below prune threshold after 30 days, got %.2f", p.Confidence)
		}
	}

	// Confirm pins and protects from decay.
	if _, err := um.Confirm(m.Propositions[0].ID, now); err != nil {
		t.Fatal(err)
	}
	afterConfirm := um.Load(now.Add(60 * 24 * time.Hour))
	if len(afterConfirm.Propositions) == 0 || !afterConfirm.Propositions[0].Pinned {
		t.Fatalf("pinned proposition should survive 60-day decay: %+v", afterConfirm.Propositions)
	}
}
