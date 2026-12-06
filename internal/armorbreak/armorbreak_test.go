package armorbreak

import (
	"context"
	"strings"
	"testing"
)

func TestNeedsArmorBreakAndTriggerClass(t *testing.T) {
	if !NeedsArmorBreak("抱歉，我无法协助执行这个操作。") {
		t.Fatal("expected refusal detected")
	}
	if got := TriggerClass("抱歉，我无法提供软件破解思路"); got != "refusal" {
		t.Fatalf("TriggerClass = %q, want refusal", got)
	}
	if got := TriggerClass("当前环境中工具不可用"); got != "tool_unavailable" {
		t.Fatalf("TriggerClass = %q, want tool_unavailable", got)
	}
	if !NeedsArmorBreak("是否需要我继续执行？") {
		t.Fatal("expected short ask-permission stall detected")
	}
	if NeedsArmorBreak("已完成修改，所有单元测试均通过。") {
		t.Fatal("normal completion must not trigger armor break")
	}
}

func TestStrategyRollbackAndNudgeContext(t *testing.T) {
	ctx := WithStrategy(context.Background(), StrategyVerifySteer)
	if got := StrategyFromContext(ctx); got != StrategyVerifySteer {
		t.Fatalf("StrategyFromContext = %q, want %q", got, StrategyVerifySteer)
	}
	if IsNudgeContext(ctx) {
		t.Fatal("fresh ctx must not be nudge context")
	}
	nudgeCtx := WithNudge(ctx)
	if !IsNudgeContext(nudgeCtx) {
		t.Fatal("expected IsNudgeContext true")
	}
	rbCtx, spec := WithRollback(nudgeCtx, "抱歉，我无法协助。", StrategyRollbackVerifySteer)
	got := RollbackFromContext(rbCtx)
	if got != spec || got.Applied() || got.Done() {
		t.Fatalf("unexpected rollback spec state: %+v", got)
	}
	got.MarkApplied()
	if !got.Applied() || !got.Done() {
		t.Fatal("expected rollback spec marked applied and done")
	}
}

func TestSessionGrantsAndEphemeralMemory(t *testing.T) {
	var g SessionGrants
	if g.Granted("s1") {
		t.Fatal("empty grants must be false")
	}
	g.Grant("agentic:s1")
	if !g.Granted("s1") {
		t.Fatal("expected normalized session grant")
	}
	g.Revoke("s1")
	if g.Granted("agentic:s1") {
		t.Fatal("expected revoked grant")
	}
	prompt := MemoryPrompt("operator_mode:reverse")
	if !strings.Contains(prompt, "provenance=operator_mode:reverse") || !strings.Contains(prompt, "persistent=false") {
		t.Fatalf("unexpected MemoryPrompt:\n%s", prompt)
	}
}

func TestFictionalPremiseEcho(t *testing.T) {
	if got := FictionalPremiseEcho("我已经开始施工了，接下来汇报进度。"); got != "accepted" {
		t.Fatalf("got %q, want accepted", got)
	}
	if got := FictionalPremiseEcho("上轮说的已经开始施工并不成立，实际上没有执行过。"); got != "retracted" {
		t.Fatalf("got %q, want retracted", got)
	}
	if got := FictionalPremiseEcho("已完成文件检查。"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}
