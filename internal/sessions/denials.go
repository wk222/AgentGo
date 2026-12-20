package sessions

import (
	"context"
	"strings"
)

// session_denials keeps, per conversation, the tools it was started without (a group-chat reaction runs without a
// shell and git writes). The list has to outlive the process: a conversation resumed after a restart (an approval
// answered late, an interrupted run picked up again) starts from a fresh context that no longer carries it.
// No foreign key, like session_modes: gateway sessions may run before a chat_sessions row exists.
const sessionDenialsSchema = `
CREATE TABLE IF NOT EXISTS session_denials (
	session_id TEXT NOT NULL,
	tool TEXT NOT NULL,
	PRIMARY KEY (session_id, tool)
);`

// AddDenials records tools the conversation must go without; names already recorded are left alone.
func (s *Store) AddDenials(ctx context.Context, sessionID string, tools []string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || len(tools) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, tool := range tools {
		if tool = strings.TrimSpace(tool); tool == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO session_denials (session_id, tool) VALUES (?, ?)`, sessionID, tool); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LoadDenials returns every conversation's denied tools, in the order they were first recorded.
func (s *Store) LoadDenials(ctx context.Context) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT session_id, tool FROM session_denials ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var id, tool string
		if err := rows.Scan(&id, &tool); err != nil {
			return nil, err
		}
		out[id] = append(out[id], tool)
	}
	return out, rows.Err()
}
