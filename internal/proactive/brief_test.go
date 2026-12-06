package proactive

import (
	"strings"
	"testing"
	"time"
)

func TestSynthesizeDailyBrief(t *testing.T) {
	morning := time.Date(2026, 12, 6, 9, 0, 0, 0, time.Local)
	evening := time.Date(2026, 12, 6, 19, 0, 0, 0, time.Local)
	afternoon := time.Date(2026, 12, 6, 14, 0, 0, 0, time.Local)

	// Empty signals -> no brief emitted.
	if _, ok := SynthesizeDailyBrief("morning", WorldState{}, UserModel{}, nil, nil, nil, morning); ok {
		t.Fatal("expected no brief when all context signals are empty")
	}

	// Auto mode at 14:00 -> suppressed.
	if _, ok := SynthesizeDailyBrief("", WorldState{WorkspaceDirtyCount: 2}, UserModel{}, []string{"跟进重构"}, nil, nil, afternoon); ok {
		t.Fatal("expected afternoon auto brief to be skipped")
	}

	// Auto morning brief with goals + open loops + cron results.
	um := UserModel{Propositions: []UserProposition{{Category: "goal", Statement: "交付主动智能体闭环", Confidence: 0.9}}}
	b1, ok := SynthesizeDailyBrief("", WorldState{WorkspaceBranch: "main", WorkspaceDirtyCount: 3}, um, []string{"确认发布版本号"}, []string{"完善测试"}, []string{"夜间构建全绿"}, morning)
	if !ok || b1.Category != "daily_brief" || !strings.Contains(b1.Key, "brief|morning|") {
		t.Fatalf("unexpected morning brief: ok=%v %+v", ok, b1)
	}
	if !strings.Contains(b1.ExecutionPrompt, "夜间构建全绿") || !strings.Contains(b1.ExecutionPrompt, "确认发布版本号") {
		t.Fatalf("missing brief content: %s", b1.ExecutionPrompt)
	}

	// Auto EOD wrap-up brief.
	b2, ok := SynthesizeDailyBrief("", WorldState{WorkspaceBranch: "feat/x", WorkspaceDirtyCount: 5}, um, nil, []string{"代码审阅"}, nil, evening)
	if !ok || !strings.Contains(b2.Key, "brief|eod|") {
		t.Fatalf("unexpected EOD brief: ok=%v %+v", ok, b2)
	}
}
