package agent

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// TeamStore keeps what Work Team needs to outlive a restart: which conversation is each
// agent's permanent thread, and the record of every hand-off the management agent made
// (the transcript does not keep tool calls, so this is the only trace of who did what).
type TeamStore struct {
	db *sql.DB
}

// Hand-off states.
const (
	HandoffRunning  = "running"
	HandoffDone     = "done"
	HandoffFailed   = "failed"
	HandoffCanceled = "canceled"
)

const (
	handoffTitleRunes  = 60
	handoffResultRunes = 6000
	// ManagerAgentKey is the thread key of the management agent; a member's key is its sub-agent id.
	ManagerAgentKey = "manager"
	managerExpertID = "team-manager"
)

// TeamThread is one agent's permanent conversation, with what the sidebar row shows.
type TeamThread struct {
	AgentKey  string `json:"agent_key"`
	SessionID string `json:"session_id"`
	Preview   string `json:"preview"`
	Messages  int    `json:"message_count"`
	UpdatedAt int64  `json:"updated_at"`
}

// TeamHandoff is one task the management agent gave to a member.
type TeamHandoff struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
	Title     string `json:"title"`
	Task      string `json:"task"`
	Status    string `json:"status"`
	Result    string `json:"result"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// NewTeamStore creates the tables. A hand-off still marked running belonged to a process that is gone, so it is closed as failed.
func NewTeamStore(conn *sql.DB) (*TeamStore, error) {
	if conn == nil {
		return nil, errors.New("team store: nil db")
	}
	s := &TeamStore{db: conn}
	if _, err := conn.Exec(`
		CREATE TABLE IF NOT EXISTS team_threads (
			agent_key TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS team_handoffs (
			id TEXT PRIMARY KEY,
			session_id TEXT NOT NULL,
			agent_id TEXT NOT NULL DEFAULT '',
			agent_name TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL DEFAULT '',
			task TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			result TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_team_handoffs_created ON team_handoffs(created_at DESC);
	`); err != nil {
		return nil, err
	}
	if _, err := conn.Exec(`UPDATE team_handoffs SET status=?, result=?, updated_at=? WHERE status=?`,
		HandoffFailed, "应用中途退出，这次派活被中断", time.Now().Unix(), HandoffRunning); err != nil {
		return nil, err
	}
	return s, nil
}

// BindThread makes sessionID the agent's permanent conversation, replacing an earlier one.
func (s *TeamStore) BindThread(ctx context.Context, agentKey, sessionID string) error {
	agentKey, sessionID = strings.TrimSpace(agentKey), strings.TrimSpace(sessionID)
	if agentKey == "" || sessionID == "" {
		return errors.New("agent key and session id required")
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO team_threads(agent_key, session_id, updated_at) VALUES(?,?,?)
		ON CONFLICT(agent_key) DO UPDATE SET session_id=excluded.session_id, updated_at=excluded.updated_at`,
		agentKey, sessionID, time.Now().Unix())
	return err
}

// ClearThread lets the agent start a fresh conversation next time; the old one stays in the database.
func (s *TeamStore) ClearThread(ctx context.Context, agentKey string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM team_threads WHERE agent_key=?`, strings.TrimSpace(agentKey))
	return err
}

// Threads lists the agents' conversations that still exist. When the management agent has none yet,
// the most recent conversation it ran in before threads existed becomes its thread.
func (s *TeamStore) Threads(ctx context.Context) ([]TeamThread, error) {
	if err := s.adoptManagerThread(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.agent_key, t.session_id, s.updated_at,
		       (SELECT COUNT(*) FROM chat_messages m WHERE m.session_id=t.session_id AND m.role IN ('user','assistant'))
		FROM team_threads t JOIN chat_sessions s ON s.id=t.session_id
		ORDER BY s.updated_at DESC`)
	if err != nil {
		return nil, err
	}
	var out []TeamThread
	for rows.Next() {
		var th TeamThread
		if err := rows.Scan(&th.AgentKey, &th.SessionID, &th.UpdatedAt, &th.Messages); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, th)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	for i := range out {
		out[i].Preview = s.lastText(ctx, out[i].SessionID)
	}
	return out, nil
}

func (s *TeamStore) adoptManagerThread(ctx context.Context) error {
	var have int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM team_threads t JOIN chat_sessions s ON s.id=t.session_id WHERE t.agent_key=?`,
		ManagerAgentKey).Scan(&have); err != nil {
		return err
	}
	if have > 0 {
		return nil
	}
	var sid string
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id FROM chat_session_experts e JOIN chat_sessions s ON s.id=e.session_id
		WHERE e.expert_id=? ORDER BY s.updated_at DESC LIMIT 1`, managerExpertID).Scan(&sid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.BindThread(ctx, ManagerAgentKey, sid)
}

// lastText is the newest line a person or the agent said in a conversation, flattened to one short line.
func (s *TeamStore) lastText(ctx context.Context, sessionID string) string {
	var text string
	_ = s.db.QueryRowContext(ctx, `
		SELECT content FROM chat_messages
		WHERE session_id=? AND role IN ('user','assistant') AND msg_type='text' AND TRIM(content)<>''
		ORDER BY created_at DESC, rowid DESC LIMIT 1`, sessionID).Scan(&text)
	return clipRunes(strings.Join(strings.Fields(text), " "), 80)
}

// BeginHandoff records a task given to a member and returns its id. title is the card's heading as the
// manager wrote it; empty falls back to the task's first line.
func (s *TeamStore) BeginHandoff(ctx context.Context, sessionID, agentID, agentName, title, task string) (string, error) {
	if strings.TrimSpace(title) == "" {
		title = task
	}
	now := time.Now()
	id := "ho_" + now.Format("20060102150405") + "_" + uuid.New().String()[:8]
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO team_handoffs(id, session_id, agent_id, agent_name, title, task, status, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		id, sessionID, agentID, agentName, handoffTitle(title), task, HandoffRunning, now.Unix(), now.Unix())
	return id, err
}

// FinishHandoff closes a hand-off with how it ended and what the member said.
func (s *TeamStore) FinishHandoff(ctx context.Context, id, status, result string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE team_handoffs SET status=?, result=?, updated_at=? WHERE id=?`,
		status, clipRunes(result, handoffResultRunes), time.Now().Unix(), id)
	return err
}

// ListHandoffs returns the newest hand-offs first.
func (s *TeamStore) ListHandoffs(ctx context.Context, limit int) ([]TeamHandoff, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, agent_id, agent_name, title, task, status, result, created_at, updated_at
		FROM team_handoffs ORDER BY created_at DESC, rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TeamHandoff
	for rows.Next() {
		var h TeamHandoff
		if err := rows.Scan(&h.ID, &h.SessionID, &h.AgentID, &h.AgentName, &h.Title, &h.Task, &h.Status, &h.Result, &h.CreatedAt, &h.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// handoffTitle is the first line of a title or task, short enough for a card.
func handoffTitle(text string) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(text), "\n", 2)[0])
	return clipRunes(line, handoffTitleRunes)
}
