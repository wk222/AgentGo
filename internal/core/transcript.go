package core

import (
	"context"
	"log"
	"strings"

	"github.com/cloudwego/eino/schema"

	"agentgo/internal/agent"
	"agentgo/internal/governance"
	"agentgo/internal/sessions"
)

// Log is the persistence a chat turn needs; *sessions.Store satisfies it.
type Log interface {
	EnsureSession(ctx context.Context, id string) error
	GetMessages(ctx context.Context, sessionID string, limit int) ([]sessions.Message, error)
	AppendMessage(ctx context.Context, sessionID, role, content, msgType string, meta map[string]any) (string, error)
	AutoTitleFromUserMessage(ctx context.Context, sessionID, content string) error
}

// ModelLog is the conversation the model itself replays. A host-authored line
// that only reaches the UI transcript is invisible to the next turn (after a
// rollback the model still believes in the files it just lost), so every line
// written between turns goes to both. *agent.Runner satisfies it, using the
// transcript row id as the event id so a retried mirror stays idempotent.
type ModelLog interface {
	AppendConversationLine(ctx context.Context, sessionID, role, content, eventID string) error
}

// SystemNotePrefix marks a runtime record the person sees as a system line and
// the model must read as host context. One prefix keeps both stores telling the
// same story.
const SystemNotePrefix = "【系统记录】"

// Message is one reply message of a finished turn, in persistable form.
type Message struct {
	Role    string
	Content string
	Type    string // "" or "text" for prose; "approval" / "question" carry the fields below
	// approval / question fields
	ApprovalID string
	ToolName   string
	Arguments  string
	Status     string
	Patch      *governance.FilePatchIntent
}

func (m Message) meta() map[string]any {
	meta := map[string]any{}
	if m.Type == "approval" || m.Type == "question" {
		meta["approval_id"] = m.ApprovalID
		meta["tool_name"] = m.ToolName
		meta["arguments"] = m.Arguments
		meta["status"] = m.Status
		if m.Patch != nil {
			meta["patch"] = m.Patch
		}
	}
	return meta
}

// Transcript owns the conversation record of a session: it loads the history a
// run starts from and stores what the user and the agent said. Every entry
// point must go through it, otherwise a session forgets its earlier turns.
type Transcript struct {
	log         Log
	modelLog    ModelLog // see WithModelLog; nil keeps host lines UI-only
	artifactDir string   // see WithArtifactDir
}

// NewTranscript returns a Transcript over log. A nil log disables persistence.
func NewTranscript(log Log) *Transcript { return &Transcript{log: log} }

// WithModelLog mirrors host-authored lines into the conversation the model
// replays. Without it those lines stay in the UI transcript only.
func (t *Transcript) WithModelLog(m ModelLog) *Transcript {
	if t != nil {
		t.modelLog = m
	}
	return t
}

// History returns the replayable history of a session (empty when unknown).
func (t *Transcript) History(ctx context.Context, sessionID string) []*schema.Message {
	if t == nil || t.log == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	msgs, err := t.log.GetMessages(ctx, sessionID, 500)
	if err != nil {
		return nil
	}
	return BuildHistory(msgs, HistoryMaxMessages, HistoryMaxRunes)
}

// Begin prepares a turn: it makes sure the session exists, loads the history
// into the returned context, then stores the user message. The history is read
// first, so it never contains the message of the turn being started.
func (t *Transcript) Begin(ctx context.Context, sessionID, userText string, images []string) context.Context {
	sessionID = strings.TrimSpace(sessionID)
	if t == nil || t.log == nil || sessionID == "" {
		return ctx
	}
	_ = t.log.EnsureSession(context.Background(), sessionID)
	// Capture before writing the current user message: migration must not import it twice.
	source, historyErr := t.log.GetMessages(ctx, sessionID, 500)
	ctx = agent.WithHistory(ctx, BuildHistory(source, HistoryMaxMessages, HistoryMaxRunes))
	ctx = agent.WithMigrationHistory(ctx, func(loadCtx context.Context) ([]*schema.Message, error) {
		if historyErr != nil {
			return nil, historyErr
		}
		return BuildMigrationHistory(loadCtx, source)
	})
	var meta map[string]any
	if extra := TurnMetaFrom(ctx); len(images) > 0 || len(extra) > 0 {
		meta = make(map[string]any, len(extra)+1)
		for k, v := range extra {
			meta[k] = v
		}
		if len(images) > 0 {
			meta["images"] = images
		}
	}
	pctx := context.Background() // the record must survive cancellation of the run
	_, _ = t.log.AppendMessage(pctx, sessionID, "user", userText, "text", meta)
	_ = t.log.AutoTitleFromUserMessage(pctx, sessionID, userText)
	return t.RecordEvidence(ctx, sessionID)
}

// Note stores a line about something that happened to the workspace between
// turns (a rollback, say) for the person and for the model. It is stored as an
// assistant text message, so the model reads it as part of the history on the
// next turn; the UI can draw it as a divider through meta["kind"].
func (t *Transcript) Note(sessionID, text string, meta map[string]any) {
	t.NoteAs(sessionID, "assistant", text, meta)
}

// NoteAs is Note with an explicit role, for runtime records the UI draws as
// system lines (the watchdog, background tasks). Both stores get the line, under
// the same 【系统记录】 prefix, so what the person sees and what the next turn
// reads cannot drift apart.
func (t *Transcript) NoteAs(sessionID, role, text string, meta map[string]any) {
	sessionID = strings.TrimSpace(sessionID)
	text = strings.TrimSpace(text)
	if t == nil || t.log == nil || sessionID == "" || text == "" {
		return
	}
	if role != "assistant" && !strings.HasPrefix(text, SystemNotePrefix) {
		text = SystemNotePrefix + text
	}
	pctx := context.Background() // the record must survive cancellation of the run
	messageID, err := t.log.AppendMessage(pctx, sessionID, role, text, "text", meta)
	if err != nil {
		log.Printf("[transcript] note session=%s: %v", sessionID, err)
		return
	}
	if t.modelLog == nil {
		return
	}
	// The row id is the event id: replaying this note cannot store it twice.
	if err := t.modelLog.AppendConversationLine(pctx, sessionID, role, text, messageID); err != nil {
		log.Printf("[transcript] mirror note session=%s: %v", sessionID, err)
	}
}

// Finish stores the reply messages of a turn.
func (t *Transcript) Finish(sessionID string, msgs []Message) {
	sessionID = strings.TrimSpace(sessionID)
	if t == nil || t.log == nil || sessionID == "" {
		return
	}
	pctx := context.Background()
	for _, m := range msgs {
		typ := m.Type
		if typ == "" {
			typ = "text"
		}
		_, _ = t.log.AppendMessage(pctx, sessionID, m.Role, m.Content, typ, m.meta())
	}
}
