package core

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	_ "modernc.org/sqlite"

	agentdb "agentgo/internal/db"
	"agentgo/internal/governance"
	"agentgo/internal/sessions"
)

func openTestStore(t *testing.T) *sessions.Store {
	t.Helper()
	conn, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := agentdb.Configure(conn); err != nil {
		t.Fatal(err)
	}
	st, err := sessions.Open(conn)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// A session id that arrives from outside (HTTP gateway) has no row yet: the
// transcript must create it, and the next turn must see the earlier ones.
func TestTranscriptSecondTurnSeesFirstForUnknownSession(t *testing.T) {
	ctx := context.Background()
	tr := NewTranscript(openTestStore(t))

	if h := tr.History(ctx, "gw-1"); len(h) != 0 {
		t.Fatalf("fresh session has history: %v", h)
	}

	tr.Begin(ctx, "gw-1", "记住代号 蓝鲸-7319", nil)
	tr.Finish("gw-1", []Message{{Role: "assistant", Content: "好的"}})

	h := tr.History(ctx, "gw-1")
	if len(h) != 2 || h[0].Role != schema.User || h[0].Content != "记住代号 蓝鲸-7319" ||
		h[1].Role != schema.Assistant || h[1].Content != "好的" {
		t.Fatalf("second turn would not see the first: %+v", h)
	}
}

// Begin must hand the run the history WITHOUT the message of the turn it starts.
func TestTranscriptBeginExcludesCurrentUserMessage(t *testing.T) {
	ctx := context.Background()
	tr := NewTranscript(openTestStore(t))
	tr.Begin(ctx, "s", "first", nil)
	tr.Finish("s", []Message{{Role: "assistant", Content: "a1"}})

	before := tr.History(ctx, "s")
	tr.Begin(ctx, "s", "second", nil)
	if len(before) != 2 {
		t.Fatalf("history before second turn = %d messages, want 2", len(before))
	}
	after := tr.History(ctx, "s")
	if len(after) != 3 || after[2].Content != "second" {
		t.Fatalf("user message not stored: %+v", after)
	}
}

func TestTranscriptApprovalRowsAreStoredButNotReplayed(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	tr := NewTranscript(st)
	tr.Begin(ctx, "s", "run it", nil)
	tr.Finish("s", []Message{{Role: "assistant", Type: "approval", Content: "need ok",
		ApprovalID: "ap1", ToolName: "execute_bash", Arguments: "{}", Status: "pending",
		Patch: &governance.FilePatchIntent{Kind: "edit", Hash: "abc123", Files: []string{"a.go"}, Edits: 1}}})

	rows, err := st.GetMessages(ctx, "s", 10)
	if err != nil || len(rows) != 2 || rows[1].Type != "approval" || rows[1].MetaJSON == "" {
		t.Fatalf("approval row not stored with meta: %+v err=%v", rows, err)
	}
	if !strings.Contains(rows[1].MetaJSON, `"patch"`) || !strings.Contains(rows[1].MetaJSON, `"abc123"`) {
		t.Fatalf("approval transcript must persist canonical patch metadata: %s", rows[1].MetaJSON)
	}
	if h := tr.History(ctx, "s"); len(h) != 1 {
		t.Fatalf("approval rows must not be replayed to the model: %+v", h)
	}
}

func TestTranscriptNilLogIsInert(t *testing.T) {
	tr := NewTranscript(nil)
	ctx := tr.Begin(context.Background(), "s", "x", nil)
	tr.Finish("s", []Message{{Role: "assistant", Content: "y"}})
	if ctx == nil || tr.History(ctx, "s") != nil {
		t.Fatal("nil log must disable persistence without panicking")
	}
}

// fakeModelLog records what a note puts into the conversation the model replays.
type fakeModelLog struct {
	lines []string
	ids   []string
}

func (f *fakeModelLog) AppendConversationLine(_ context.Context, sessionID, role, content, eventID string) error {
	f.lines = append(f.lines, sessionID+"|"+role+"|"+content)
	f.ids = append(f.ids, eventID)
	return nil
}

// A line written between turns must reach both stores: the UI transcript and the
// log the model reads on its next turn.
func TestTranscriptNotesReachTheUIAndTheModel(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	if err := st.EnsureSession(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	ml := &fakeModelLog{}
	tr := NewTranscript(st).WithModelLog(ml)

	tr.Note("s", "文件已回退", map[string]any{"kind": "workspace_rollback"})
	tr.NoteAs("s", "system", "看门狗停止了这次运行", map[string]any{"source": "watchdog"})
	tr.Note("", "no session", nil)
	tr.Note("s", "   ", nil)

	rows, err := st.GetMessages(ctx, "s", 10)
	if err != nil || len(rows) != 2 {
		t.Fatalf("ui transcript = %+v err=%v", rows, err)
	}
	if rows[0].Role != "assistant" || rows[0].Content != "文件已回退" || rows[1].Role != "system" {
		t.Fatalf("ui rows lost their role: %+v", rows)
	}
	if rows[1].Content != SystemNotePrefix+"看门狗停止了这次运行" {
		t.Fatalf("a system line must carry the shared prefix: %q", rows[1].Content)
	}
	if !strings.Contains(rows[0].MetaJSON, "workspace_rollback") {
		t.Fatalf("ui meta not stored: %s", rows[0].MetaJSON)
	}
	want := []string{"s|assistant|文件已回退", "s|system|" + SystemNotePrefix + "看门狗停止了这次运行"}
	if len(ml.lines) != len(want) || ml.lines[0] != want[0] || ml.lines[1] != want[1] {
		t.Fatalf("model log = %v, want %v", ml.lines, want)
	}
	if len(ml.ids) != 2 || ml.ids[0] == "" || ml.ids[1] == "" || ml.ids[0] == ml.ids[1] {
		t.Fatalf("each mirrored line must carry its transcript id: %v", ml.ids)
	}
}
