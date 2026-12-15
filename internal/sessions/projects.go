package sessions

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// chat_session_projects binds a conversation to the project (internal/projects)
// it runs in. Both the id and the root are stored: the id groups conversations
// in the UI, the root is the snapshot that keeps a history readable after the
// project is renamed or removed. No foreign key, like session_modes and
// chat_session_experts: ACP and gateway sessions may be bound before (or
// without) a chat_sessions row.
const sessionProjectsSchema = `
CREATE TABLE IF NOT EXISTS chat_session_projects (
	session_id   TEXT PRIMARY KEY,
	project_id   TEXT NOT NULL,
	project_root TEXT NOT NULL,
	bound_at     INTEGER NOT NULL
);`

// ProjectRef is the project a conversation belongs to. The zero value means
// "not bound to one" (a session from before projects existed, or one created by
// a transport that does not know about them).
type ProjectRef struct {
	ProjectID   string `json:"project_id"`
	ProjectRoot string `json:"project_root"`
}

// SetProject binds a conversation to a project, replacing an earlier binding.
// An empty project id or root removes the binding.
func (s *Store) SetProject(ctx context.Context, sessionID, projectID, projectRoot string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return errors.New("empty session id")
	}
	projectID = strings.TrimSpace(projectID)
	projectRoot = strings.TrimSpace(projectRoot)
	if projectID == "" || projectRoot == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM chat_session_projects WHERE session_id = ?`, sessionID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO chat_session_projects (session_id, project_id, project_root, bound_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			project_id = excluded.project_id,
			project_root = excluded.project_root,
			bound_at = excluded.bound_at
	`, sessionID, projectID, projectRoot, time.Now().Unix())
	return err
}

// Project returns the project a conversation is bound to, the zero ProjectRef
// when it is not bound to one.
func (s *Store) Project(ctx context.Context, sessionID string) (ProjectRef, error) {
	var ref ProjectRef
	err := s.db.QueryRowContext(ctx,
		`SELECT project_id, project_root FROM chat_session_projects WHERE session_id = ?`,
		strings.TrimSpace(sessionID)).Scan(&ref.ProjectID, &ref.ProjectRoot)
	if errors.Is(err, sql.ErrNoRows) {
		return ProjectRef{}, nil
	}
	return ref, err
}

// projectRefsChunk keeps one query well under SQLite's bound-variable limit.
const projectRefsChunk = 200

// ProjectRefs returns the projects of the given sessions, keyed by id. An id
// with no binding is simply absent, so the caller decides what to call it.
func (s *Store) ProjectRefs(ctx context.Context, ids []string) (map[string]ProjectRef, error) {
	out := make(map[string]ProjectRef, len(ids))
	seen := make(map[string]struct{}, len(ids))
	uniq := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	for start := 0; start < len(uniq); start += projectRefsChunk {
		chunk := uniq[start:min(start+projectRefsChunk, len(uniq))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.db.QueryContext(ctx,
			`SELECT session_id, project_id, project_root FROM chat_session_projects WHERE session_id IN (?`+
				strings.Repeat(",?", len(chunk)-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			var ref ProjectRef
			if err := rows.Scan(&id, &ref.ProjectID, &ref.ProjectRoot); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = ref
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
