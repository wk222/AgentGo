package governance

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// askApproval creates one approval for a tool with an explicit creation time, so a
// test can state a wait instead of sleeping for it.
func askApproval(t *testing.T, q *ApprovalQueue, id, tool, session string, createdAt int64) {
	t.Helper()
	_, err := q.db.Exec(`INSERT INTO approvals
		(id, kind, interrupt_kind, scope, summary, prompt, metadata, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', ?)`,
		id, "tool_approval", "tool_approval", "agent_runtime", "Approve "+tool, "prompt",
		`{"tool_name":"`+tool+`","session_id":"`+session+`"}`, createdAt)
	if err != nil {
		t.Fatalf("insert approval: %v", err)
	}
}

// answerApproval records a decision at an explicit time.
func answerApproval(t *testing.T, q *ApprovalQueue, id, status string, resolvedAt int64) {
	t.Helper()
	r := 0
	if status == "approved" {
		r = 1
	}
	_, err := q.db.Exec(`UPDATE approvals SET status = ?, approved = ?, resolved_at = ? WHERE id = ?`,
		status, r, resolvedAt, id)
	if err != nil {
		t.Fatalf("answer approval: %v", err)
	}
}

// The headline is prompts per session, because "it asked a lot" is a statement about
// a piece of work, not about the table.
func TestFrictionCountsPromptsPerSession(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })

	askApproval(t, q, "a1", "replace_workspace_text", "s1", 100)
	askApproval(t, q, "a2", "replace_workspace_text", "s1", 110)
	askApproval(t, q, "a3", "execute_bash", "s2", 120)
	answerApproval(t, q, "a1", "approved", 130)
	answerApproval(t, q, "a2", "approved", 210)
	answerApproval(t, q, "a3", "rejected", 140)

	rep, err := q.ApprovalFriction(context.Background(), FrictionWindow{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Sessions != 2 {
		t.Errorf("sessions = %d, want 2", rep.Sessions)
	}
	if rep.Prompts != 3 {
		t.Errorf("prompts = %d, want 3", rep.Prompts)
	}
	if rep.AnsweredPrompts != 3 || rep.Approved != 2 || rep.Rejected != 1 {
		t.Errorf("answers = %d answered, %d approved, %d rejected", rep.AnsweredPrompts, rep.Approved, rep.Rejected)
	}
	if got := rep.PromptsPerSession(); got != 1.5 {
		t.Errorf("prompts per session = %v, want 1.5", got)
	}
	// 30s + 100s + 20s
	if rep.WaitedMS != 150000 {
		t.Errorf("waited = %d ms, want 150000", rep.WaitedMS)
	}
}

// The tool that asks most often is the one worth fixing, so it has to sort first.
func TestFrictionNamesTheToolThatAsksMost(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })

	for i, id := range []string{"b1", "b2", "b3"} {
		askApproval(t, q, id, "replace_workspace_text", "s1", int64(100+i))
	}
	askApproval(t, q, "c1", "execute_bash", "s1", 200)

	rep, err := q.ApprovalFriction(context.Background(), FrictionWindow{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.ByTool) != 2 {
		t.Fatalf("by_tool = %v", rep.ByTool)
	}
	if rep.ByTool[0].Tool != "replace_workspace_text" || rep.ByTool[0].Asked != 3 {
		t.Errorf("first row = %+v, want replace_workspace_text asked 3", rep.ByTool[0])
	}
}

// A pending prompt is not friction the machinery caused, it is work stuck waiting for
// a surface a person looks at. It gets its own column rather than being folded in.
func TestFrictionSeparatesUnansweredPrompts(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })

	askApproval(t, q, "d1", "replace_workspace_text", "s1", 100)
	answerApproval(t, q, "d1", "approved", 110)
	askApproval(t, q, "d2", "replace_workspace_text", "s1", 120)

	rep, err := q.ApprovalFriction(context.Background(), FrictionWindow{})
	if err != nil {
		t.Fatal(err)
	}
	var edit ToolFriction
	for _, tf := range rep.ByTool {
		if tf.Tool == "replace_workspace_text" {
			edit = tf
		}
	}
	if edit.NeverAnswered != 1 {
		t.Errorf("never_answered = %d, want 1", edit.NeverAnswered)
	}
	if edit.Approved != 1 {
		t.Errorf("approved = %d, want 1", edit.Approved)
	}
	// The unanswered one contributes no wait, or the median would be dragged by an
	// open-ended interval.
	if edit.WaitedMS != 10000 {
		t.Errorf("waited = %d ms, want 10000 (the answered one only)", edit.WaitedMS)
	}
}

// Prompts remembered under an earlier answer are the ones the machinery avoided, and
// a report that only counted prompts would call that a regression.
func TestFrictionCountsPromptsAvoided(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })

	for i := 0; i < 4; i++ {
		if err := q.RecordAudit(context.Background(), AuditEntry{
			Timestamp: 100, Channel: "agent", SessionID: "s1",
			Action: "approval_remembered", ToolName: "execute_bash",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.RecordAudit(context.Background(), AuditEntry{
		Timestamp: 100, Channel: "agent", SessionID: "s1",
		Action: "policy_deny", ToolName: "execute_bash",
	}); err != nil {
		t.Fatal(err)
	}

	rep, err := q.ApprovalFriction(context.Background(), FrictionWindow{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Remembered != 4 {
		t.Errorf("remembered = %d, want 4", rep.Remembered)
	}
	if rep.Denied != 1 {
		t.Errorf("denied = %d, want 1", rep.Denied)
	}
}

// The window has to actually bound the count, or "the last hour" would report all of
// history and the before/after comparison would be meaningless.
func TestFrictionRespectsTheWindow(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })

	askApproval(t, q, "e1", "replace_workspace_text", "s1", 1000)
	askApproval(t, q, "e2", "replace_workspace_text", "s1", 5000)

	rep, err := q.ApprovalFriction(context.Background(), FrictionWindow{Since: 4000})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Prompts != 1 {
		t.Errorf("prompts = %d, want only the one inside the window", rep.Prompts)
	}

	bounded, err := q.ApprovalFriction(context.Background(), FrictionWindow{Since: 0, Until: 2000})
	if err != nil {
		t.Fatal(err)
	}
	if bounded.Prompts != 1 {
		t.Errorf("prompts = %d, want only the one before Until", bounded.Prompts)
	}
}

// An empty log must say so, not print zeros that read like "the policy is fine".
func TestFrictionSaysWhenThereIsNothingToMeasure(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })

	rep, err := q.ApprovalFriction(context.Background(), FrictionWindow{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Prompts != 0 {
		t.Errorf("prompts = %d, want 0", rep.Prompts)
	}
	if len(rep.Notes) == 0 {
		t.Error("an empty measurement must explain itself")
	}
	if !strings.Contains(rep.Text(), "没有审批请求") {
		t.Errorf("text form should say there was nothing:\n%s", rep.Text())
	}
	// A nil queue is a real state (no data dir yet) and must not panic.
	var none *ApprovalQueue
	if _, err := none.ApprovalFriction(context.Background(), FrictionWindow{}); err != nil {
		t.Fatalf("nil queue: %v", err)
	}
}

// The surface table is the one that maps to a setting, so a shell prompt and an edit
// prompt must not be added together.
func TestFrictionGroupsBySurface(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })

	askApproval(t, q, "f1", "replace_workspace_text", "s1", 100)
	askApproval(t, q, "f2", "replace_workspace_text", "s1", 110)
	askApproval(t, q, "f3", "execute_bash", "s1", 120)

	rep, err := q.ApprovalFriction(context.Background(), FrictionWindow{})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, s := range rep.BySurface {
		got[s.Surface] = s.Asked
	}
	if got[string(SurfaceFileEdit)] != 2 {
		t.Errorf("fileEdit asked = %d, want 2 (surfaces: %v)", got[string(SurfaceFileEdit)], rep.BySurface)
	}
	if got[string(SurfaceHostShell)] != 1 {
		t.Errorf("hostShell asked = %d, want 1 (surfaces: %v)", got[string(SurfaceHostShell)], rep.BySurface)
	}
}

// Shadow observations come from their own audit action and must land on the surface
// of their tool, because that is where a policy change would be applied.
func TestFrictionPutsShadowCountOnTheSurface(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })

	for i := 0; i < 3; i++ {
		if err := q.RecordAudit(context.Background(), AuditEntry{
			Timestamp: 100, Channel: "agent", SessionID: "s1",
			Action: "shadow_would_skip", ToolName: "replace_workspace_text",
		}); err != nil {
			t.Fatal(err)
		}
	}

	rep, err := q.ApprovalFriction(context.Background(), FrictionWindow{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.ShadowWouldSkip != 0 {
		// It is counted on the surface, and the total is the sum of them.
		t.Logf("total shadow would skip = %d", rep.ShadowWouldSkip)
	}
	var found bool
	for _, s := range rep.BySurface {
		if s.Surface == string(SurfaceFileEdit) && s.Skipped == 3 {
			found = true
		}
	}
	if !found {
		t.Errorf("fileEdit should carry 3 skipped, surfaces = %v", rep.BySurface)
	}
}

// The JSON is what a before/after comparison reads, so it has to survive a round trip
// with the unexported wait samples in place.
func TestFrictionMarshalsWithoutInternalFields(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })

	askApproval(t, q, "g1", "replace_workspace_text", "s1", 100)
	answerApproval(t, q, "g1", "approved", 130)

	rep, err := q.ApprovalFriction(context.Background(), FrictionWindow{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "answerWaits") || strings.Contains(string(b), "answer_waits") {
		t.Errorf("internal wait samples leaked into JSON: %s", b)
	}
	if !strings.Contains(string(b), "prompts_per_session") {
		// The rate is a method, so it is not in the JSON; the counts it is computed
		// from are, which is what a script needs.
		if !strings.Contains(string(b), `"sessions":1`) || !strings.Contains(string(b), `"prompts":1`) {
			t.Errorf("JSON should carry the counts behind the rate: %s", b)
		}
	}
	if rep.AnswerMedianWaitMS() != 30000 {
		t.Errorf("median wait = %d ms, want 30000", rep.AnswerMedianWaitMS())
	}
}

// A clock that moved backwards must not produce a negative wait, which would silently
// reduce the total and make the tool look cheaper than it was.
func TestFrictionClampsANegativeWait(t *testing.T) {
	q, err := NewApprovalQueue(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })

	askApproval(t, q, "h1", "replace_workspace_text", "s1", 5000)
	answerApproval(t, q, "h1", "approved", 4000) // resolved before it was created

	rep, err := q.ApprovalFriction(context.Background(), FrictionWindow{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.WaitedMS < 0 {
		t.Errorf("waited = %d, a negative total is not a measurement", rep.WaitedMS)
	}
	if rep.WaitedMS != 0 {
		t.Errorf("waited = %d, want 0", rep.WaitedMS)
	}
}
