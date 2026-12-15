package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/checkpoint"
	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

// While a run owns the session, a host line cannot be appended: it would land
// between the assistant tool call and its results. It waits for the idle tail.
func TestConversationLineWaitsForTheRunningTurn(t *testing.T) {
	ctx := context.Background()
	s, _ := testRuntimeStore(t, filepath.Join(t.TempDir(), "busy.db"))
	sid := "busy-chat"
	if err := s.bootstrap(ctx, sid, []*schema.Message{schema.UserMessage("earlier turn")}); err != nil {
		t.Fatal(err)
	}
	control := NewRunControl()
	_, cancel := context.WithCancel(ctx)
	run := control.Begin(sid)
	run.SetCtxCancel(cancel)
	r := &Runner{runtimeSessions: s, runControl: control}

	if err := r.AppendConversationLine(ctx, sid, "assistant", "written while busy", "msg_busy"); err != nil {
		t.Fatal(err)
	}
	if got := lineCount(t, s, sid); got != 1 {
		t.Fatalf("a busy session must not take the line yet: events=%d", got)
	}
	if r.QueuedConversationLines() != 1 {
		t.Fatalf("queued = %d, want 1", r.QueuedConversationLines())
	}

	cancel()
	run.End()
	r.finishTurnMirror(ctx, sid, &RunResult{})
	if got := lineCount(t, s, sid); got != 2 {
		t.Fatalf("the idle session must flush the line: events=%d", got)
	}
	if r.QueuedConversationLines() != 0 {
		t.Fatalf("queue must be empty after the flush: %d", r.QueuedConversationLines())
	}
}

// A turn paused for an approval ends with an assistant tool call that has no
// result yet. Appending a note there makes the resumed history illegal, so the
// note waits for the resume to finish the turn and then lands at the tail.
func TestPausedTurnQueuesTheNoteUntilTheResumeEnds(t *testing.T) {
	ctx := context.Background()
	s, db := testRuntimeStore(t, filepath.Join(t.TempDir(), "paused.db"))
	sid := "paused-chat"
	const note = "【系统记录】files rolled back"

	type args struct{}
	action, err := utils.InferTool("approval_action", "An action requiring approval", func(ctx context.Context, _ args) (string, error) {
		target, has, data := tool.GetResumeContext[string](ctx)
		if target && has && data == "allow" {
			return "executed once", nil
		}
		return "", tool.StatefulInterrupt(ctx, "approval required", "pending")
	})
	if err != nil {
		t.Fatal(err)
	}
	cp, err := checkpoint.OpenSQLiteStore(db)
	if err != nil {
		t.Fatal(err)
	}
	host := &Runner{runtimeSessions: s, runControl: NewRunControl(), cpStore: cp}
	build := func(bootstrap bool) (*adk.Runner, *resumeProtocolModel) {
		m := &resumeProtocolModel{}
		ag, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
			Name: "test", Description: "pause test", Model: m,
			ToolsConfig: adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: []tool.BaseTool{action}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := host.sessionRunnerConfig(ctx, sid, ag, false, bootstrap)
		if err != nil {
			t.Fatal(err)
		}
		return adk.NewRunner(ctx, cfg), m
	}

	runner, _ := build(true)
	it := runner.Query(ctx, "perform approved action", adk.WithCheckPointID(checkpoint.CheckpointIDForSession(sid)))
	interruptID := ""
	for {
		e, ok := it.Next()
		if !ok {
			break
		}
		if e.Err != nil {
			t.Fatal(e.Err)
		}
		if e.Action != nil && e.Action.Interrupted != nil {
			for _, ic := range e.Action.Interrupted.InterruptContexts {
				interruptID = ic.ID
			}
		}
	}
	if interruptID == "" {
		t.Fatal("the turn never paused")
	}

	// The real epilogue marks the session suspended when the turn ends paused.
	host.finishTurnMirror(ctx, sid, &RunResult{PendingApproval: &PendingApproval{InterruptID: interruptID}})
	if err := host.AppendConversationLine(ctx, sid, "system", note, "msg_paused"); err != nil {
		t.Fatal(err)
	}
	if hasLine(t, s, sid, note) {
		t.Fatal("a paused turn must not take the note before its resume")
	}

	runner, m := build(false)
	it, err = runner.ResumeWithParams(ctx, checkpoint.CheckpointIDForSession(sid), &adk.ResumeParams{
		Targets: map[string]any{interruptID: "allow"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for {
		e, ok := it.Next()
		if !ok {
			break
		}
		if e.Err != nil {
			t.Fatal(e.Err)
		}
	}
	if len(m.inputs) != 1 {
		t.Fatalf("model calls = %d, want 1", len(m.inputs))
	}
	callAt, resultAt := -1, -1
	for i, msg := range m.inputs[0] {
		if msg.Role == schema.Assistant && len(msg.ToolCalls) > 0 {
			callAt = i
		}
		if msg.Role == schema.Tool {
			resultAt = i
		}
		if strings.Contains(msg.Content, "files rolled back") {
			t.Fatalf("the note must not sit inside the resumed turn: %+v", msg)
		}
	}
	if callAt < 0 || resultAt != callAt+1 {
		t.Fatalf("the resumed context must keep the tool call next to its result: call=%d result=%d", callAt, resultAt)
	}

	host.finishTurnMirror(ctx, sid, &RunResult{})
	events, err := s.LoadEvents(ctx, sid, nil)
	if err != nil || len(events.Events) == 0 {
		t.Fatalf("events=%d err=%v", len(events.Events), err)
	}
	last := events.Events[len(events.Events)-1]
	if last.EventID != "msg_paused" || last.Message == nil || last.Message.Content != note {
		t.Fatalf("the note must be flushed at the end of the resume: %+v", last)
	}
}

func lineCount(t *testing.T, s *runtimeSessionStore, sid string) int {
	t.Helper()
	events, err := s.LoadEvents(context.Background(), sid, nil)
	if err != nil {
		t.Fatal(err)
	}
	return len(events.Events)
}

func hasLine(t *testing.T, s *runtimeSessionStore, sid, line string) bool {
	t.Helper()
	events, err := s.LoadEvents(context.Background(), sid, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events.Events {
		if e.Message != nil && e.Message.Content == line {
			return true
		}
	}
	return false
}
