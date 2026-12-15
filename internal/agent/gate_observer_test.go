package agent

import (
	"context"
	"sync"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/config"
)

// The gate is one of the few places that catches an unfinished answer before a
// person has to complain, so it reports what it caught. These tests pin the
// callback itself: whether the rest of the gate works is covered elsewhere.
func TestTheGateReportsWhatItCaught(t *testing.T) {
	config.CompletionGate.Set(true)
	config.CompletionGateKinds.Set("self_admitted_unfinished")
	config.CompletionGateMax.Set(1)
	t.Cleanup(func() {
		config.CompletionGate.Set(false)
		config.CompletionGateMax.Set(0)
	})

	var mu sync.Mutex
	var got []string
	SetGateObserver(func(sessionID, kind, evidence string) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, sessionID+"|"+kind)
	})
	t.Cleanup(func() { SetGateObserver(nil) })

	mw := NewCompletionGateMiddleware()
	if mw == nil {
		t.Fatal("the middleware did not build with the gate on")
	}
	g, ok := mw.(*completionGateMiddleware)
	if !ok {
		t.Fatalf("middleware type = %T", mw)
	}

	ctx := WithSessionID(context.Background(), "sess-1")
	// The gate's "I admit it isn't done" rule needs an edit in this turn: it is
	// only a gate hit when the agent changed something and then said the work
	// was incomplete. The wording has to be one the gate's own patterns match.
	editArgs := `{"file_path":"a.go"}`
	state := &adk.ChatModelAgentState{Messages: []*schema.Message{
		schema.UserMessage("fix the bug and run the tests"),
		schema.AssistantMessage("", []schema.ToolCall{{
			ID: "e1", Function: schema.FunctionCall{Name: "code_edit", Arguments: editArgs},
		}}),
		schema.ToolMessage("Edited a.go", "e1"),
		schema.AssistantMessage("修复尚未完成，还差一个边界情况。", nil),
	}}
	if _, _, err := g.AfterModelRewriteState(ctx, state, &adk.ModelContext{}); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("%d reports, want 1: %v", len(got), got)
	}
	if got[0] != "sess-1|self_admitted_unfinished" {
		t.Fatalf("report = %q, want sess-1|self_admitted_unfinished", got[0])
	}
}

func TestNoObserverIsTheNormalCaseAndCostsNothing(t *testing.T) {
	SetGateObserver(nil)
	// Straight call: a nil observer must not panic.
	observeGate("s", "refusal", "ev")
}
