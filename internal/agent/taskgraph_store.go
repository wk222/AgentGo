package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Task states of a task graph. running, waiting, done, failed and canceled are the board's own words (a task that
// has started shares its record with the board); pending and skipped exist only here.
const (
	TaskPending  = "pending"
	TaskSkipped  = "skipped" // never started: something it depends on did not finish, or the graph was stopped
	GraphRunning = "running"
	GraphWaiting = "waiting" // nothing is working, but a task waits for the person; the graph goes on when they answer
)

// TeamRun is one task graph the manager handed to the team.
type TeamRun struct {
	ID            string `json:"id"`
	SessionID     string `json:"session_id"`
	Goal          string `json:"goal"`
	GraphHash     string `json:"graph_hash"`
	Status        string `json:"status"` // running, waiting, done, failed or canceled
	MaxConcurrent int    `json:"max_concurrent"`
	Summary       string `json:"summary"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

// TeamTask is one node of a graph.
type TeamTask struct {
	ID        string   `json:"id"` // <run id>:<local id>
	RunID     string   `json:"run_id"`
	LocalID   string   `json:"local_id"`
	AgentID   string   `json:"agent_id"`
	AgentName string   `json:"agent_name"`
	Title     string   `json:"title"`
	Task      string   `json:"task"`
	DependsOn []string `json:"depends_on"`
	Status    string   `json:"status"`
	HandoffID string   `json:"handoff_id"`
	Result    string   `json:"result"`
	Seq       int      `json:"seq"`
	UpdatedAt int64    `json:"updated_at"`
}

const taskGraphSchema = `
	CREATE TABLE IF NOT EXISTS team_runs (
		id TEXT PRIMARY KEY,
		project_id TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL,
		goal TEXT NOT NULL DEFAULT '',
		graph_hash TEXT NOT NULL,
		status TEXT NOT NULL,
		max_concurrent INTEGER NOT NULL,
		summary TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS team_tasks (
		id TEXT PRIMARY KEY,
		run_id TEXT NOT NULL,
		local_id TEXT NOT NULL,
		agent_id TEXT NOT NULL DEFAULT '',
		agent_name TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL DEFAULT '',
		task TEXT NOT NULL DEFAULT '',
		depends_on TEXT NOT NULL DEFAULT '[]',
		status TEXT NOT NULL,
		handoff_id TEXT NOT NULL DEFAULT '',
		result TEXT NOT NULL DEFAULT '',
		seq INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_team_runs_project ON team_runs(project_id, created_at DESC);
	CREATE INDEX IF NOT EXISTS idx_team_tasks_run ON team_tasks(run_id, seq);
	CREATE INDEX IF NOT EXISTS idx_team_tasks_handoff ON team_tasks(handoff_id);
`

// initTaskGraphs creates the graph tables and closes what a process that is gone left unfinished. A graph is not
// carried over a restart (its scheduler's memory is gone): a task that was being worked on lost its run with the
// process, so it is failed; a task that never started is canceled; the graph is failed. A task that waits for the
// person keeps its board record, which the pause reconciler settles and which still resumes the member, but the
// graph it belonged to stays closed.
func (s *TeamStore) initTaskGraphs() error {
	if _, err := s.db.Exec(taskGraphSchema); err != nil {
		return err
	}
	now := time.Now().Unix()
	const lost = "应用中途退出，这次任务被中断"
	if _, err := s.db.Exec(`UPDATE team_tasks SET status=?, result=?, updated_at=? WHERE status=?`, HandoffFailed, lost, now, HandoffRunning); err != nil {
		return err
	}
	if _, err := s.db.Exec(`UPDATE team_tasks SET status=?, result=?, updated_at=? WHERE status=? AND run_id IN (SELECT id FROM team_runs WHERE status IN (?,?))`,
		HandoffCanceled, "应用重启后任务图没有继续", now, TaskPending, GraphRunning, GraphWaiting); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE team_runs SET status=?, summary=?, updated_at=? WHERE status IN (?,?)`,
		HandoffFailed, "应用重启，任务图没有继续", now, GraphRunning, GraphWaiting)
	return err
}

// CreateRun stores a graph with all its tasks pending.
func (s *TeamStore) CreateRun(ctx context.Context, sessionID, goal, hash string, maxConcurrent int, tasks []TeamTask) (TeamRun, error) {
	now := time.Now().Unix()
	run := TeamRun{ID: "gr_" + time.Now().Format("20060102150405") + "_" + uuid.New().String()[:8], SessionID: sessionID,
		Goal: clipRunes(goal, handoffTitleRunes*4), GraphHash: hash, Status: GraphRunning, MaxConcurrent: maxConcurrent, CreatedAt: now, UpdatedAt: now}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return TeamRun{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO team_runs(id, project_id, session_id, goal, graph_hash, status, max_concurrent, created_at, updated_at)
		VALUES(?, `+strings.Replace(sessionProject, "%s", "?", 1)+`, ?,?,?,?,?,?,?)`,
		run.ID, sessionID, sessionID, run.Goal, hash, run.Status, maxConcurrent, now, now); err != nil {
		return TeamRun{}, err
	}
	for i, t := range tasks {
		deps, _ := json.Marshal(t.DependsOn)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO team_tasks(id, run_id, local_id, agent_id, agent_name, title, task, depends_on, status, seq, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			run.ID+":"+t.LocalID, run.ID, t.LocalID, t.AgentID, t.AgentName, handoffTitle(t.Title), t.Task, string(deps), TaskPending, i, now); err != nil {
			return TeamRun{}, err
		}
	}
	return run, tx.Commit()
}

const runCols = `id, session_id, goal, graph_hash, status, max_concurrent, summary, created_at, updated_at`

func scanRun(sc interface{ Scan(...any) error }) (TeamRun, error) {
	var r TeamRun
	err := sc.Scan(&r.ID, &r.SessionID, &r.Goal, &r.GraphHash, &r.Status, &r.MaxConcurrent, &r.Summary, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}

// GetRun returns one graph; ok is false when there is none under that id.
func (s *TeamStore) GetRun(ctx context.Context, id string) (TeamRun, bool, error) {
	r, err := scanRun(s.db.QueryRowContext(ctx, `SELECT `+runCols+` FROM team_runs WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return TeamRun{}, false, nil
	}
	return r, err == nil, err
}

// ActiveRunByHash finds the unfinished graph of a conversation that has this exact content, so a model that
// submits the same graph twice does not start it twice.
func (s *TeamStore) ActiveRunByHash(ctx context.Context, sessionID, hash string) (TeamRun, bool, error) {
	r, err := scanRun(s.db.QueryRowContext(ctx, `SELECT `+runCols+` FROM team_runs
		WHERE session_id=? AND graph_hash=? AND status IN (?,?) ORDER BY created_at DESC LIMIT 1`, sessionID, hash, GraphRunning, GraphWaiting))
	if errors.Is(err, sql.ErrNoRows) {
		return TeamRun{}, false, nil
	}
	return r, err == nil, err
}

// ListRuns returns the project's graphs, newest first.
func (s *TeamStore) ListRuns(ctx context.Context, project string, limit int) ([]TeamRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+runCols+` FROM team_runs WHERE project_id=? ORDER BY created_at DESC, rowid DESC LIMIT ?`, project, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TeamRun
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LatestRunOfSession returns the newest graph a conversation submitted.
func (s *TeamStore) LatestRunOfSession(ctx context.Context, sessionID string) (TeamRun, bool, error) {
	r, err := scanRun(s.db.QueryRowContext(ctx, `SELECT `+runCols+` FROM team_runs WHERE session_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return TeamRun{}, false, nil
	}
	return r, err == nil, err
}

// SetRunStatus records how far a graph got.
func (s *TeamStore) SetRunStatus(ctx context.Context, id, status, summary string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE team_runs SET status=?, summary=?, updated_at=? WHERE id=?`, status, clipRunes(summary, 500), time.Now().Unix(), id)
	return err
}

// Tasks returns a graph's tasks in the order the manager listed them.
func (s *TeamStore) Tasks(ctx context.Context, runID string) ([]TeamTask, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, run_id, local_id, agent_id, agent_name, title, task, depends_on, status, handoff_id, result, seq, updated_at
		FROM team_tasks WHERE run_id=? ORDER BY seq`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TeamTask
	for rows.Next() {
		var t TeamTask
		var deps string
		if err := rows.Scan(&t.ID, &t.RunID, &t.LocalID, &t.AgentID, &t.AgentName, &t.Title, &t.Task, &deps, &t.Status, &t.HandoffID, &t.Result, &t.Seq, &t.UpdatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(deps), &t.DependsOn); err != nil || t.DependsOn == nil {
			t.DependsOn = []string{}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// StartTask moves a pending task to running and ties it to its board record. False when it was not pending any
// more (stopped meanwhile), in which case it must not be started.
func (s *TeamStore) StartTask(ctx context.Context, taskID, handoffID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE team_tasks SET status=?, handoff_id=?, updated_at=? WHERE id=? AND status=?`,
		HandoffRunning, handoffID, time.Now().Unix(), taskID, TaskPending)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// EndPendingTask closes a task that never started (skipped, or canceled with its graph). False when it had started.
func (s *TeamStore) EndPendingTask(ctx context.Context, taskID, status, reason string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE team_tasks SET status=?, result=?, updated_at=? WHERE id=? AND status=?`,
		status, clipRunes(reason, handoffResultRunes), time.Now().Unix(), taskID, TaskPending)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// FailDoneTask turns a task that reported done into a failed one (its deliverables were not there). False when the
// task was not done any more.
func (s *TeamStore) FailDoneTask(ctx context.Context, taskID, reason string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE team_tasks SET status=?, result=?, updated_at=? WHERE id=? AND status=?`,
		HandoffFailed, clipRunes(reason, handoffResultRunes), time.Now().Unix(), taskID, HandoffDone)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// RunOfHandoff names the graph a board record belongs to ("" when it is a plain hand-off).
func (s *TeamStore) RunOfHandoff(ctx context.Context, handoffID string) (string, error) {
	if handoffID == "" {
		return "", nil
	}
	var run string
	err := s.db.QueryRowContext(ctx, `SELECT run_id FROM team_tasks WHERE handoff_id=?`, handoffID).Scan(&run)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return run, err
}

// mirrorHandoff carries a board record's state to the task that owns it. The record is where a task's life is
// told (the member's run, the person's decision and the restart reconciler all close it), so the task follows it.
func (s *TeamStore) mirrorHandoff(ctx context.Context, handoffID, status, result string) {
	_, _ = s.db.ExecContext(ctx, `UPDATE team_tasks SET status=?, result=?, updated_at=? WHERE handoff_id=? AND status IN (?,?)`,
		status, clipRunes(result, handoffResultRunes), time.Now().Unix(), handoffID, HandoffRunning, HandoffWaiting)
}
