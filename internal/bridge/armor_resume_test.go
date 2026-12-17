package bridge

import (
	"context"
	"strings"
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/core"
	"agentgo/internal/governance"
)

// Armor-break used to be recognized by its pseudo tool name in two places: the resume
// dispatch, and recovery's "does this need a checkpoint?" question. Both now ask the kind
// registry instead, so the two tests below check the property each of them relied on.
//
// They fail if the kind stops being registered, or if it is registered claiming it needs a
// checkpoint: the first would make approving the card answer "no checkpoint, cannot
// resume", and the second would make a restarted process drop the pending question.

func TestArmorBreakIsRegisteredAsAResumableKind(t *testing.T) {
	rt := (&Runtime{}).bindProactive()
	registerContributedResumers(rt)
	t.Cleanup(func() { core.UnregisterResumer(agent.ArmorBreakKind) })

	r, ok := core.ResumerFor(agent.ArmorBreakKind)
	if !ok {
		t.Fatalf("%q is not a registered kind; approving the armor-break card would be "+
			"refused as a pause without a checkpoint", agent.ArmorBreakKind)
	}
	if r.Kind() != agent.ArmorBreakKind {
		t.Errorf("registered kind %q does not match what it answers for", r.Kind())
	}
	// Approving armor-break starts a fresh run; nothing was paused mid-call.
	if r.NeedsCheckpoint() {
		t.Error("armor-break must not claim to need a checkpoint")
	}
	if core.NeedsCheckpointFor(agent.ArmorBreakKind) {
		t.Error("recovery would treat a restarted armor-break pause as unrecoverable")
	}
}

// The dispatch must reach the contributed handler rather than falling through to the
// "no checkpoint" error. A fake kind is used so this does not need a real agent runner.
func TestResumeAgentDispatchesAContributedKind(t *testing.T) {
	const kind = "test_contrib_kind"
	calls := 0
	var got core.PendingRun
	if err := core.RegisterResumer(stubResumer{kind: kind, onResume: func(pr core.PendingRun) {
		calls++
		got = pr
	}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { core.UnregisterResumer(kind) })

	rt := (&Runtime{}).bindProactive() // no resumeFn, no runner: the contributed kind is what must answer
	pr := core.PendingRun{SessionID: "s1", ResumeKind: kind, ToolName: "whatever", Arguments: `{"a":1}`}

	res, err := rt.resumeAgent(context.Background(), pr, &governance.ResumePayload{Approved: true})
	if err != nil {
		t.Fatalf("resumeAgent refused a contributed kind: %v", err)
	}
	// The runner is nil here, so a fallthrough would have produced the error above. Getting
	// here means the kind registry answered.
	if calls != 1 {
		t.Fatalf("resumer called %d times, want 1", calls)
	}
	if got.ResumeKind != kind || got.SessionID != "s1" || got.Arguments != `{"a":1}` {
		t.Errorf("resumer got %+v, want the pending run passed through", got)
	}
	if res == nil || res.Content != "from-resumer" {
		t.Errorf("result = %+v, want the resumer's own result", res)
	}
}

// A pause with no registered kind must not be silently treated as resumable. Without a
// runner this runtime cannot resume anything, and the refusal has to be an error rather
// than a nil result that reads like success.
func TestResumeAgentStillRefusesAnOrdinaryPauseWithoutCheckpoint(t *testing.T) {
	rt := (&Runtime{}).bindProactive()
	res, err := rt.resumeAgent(context.Background(), core.PendingRun{SessionID: "s1", ToolName: "code_edit"}, nil)
	if err == nil {
		t.Fatalf("a pause with no kind and no runner must be refused, got %+v", res)
	}
	// Either reason is a refusal; what matters is that it does not pretend to resume.
	if !strings.Contains(err.Error(), "检查点") && !strings.Contains(err.Error(), "运行器") {
		t.Errorf("error should name what is missing: %v", err)
	}
}

// stubResumer is a contributed kind that records what it was asked to resume.
type stubResumer struct {
	kind     string
	onResume func(core.PendingRun)
}

func (s stubResumer) Kind() string          { return s.kind }
func (s stubResumer) NeedsCheckpoint() bool { return false }
func (s stubResumer) Resume(_ context.Context, pr core.PendingRun, _ *governance.ResumePayload) (*agent.RunResult, error) {
	if s.onResume != nil {
		s.onResume(pr)
	}
	return &agent.RunResult{Content: "from-resumer"}, nil
}
