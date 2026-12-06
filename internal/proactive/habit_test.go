package proactive

import (
	"testing"
	"time"
)

func TestDetectHabitPromotions(t *testing.T) {
	now := time.Unix(1_700_001_000, 0)

	deliveries := []Delivery{
		{ID: "d1", Key: "weekly_report", Task: "每周五整理周报并汇总进展", Verdict: "accepted", Payload: map[string]string{"execution_prompt": "汇总本周 git log 与待办生成周报"}},
		{ID: "d2", Key: "weekly_report", Task: "每周五整理周报并汇总进展", Verdict: "accepted"},
		{ID: "d3", Key: "other", Task: "检查依赖更新", Verdict: "accepted"},
		{ID: "d4", Key: "ignored_pattern", Task: "备份日志", Verdict: "ignored"},
		{ID: "d5", Key: "ignored_pattern", Task: "备份日志", Verdict: "ignored"},
		{ID: "d6", Key: "ignored_pattern", Task: "备份日志", Verdict: "ignored"},
	}

	// Below minAccepts=3: none yet.
	if got := DetectHabitPromotions(deliveries, nil, 3, now); len(got) != 0 {
		t.Fatalf("expected 0 promotions below threshold, got %+v", got)
	}

	// Third accept crosses threshold.
	deliveries = append(deliveries, Delivery{ID: "d7", Key: "weekly_report", Task: "每周五整理周报并汇总进展", Verdict: "accepted"})
	got := DetectHabitPromotions(deliveries, nil, 3, now)
	if len(got) != 1 {
		t.Fatalf("expected 1 promotion, got %d: %+v", len(got), got)
	}
	if got[0].Category != "habit_promote" || got[0].ActionBinding != "habit_promote" || got[0].ActionTarget != "weekly_report" {
		t.Fatalf("unexpected promotion item: %+v", got[0])
	}
	if got[0].ActionInput != "汇总本周 git log 与待办生成周报" {
		t.Fatalf("expected carried prompt, got %q", got[0].ActionInput)
	}

	// Already promoted: do not emit duplicate.
	deliveriesWithPromo := append(deliveries, Delivery{
		ID:       "hp-1",
		Category: "habit_promote",
		Key:      "habit_promote|weekly_report",
		Task:     "你已连续采纳 3 次...",
		Payload:  map[string]string{"action_target": "weekly_report"},
	})
	if dup := DetectHabitPromotions(deliveriesWithPromo, nil, 3, now); len(dup) != 0 {
		t.Fatalf("expected already promoted cluster to be skipped, got %+v", dup)
	}
}
