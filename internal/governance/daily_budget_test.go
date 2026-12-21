package governance

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestDefaultDailyBudgetIs300(t *testing.T) {
	if DefaultDailyBudget != 300 {
		t.Fatalf("DefaultDailyBudget = %v", DefaultDailyBudget)
	}
	for _, mode := range []string{"open", "balanced", "strict"} {
		if got := BuildPolicy(mode, "").MaxDailyBudget; got != DefaultDailyBudget {
			t.Errorf("%s: MaxDailyBudget = %v", mode, got)
		}
	}
	if got := DefaultPolicy().MaxDailyBudget; got != DefaultDailyBudget {
		t.Errorf("DefaultPolicy().MaxDailyBudget = %v", got)
	}
}

// 一次 critical 调用（invoke_subagent）记 100 个单位，日上限 300 点 = 300 次；第 301 次被拒。
func TestDailyBudgetAdmitsExactly300CriticalCalls(t *testing.T) {
	q := executionQueue(t, ":memory:")
	p := executionPolicy()
	ctx := context.Background()
	for i := 0; i < 300; i++ {
		if _, err := q.admitExecution(ctx, "root", "invoke_subagent", RiskCritical, p, "", "", fmt.Sprint("call-", i)); err != nil {
			t.Fatalf("第 %d 次被拒: %v", i+1, err)
		}
	}
	if got := spentUnits(t, q); got != 30000 {
		t.Fatalf("已花 %d 单位，应为 30000", got)
	}
	_, err := q.admitExecution(ctx, "root", "invoke_subagent", RiskCritical, p, "", "", "call-300")
	if err == nil || !strings.Contains(err.Error(), "daily budget exceeded") {
		t.Fatalf("第 301 次应被日预算拒绝，实际: %v", err)
	}
}
