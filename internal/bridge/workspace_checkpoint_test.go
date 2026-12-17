package bridge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"agentgo/internal/agent"
	"agentgo/internal/coderuntime"
	"agentgo/internal/core"
	"agentgo/internal/engine"
	"agentgo/internal/governance"
	"agentgo/internal/sessions"
	"agentgo/internal/workspace"
)

// editEngine plays an agent turn that rewrites one file of the workspace.
type editEngine struct{ root, rel, content string }

func (editEngine) ID() string { return "edit" }

func (e editEngine) Run(_ context.Context, _ engine.RunRequest, em engine.Emitter) (engine.RunResult, error) {
	if err := os.WriteFile(filepath.Join(e.root, e.rel), []byte(e.content), 0o644); err != nil {
		return engine.RunResult{Error: err.Error()}, nil
	}
	em.Token("ok")
	return engine.RunResult{Messages: []engine.Message{{Role: "assistant", Type: "text", Content: "edited"}}}, nil
}

// checkpointJournalEngine uses a real file tool inside the engine run. It proves
// that the shared turn funnel's context reaches governed file mutations.
type checkpointJournalEngine struct{ root string }

func (checkpointJournalEngine) ID() string { return "checkpoint-journal" }

func (e checkpointJournalEngine) Run(ctx context.Context, req engine.RunRequest, em engine.Emitter) (engine.RunResult, error) {
	cp := coderuntime.CheckpointIDFromContext(ctx)
	if cp == "" {
		return engine.RunResult{Error: "turn checkpoint id missing from engine context"}, nil
	}
	tools := coderuntime.NewFSTools(coderuntime.FSOptions{WorkDir: e.root, Journal: coderuntime.OpenJournal(e.root), DisableBackup: true})
	for _, tool := range tools {
		if tool.Name != "write" {
			continue
		}
		q, err := governance.NewApprovalQueue(":memory:")
		if err != nil {
			return engine.RunResult{Error: err.Error()}, nil
		}
		defer q.Close()
		mw := governance.NewGovernanceMiddleware(q, governance.Policy{WorkspaceRoot: e.root, SessionAutoApprove: true})
		endpoint := func(ctx context.Context, args string) (string, error) {
			res, err := tool.Run(ctx, req.SessionID, "checkpoint-write", args)
			if err != nil {
				return "", err
			}
			return res.Content, nil
		}
		out, err := mw.InvokeWithPolicy(ctx, "write", `{"file_path":"journal.txt","content":"journaled"}`, endpoint)
		if err != nil {
			return engine.RunResult{Error: err.Error()}, nil
		}
		_ = out
		em.Token("ok")
		return engine.RunResult{Messages: []engine.Message{{Role: "assistant", Type: "text", Content: cp}}}, nil
	}
	return engine.RunResult{Error: "write tool missing"}, nil
}

// blockEngine holds a run open until released, like a long turn.
type blockEngine struct{ entered, release chan struct{} }

func (blockEngine) ID() string { return "block" }

func (e blockEngine) Run(ctx context.Context, _ engine.RunRequest, _ engine.Emitter) (engine.RunResult, error) {
	close(e.entered)
	select {
	case <-e.release:
	case <-ctx.Done():
	}
	return engine.RunResult{Messages: []engine.Message{{Role: "assistant", Type: "text", Content: "slow"}}}, nil
}

func newCheckpointRig(t *testing.T) (s *AppService, sid, root string) {
	t.Helper()
	root = t.TempDir()
	writeRigFile(t, root, "a.txt", "before")
	s, sid = newLoggedService(t, editEngine{root: root, rel: "a.txt", content: "after"})
	s.rt.workspace = root
	s.rt.turnCheckpoints = newTurnCheckpointStore()
	return s, sid, root
}

func writeRigFile(t *testing.T, root, rel, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readRigFile(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// runRigTurn runs one turn through the shared turn boundary and returns the
// payload of its "started" event.
func runRigTurn(t *testing.T, s *AppService, sid, engineID, input string) map[string]any {
	t.Helper()
	var started map[string]any
	res := s.runEngineTurn(context.Background(), engine.RunRequest{Engine: engineID, SessionID: sid, Input: input},
		engine.SinkFunc(func(ev engine.Event) {
			if ev.Type == engine.EventStatus && ev.Payload["state"] == "started" {
				started = ev.Payload
			}
		}))
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	return started
}

func rigMessages(s *AppService, sid string) []map[string]any {
	return s.GetSessionMessages(sid)["messages"].([]map[string]any)
}

func TestTurnCheckpointReachesTheClientAndTheTranscript(t *testing.T) {
	s, sid, _ := newCheckpointRig(t)
	started := runRigTurn(t, s, sid, "edit", "edit a.txt")
	id, _ := started["checkpoint_id"].(string)
	if id == "" || started["checkpoint_error"] != nil {
		t.Fatalf("started payload: %v", started)
	}

	rows := rigMessages(s, sid)
	if len(rows) < 1 || rows[0]["role"] != "user" || rows[0]["checkpoint"] != id {
		t.Fatalf("the user message must carry the checkpoint id after a reload: %v", rows)
	}
	list := s.ListTurnCheckpoints(sid)
	cps, _ := list["checkpoints"].([]workspace.CheckpointInfo)
	if list["success"] != true || list["enabled"] != true || len(cps) != 1 || cps[0].ID != id || cps[0].Prompt != "edit a.txt" {
		t.Fatalf("list: %v", list)
	}
}

func TestRollbackToTurnRestoresFilesTellsTheModelAndCanBeUndone(t *testing.T) {
	s, sid, root := newCheckpointRig(t)
	id := runRigTurn(t, s, sid, "edit", "edit a.txt")["checkpoint_id"].(string)
	if readRigFile(t, root, "a.txt") != "after" {
		t.Fatal("the turn should have edited the file")
	}

	prev := s.PreviewTurnRollback(sid, id)
	p, _ := prev["preview"].(*workspace.RollbackPreview)
	if prev["success"] != true || p == nil || p.Restore != 1 || prev["busy"] != "" {
		t.Fatalf("preview: %v", prev)
	}
	if readRigFile(t, root, "a.txt") != "after" {
		t.Fatal("a preview must not change files")
	}

	out := s.RollbackToTurn(sid, id)
	if out["success"] != true || readRigFile(t, root, "a.txt") != "before" {
		t.Fatalf("rollback: %v", out)
	}
	rows := rigMessages(s, sid)
	last := rows[len(rows)-1]
	if last["kind"] != noteKindRollback || !strings.Contains(last["content"].(string), core.SystemNotePrefix) {
		t.Fatalf("a note must follow the rollback in the conversation: %v", last)
	}
	if strings.Contains(last["content"].(string), "edit a.txt") {
		t.Fatalf("the note must not quote the withdrawn prompt: %q", last["content"])
	}
	history := transcriptOf(s.rt).History(context.Background(), sid)
	if n := history[len(history)-1].Content; !strings.Contains(n, "重新读取") {
		t.Fatalf("the model must be told to look at the files again: %q", n)
	}

	undo := s.RollbackToTurn(sid, out["undo_checkpoint_id"].(string))
	if undo["success"] != true || readRigFile(t, root, "a.txt") != "after" {
		t.Fatalf("undo: %v", undo)
	}
	rows = rigMessages(s, sid)
	if note := rows[len(rows)-1]["content"].(string); !strings.Contains(note, "撤销") {
		t.Fatalf("undo note: %q", note)
	}
	// Only real turns are offered in the list; the safety checkpoints are not.
	if cps, _ := s.ListTurnCheckpoints(sid)["checkpoints"].([]workspace.CheckpointInfo); len(cps) != 1 {
		t.Fatalf("list after undo: %v", cps)
	}
}

func TestRollbackIsRefusedWhileARunIsInProgress(t *testing.T) {
	s, sid, root := newCheckpointRig(t)
	id := runRigTurn(t, s, sid, "edit", "edit a.txt")["checkpoint_id"].(string)

	blocker := blockEngine{entered: make(chan struct{}), release: make(chan struct{})}
	s.rt.engineRouter.Register(blocker)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runEngineTurn(context.Background(), engine.RunRequest{Engine: "block", SessionID: sid, Input: "slow"}, nil)
	}()
	select {
	case <-blocker.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the second run never started")
	}

	out := s.RollbackToTurn(sid, id)
	if out["success"] != false || out["busy"] != true {
		t.Fatalf("rollback during a run: %v", out)
	}
	if prev := s.PreviewTurnRollback(sid, id); prev["busy"] == "" {
		t.Fatalf("the preview must say the rollback is blocked: %v", prev)
	}
	if readRigFile(t, root, "a.txt") != "after" {
		t.Fatal("a refused rollback must not touch files")
	}

	close(blocker.release)
	<-done
	if out := s.RollbackToTurn(sid, id); out["success"] != true {
		t.Fatalf("rollback once idle: %v", out)
	}
}

func TestTurnCheckpointNeverBlocksATurn(t *testing.T) {
	t.Run("switched off", func(t *testing.T) {
		t.Setenv("AGENTGO_CHECKPOINTS", "0")
		s, sid, _ := newCheckpointRig(t)
		started := runRigTurn(t, s, sid, "edit", "go")
		if started["checkpoint_id"] != nil || started["checkpoint_error"] != nil {
			t.Fatalf("started payload: %v", started)
		}
		if rows := rigMessages(s, sid); rows[0]["checkpoint"] != nil {
			t.Fatalf("no checkpoint expected: %v", rows[0])
		}
		if list := s.ListTurnCheckpoints(sid); list["enabled"] != false {
			t.Fatalf("list: %v", list)
		}
	})
	t.Run("workspace cannot be scanned", func(t *testing.T) {
		s, sid, root := newCheckpointRig(t)
		s.rt.workspace = filepath.Join(root, "missing")
		started := runRigTurn(t, s, sid, "edit", "go")
		if started["checkpoint_id"] != nil || started["checkpoint_error"] == nil {
			t.Fatalf("the failure must be reported, not hidden: %v", started)
		}
		if rows := rigMessages(s, sid); len(rows) != 2 || rows[0]["checkpoint"] != nil {
			t.Fatalf("the turn itself must still run: %v", rows)
		}
	})
	t.Run("no session", func(t *testing.T) {
		s, _, _ := newCheckpointRig(t)
		started := runRigTurn(t, s, "", "edit", "go")
		if started["checkpoint_id"] != nil {
			t.Fatalf("a turn without a session has nothing to file the checkpoint under: %v", started)
		}
	})
}

func TestCheckpointsOfAnotherWorkspaceAreNotOffered(t *testing.T) {
	s, sid, _ := newCheckpointRig(t)
	id := runRigTurn(t, s, sid, "edit", "go")["checkpoint_id"].(string)
	s.rt.workspace = t.TempDir()

	if cps, _ := s.ListTurnCheckpoints(sid)["checkpoints"].([]workspace.CheckpointInfo); len(cps) != 0 {
		t.Fatalf("listed: %v", cps)
	}
	if out := s.RollbackToTurn(sid, id); out["success"] != false || !strings.Contains(out["error"].(string), "another workspace") {
		t.Fatalf("rollback: %v", out)
	}
}

func TestSwitchingWorkspaceDropsCheckpointsButReapplyingKeepsThem(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeRigFile(t, a, "f.txt", "x")
	r := (&Runtime{dataDir: t.TempDir(), workspace: a, turnCheckpoints: newTurnCheckpointStore()}).bindProactive()
	if _, err := r.turnCheckpoints.Begin("s", a, "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetWorkspaceRoot(a); err != nil {
		t.Fatal(err)
	}
	if len(r.turnCheckpoints.List("s")) != 1 {
		t.Fatal("choosing the same folder again must keep the checkpoints")
	}
	if _, err := r.SetWorkspaceRoot(b); err != nil {
		t.Fatal(err)
	}
	if len(r.turnCheckpoints.List("s")) != 0 {
		t.Fatal("switching to another folder must drop them")
	}
}

func TestTurnCheckpointContextReachesFileChangeJournal(t *testing.T) {
	root := t.TempDir()
	s, sid := newLoggedService(t, checkpointJournalEngine{root: root})
	s.rt.workspace = root
	s.rt.turnCheckpoints = newTurnCheckpointStore()
	started := runRigTurn(t, s, sid, "checkpoint-journal", "write through a file tool")
	cp, _ := started["checkpoint_id"].(string)
	if cp == "" {
		t.Fatalf("started payload lacks checkpoint id: %v", started)
	}
	changes := coderuntime.OpenJournal(root).List(sid)
	if len(changes) != 1 || changes[0].CheckpointID != cp {
		t.Fatalf("journal does not carry the turn checkpoint id %q: %+v", cp, changes)
	}
	if changes[0].RunID == "" {
		t.Fatalf("journal lacks the run id: %+v", changes[0])
	}
	indexed := coderuntime.OpenJournal(root).ListCheckpoints(sid)
	if len(indexed) != 1 || indexed[0].CheckpointID != cp || indexed[0].RunID != changes[0].RunID {
		t.Fatalf("durable checkpoint index does not match the turn/journal coordinates: %+v", indexed)
	}
}

// seedModelLog primes the log the model replays, as the first native turn would.
// These rigs run a plain engine, which never writes it.
func seedModelLog(t *testing.T, st *sessions.Store, root, sid, text string) {
	t.Helper()
	msg := schema.UserMessage(text)
	adk.EnsureMessageID(msg)
	event := &adk.SessionEvent[*schema.Message]{
		EventID: "seed-" + sid, Timestamp: time.Now(),
		Kind: adk.SessionEventMessage, Message: msg,
	}
	payload, err := (&schema.HumanReadableSerializer{}).Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	record := sessions.ContextEventRecord{ID: event.EventID, Kind: string(event.Kind), Payload: payload}
	if err := st.AppendContextEvents(context.Background(), sid, sessions.ContextScope(root), []sessions.ContextEventRecord{record}, false); err != nil {
		t.Fatal(err)
	}
}

// modelLogTail returns the last message the model would replay for a session.
func modelLogTail(t *testing.T, st *sessions.Store, root, sid string) *schema.Message {
	t.Helper()
	rows, _, err := st.LoadContextEvents(context.Background(), sid, sessions.ContextScope(root), "", false, nil, 0)
	if err != nil || len(rows) == 0 {
		t.Fatalf("model log rows = %d err=%v", len(rows), err)
	}
	var event adk.SessionEvent[*schema.Message]
	if err := (&schema.HumanReadableSerializer{}).Unmarshal(rows[len(rows)-1].Payload, &event); err != nil {
		t.Fatal(err)
	}
	return event.Message
}

// A rollback takes file changes back, so the model must not keep believing in
// them: the note the person sees has to reach the log the next turn replays. The
// note names the state it restored, never the withdrawn prompt — quoting that
// again would re-inject the request the person just took back.
func TestRollbackNoteReachesTheModelLog(t *testing.T) {
	s, sid, root := newCheckpointRig(t)
	runner := &agent.Runner{}
	runner.SetWorkspaceRoot(root, nil, governance.Policy{})
	runner.SetSessionsStore(s.rt.Sessions())
	s.rt.agentRunner = runner
	seedModelLog(t, s.rt.Sessions(), root, sid, "earlier turn")

	id := runRigTurn(t, s, sid, "edit", "edit a.txt")["checkpoint_id"].(string)
	if out := s.RollbackToTurn(sid, id); out["success"] != true {
		t.Fatalf("rollback: %v", out)
	}

	note := modelLogTail(t, s.rt.Sessions(), root, sid)
	if note == nil || note.Role != schema.Assistant || !strings.Contains(note.Content, "重新读取") {
		t.Fatalf("the model must read the rollback, got %+v", note)
	}
	if !strings.HasPrefix(note.Content, core.SystemNotePrefix) {
		t.Fatalf("the note must keep the shared system prefix: %q", note.Content)
	}
	if strings.Contains(note.Content, "edit a.txt") {
		t.Fatalf("the note must not quote the withdrawn prompt: %q", note.Content)
	}
}

// Switching the workspace must not move the mirror to another namespace: the
// model log's scope is fixed when the store is created, and the ADK runner keeps
// reading that one, so a line written elsewhere would never be replayed.
func TestConversationMirrorKeepsTheScopeOfTheSessionStore(t *testing.T) {
	s, sid, rootA := newCheckpointRig(t)
	rootB := t.TempDir()
	runner := &agent.Runner{}
	runner.SetWorkspaceRoot(rootA, nil, governance.Policy{})
	runner.SetSessionsStore(s.rt.Sessions())
	s.rt.agentRunner = runner
	seedModelLog(t, s.rt.Sessions(), rootA, sid, "earlier turn")

	if err := runner.AppendConversationLine(context.Background(), sid, "assistant", "a plain note", "msg_scope"); err != nil {
		t.Fatal(err)
	}
	runner.SetWorkspaceRoot(rootB, nil, governance.Policy{})
	if err := runner.AppendConversationLine(context.Background(), sid, "assistant", "after the switch", "msg_switch"); err != nil {
		t.Fatal(err)
	}
	if err := runner.AppendConversationLine(context.Background(), sid, "assistant", "still the same log", "msg_scope_2"); err != nil {
		t.Fatal(err)
	}

	rowsA, _, err := s.rt.Sessions().LoadContextEvents(context.Background(), sid, sessions.ContextScope(rootA), "", false, nil, 0)
	if err != nil || len(rowsA) != 4 {
		t.Fatalf("the session log must keep every line: rows=%d err=%v", len(rowsA), err)
	}
	if rowsB, _, err := s.rt.Sessions().LoadContextEvents(context.Background(), sid, sessions.ContextScope(rootB), "", false, nil, 0); err != nil || len(rowsB) != 0 {
		t.Fatalf("nothing may be written under the new workspace: rows=%d err=%v", len(rowsB), err)
	}
	if note := modelLogTail(t, s.rt.Sessions(), rootA, sid); note == nil || note.Content != "still the same log" {
		t.Fatalf("the mirror must keep writing where the model reads: %+v", note)
	}
}
