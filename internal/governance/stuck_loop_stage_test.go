package governance

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
)

// The policy pipeline's loop stage counts the call, not the tool. It used to count the tool, so the sixth call of
// any tool was refused as a loop whatever its arguments: asked to add two todo items, list, preview a delete,
// delete and list again, the agent made six calls to the one tool that does all of those, and the sixth was refused
// ("检测到工具循环调用，已阻断"). Two live runs ended that way, and one of them could not even show that a changed
// request is refused, because every later call to the tool was refused too.

func TestTheLoopStageLooksAtTheCallNotTheTool(t *testing.T) {
	ctrl := ControlPolicy{StuckLoopKillThreshold: 3}
	if dec := (StuckLoopStage{}).Evaluate(ToolPolicyContext{ToolName: "view", RecentCalls: 99, IdenticalCalls: 1, Control: ctrl}); dec != nil {
		t.Fatalf("a tool that ran 99 times, with this call new to it, is not a loop: %+v", dec)
	}
	dec := (StuckLoopStage{}).Evaluate(ToolPolicyContext{ToolName: "view", RecentCalls: 3, IdenticalCalls: 3, Control: ctrl})
	if dec == nil || dec.Allowed {
		t.Fatalf("the same call for the third time must be refused: %+v", dec)
	}
	if dec := (StuckLoopStage{}).Evaluate(ToolPolicyContext{ToolName: "view", IdenticalCalls: 99, Control: ControlPolicy{}}); dec != nil {
		t.Fatalf("a policy with no threshold has no loop guard: %+v", dec)
	}
}

func loopHarness(t *testing.T, threshold int, name string) (wrapped func(context.Context, string, ...tool.Option) (string, error), runs *int) {
	t.Helper()
	queue, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = queue.Close() })
	p := BuildPolicy(string(ControlOpen), "")
	p.Control.StuckLoopKillThreshold = threshold
	p.Control.MaxCallsPerTool = 0 // this test is about the loop guard only
	mw := NewGovernanceMiddleware(queue, p)
	n := 0
	w, err := mw.WrapInvokableToolCall(context.Background(), func(_ context.Context, _ string, _ ...tool.Option) (string, error) {
		n++
		return "ran", nil
	}, &adk.ToolContext{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return w, &n
}

// Through the real middleware: eight different calls of one tool all run.
func TestSeveralDifferentCallsOfOneToolAreNotALoop(t *testing.T) {
	w, runs := loopHarness(t, 5, "read_workspace_file")
	ctx := WithSessionID(context.Background(), "sess-loop-a")
	for i := 0; i < 8; i++ {
		if _, err := w(ctx, fmt.Sprintf(`{"path":"a%d.txt"}`, i)); err != nil {
			t.Fatalf("call %d of the same tool with new arguments was refused: %v", i+1, err)
		}
	}
	if *runs != 8 {
		t.Fatalf("ran %d times, want 8", *runs)
	}
}

// ...and the same call repeated is still refused, with a message that says it is the call that repeats and a hint
// that the way out is a different call.
func TestTheSameCallRepeatedIsStillALoop(t *testing.T) {
	w, runs := loopHarness(t, 3, "read_workspace_file")
	ctx := WithSessionID(context.Background(), "sess-loop-b")
	var err error
	for i := 0; i < 5 && err == nil; i++ {
		_, err = w(ctx, `{"path":"same.txt"}`)
	}
	if err == nil {
		t.Fatal("the same call repeated must be refused")
	}
	if *runs != 3 {
		t.Fatalf("ran %d times before the refusal, want 3 (the threshold)", *runs)
	}
	text := ErrorWithHints(err)
	if !strings.Contains(text, "检测到工具循环调用") || !strings.Contains(text, "相同参数") {
		t.Errorf("the refusal should say that the same call repeated: %q", text)
	}
	if !strings.Contains(text, string(HintChangeTheCall)) || strings.Contains(text, string(HintReduceWork)) {
		t.Errorf("the hint should be to change the call, not to do less: %q", text)
	}
}

// A refused loop does not stop the tool for calls that are different: the model can change its arguments, which is
// what the hint tells it to do.
func TestARefusedLoopLeavesDifferentCallsOfTheToolAlone(t *testing.T) {
	w, _ := loopHarness(t, 2, "read_workspace_file")
	ctx := WithSessionID(context.Background(), "sess-loop-c")
	for i := 0; i < 3; i++ {
		_, _ = w(ctx, `{"path":"same.txt"}`)
	}
	if _, err := w(ctx, `{"path":"same.txt"}`); err == nil {
		t.Fatal("the loop should be refused by now")
	}
	if _, err := w(ctx, `{"path":"other.txt"}`); err != nil {
		t.Fatalf("a different call of the same tool must still run: %v", err)
	}
}
