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
// Both belong to a project (a workspace folder): switching project switches the team's
// conversations and board with it. The project id "" is "no project" and works like any other.
type TeamStore struct {
	db *sql.DB
}

// Hand-off states.
const (
	HandoffRunning  = "running"
	HandoffWaiting  = "waiting" // the member stopped on an operation only the person can approve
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

// NewTeamStore creates the tables and brings an older database up to date. A hand-off still marked
// running belonged to a process that is gone, so it is closed as failed.
func NewTeamStore(conn *sql.DB) (*TeamStore, error) {
	if conn == nil {
		return nil, errors.New("team store: nil db")
	}
	s := &TeamStore{db: conn}
	if _, err := conn.Exec(`
		CREATE TABLE IF NOT EXISTS team_threads (
			project_id TEXT NOT NULL DEFAULT '',
			agent_key TEXT NOT NULL,
			session_id TEXT NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (project_id, agent_key)
		);
		CREATE TABLE IF NOT EXISTS team_handoffs (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL DEFAULT '',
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
		CREATE TABLE IF NOT EXISTS team_profiles (
			project_id TEXT PRIMARY KEY,
			data TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_team_handoffs_created ON team_handoffs(created_at DESC);
	`); err != nil {
		return nil, err
	}
	if err := s.migrateToProjects(); err != nil {
		return nil, err
	}
	if _, err := conn.Exec(`CREATE INDEX IF NOT EXISTS idx_team_handoffs_project ON team_handoffs(project_id, created_at DESC)`); err != nil {
		return nil, err
	}
	if _, err := conn.Exec(`UPDATE team_handoffs SET status=?, result=?, updated_at=? WHERE status=?`,
		HandoffFailed, "应用中途退出，这次派活被中断", time.Now().Unix(), HandoffRunning); err != nil {
		return nil, err
	}
	if err := s.initTaskTemplates(); err != nil {
		return nil, err
	}
	if err := s.initTaskGraphs(); err != nil {
		return nil, err
	}
	if err := s.initMemberMail(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *TeamStore) hasColumn(table, column string) (bool, error) {
	rows, err := s.db.Query(`SELECT name FROM pragma_table_info(?)`, table)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// sessionProject is the project a conversation was bound to ('' when it has none yet).
const sessionProject = `COALESCE((SELECT p.project_id FROM chat_session_projects p WHERE p.session_id = %s), '')`

// migrateToProjects gives the thread and hand-off tables of an older database a project: rows
// take the project their conversation was bound to; the ones that were never bound stay ''
// and go to the first project that opens the team (see adoptUnbound).
func (s *TeamStore) migrateToProjects() error {
	hasThreads, err := s.hasColumn("team_threads", "project_id")
	if err != nil {
		return err
	}
	if !hasThreads {
		if err := s.rebuildThreads(); err != nil {
			return err
		}
	}
	hasHandoffs, err := s.hasColumn("team_handoffs", "project_id")
	if err != nil {
		return err
	}
	if !hasHandoffs {
		if _, err := s.db.Exec(`ALTER TABLE team_handoffs ADD COLUMN project_id TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
		if _, err := s.db.Exec(`UPDATE team_handoffs SET project_id = ` + strings.Replace(sessionProject, "%s", "team_handoffs.session_id", 1)); err != nil {
			return err
		}
	}
	return nil
}

func (s *TeamStore) rebuildThreads() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`ALTER TABLE team_threads RENAME TO team_threads_old`,
		`CREATE TABLE team_threads (
			project_id TEXT NOT NULL DEFAULT '',
			agent_key TEXT NOT NULL,
			session_id TEXT NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (project_id, agent_key)
		)`,
		`INSERT INTO team_threads(project_id, agent_key, session_id, updated_at)
			SELECT ` + strings.Replace(sessionProject, "%s", "o.session_id", 1) + `, o.agent_key, o.session_id, o.updated_at FROM team_threads_old o`,
		`DROP TABLE team_threads_old`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// adoptUnbound hands the rows that belong to no project (a conversation that was never bound, or
// one from before projects existed) to project: the first one that opens the team keeps them.
func (s *TeamStore) adoptUnbound(ctx context.Context, project string) error {
	if project == "" {
		return nil
	}
	// A thread the project already has wins; the unbound duplicate stays unbound and is ignored.
	if _, err := s.db.ExecContext(ctx, `
		UPDATE team_threads SET project_id=? WHERE project_id='' AND agent_key NOT IN (
			SELECT agent_key FROM team_threads WHERE project_id=?)`, project, project); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE team_handoffs SET project_id=? WHERE project_id=''`, project)
	return err
}

// BindThread makes sessionID the agent's permanent conversation in the project, replacing an earlier one.
func (s *TeamStore) BindThread(ctx context.Context, project, agentKey, sessionID string) error {
	agentKey, sessionID = strings.TrimSpace(agentKey), strings.TrimSpace(sessionID)
	if agentKey == "" || sessionID == "" {
		return errors.New("agent key and session id required")
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO team_threads(project_id, agent_key, session_id, updated_at) VALUES(?,?,?,?)
		ON CONFLICT(project_id, agent_key) DO UPDATE SET session_id=excluded.session_id, updated_at=excluded.updated_at`,
		project, agentKey, sessionID, time.Now().Unix())
	return err
}

// ClearThread lets the agent start a fresh conversation next time; the old one stays in the database.
func (s *TeamStore) ClearThread(ctx context.Context, project, agentKey string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM team_threads WHERE project_id=? AND agent_key=?`, project, strings.TrimSpace(agentKey))
	return err
}

// Threads lists the project's agent conversations that still exist. When the management agent has none
// yet, the most recent conversation it ran in before threads existed becomes its thread.
func (s *TeamStore) Threads(ctx context.Context, project string) ([]TeamThread, error) {
	if err := s.adoptUnbound(ctx, project); err != nil {
		return nil, err
	}
	if err := s.adoptManagerThread(ctx, project); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.agent_key, t.session_id, s.updated_at,
		       (SELECT COUNT(*) FROM chat_messages m WHERE m.session_id=t.session_id AND m.role IN ('user','assistant'))
		FROM team_threads t JOIN chat_sessions s ON s.id=t.session_id
		WHERE t.project_id=?
		ORDER BY s.updated_at DESC`, project)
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

// adoptManagerThread gives a project with no manager thread its most recent manager conversation
// (one bound to this project, or to none): the ones bound to another project are not its own.
func (s *TeamStore) adoptManagerThread(ctx context.Context, project string) error {
	var have int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM team_threads t JOIN chat_sessions s ON s.id=t.session_id WHERE t.project_id=? AND t.agent_key=?`,
		project, ManagerAgentKey).Scan(&have); err != nil {
		return err
	}
	if have > 0 {
		return nil
	}
	var sid string
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id FROM chat_session_experts e JOIN chat_sessions s ON s.id=e.session_id
		WHERE e.expert_id=? AND `+strings.Replace(sessionProject, "%s", "s.id", 1)+` IN (?, '')
		ORDER BY s.updated_at DESC LIMIT 1`, managerExpertID, project).Scan(&sid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.BindThread(ctx, project, ManagerAgentKey, sid)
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

// BeginHandoff records a task given to a member and returns its id. The record belongs to the project the
// conversation is bound to. title is the card's heading as the manager wrote it; empty falls back to the
// task's first line.
func (s *TeamStore) BeginHandoff(ctx context.Context, sessionID, agentID, agentName, title, task string) (string, error) {
	if strings.TrimSpace(title) == "" {
		title = task
	}
	now := time.Now()
	id := "ho_" + now.Format("20060102150405") + "_" + uuid.New().String()[:8]
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO team_handoffs(id, project_id, session_id, agent_id, agent_name, title, task, status, created_at, updated_at)
		VALUES(?, `+strings.Replace(sessionProject, "%s", "?", 1)+`, ?,?,?,?,?,?,?,?)`,
		id, sessionID, sessionID, agentID, agentName, handoffTitle(title), task, HandoffRunning, now.Unix(), now.Unix())
	return id, err
}

// FinishHandoff closes a hand-off with how it ended and what the member said.
func (s *TeamStore) FinishHandoff(ctx context.Context, id, status, result string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE team_handoffs SET status=?, result=?, updated_at=? WHERE id=?`,
		status, clipRunes(result, handoffResultRunes), time.Now().Unix(), id)
	if err == nil {
		s.mirrorHandoff(ctx, id, status, result)
	}
	return err
}

// WaitingHandoffs returns every hand-off, of any project, whose member stopped for the person.
func (s *TeamStore) WaitingHandoffs(ctx context.Context) ([]TeamHandoff, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, agent_id, agent_name, title, task, status, result, created_at, updated_at
		FROM team_handoffs WHERE status=? ORDER BY created_at`, HandoffWaiting)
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

// GetHandoff returns one hand-off; ok is false when there is none under that id.
func (s *TeamStore) GetHandoff(ctx context.Context, id string) (h TeamHandoff, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT id, session_id, agent_id, agent_name, title, task, status, result, created_at, updated_at
		FROM team_handoffs WHERE id=?`, id).
		Scan(&h.ID, &h.SessionID, &h.AgentID, &h.AgentName, &h.Title, &h.Task, &h.Status, &h.Result, &h.CreatedAt, &h.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return TeamHandoff{}, false, nil
	}
	return h, err == nil, err
}

// ListHandoffs returns the project's hand-offs, newest first.
func (s *TeamStore) ListHandoffs(ctx context.Context, project string, limit int) ([]TeamHandoff, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	if err := s.adoptUnbound(ctx, project); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, session_id, agent_id, agent_name, title, task, status, result, created_at, updated_at
		FROM team_handoffs WHERE project_id=? ORDER BY created_at DESC, rowid DESC LIMIT ?`, project, limit)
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
