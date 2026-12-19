package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// What team members say to each other is kept in team_messages: a message waits in the recipient's inbox until the
// recipient reads it (at the start of its next task or when it calls check_inbox); a question and its answer are
// kept as a record of who asked whom. Rows belong to the project of the conversation the members work for.

const (
	MailMessage  = "message"
	MailQuestion = "question"
	MailAnswer   = "answer"

	mailUnread = "unread"
	mailRead   = "read"

	mailBodyRunes = 2000
)

// ErrInboxFull is why a message was refused: the recipient has not read the ones it already has.
var ErrInboxFull = errors.New("对方的收件箱已满（还有没读的留言）")

// TeamMessage is one line between two members.
type TeamMessage struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	FromID    string `json:"from_id"`
	FromName  string `json:"from_name"`
	ToID      string `json:"to_id"`
	ToName    string `json:"to_name"`
	Kind      string `json:"kind"`
	Body      string `json:"body"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
}

const memberMailSchema = `
	CREATE TABLE IF NOT EXISTS team_messages (
		id TEXT PRIMARY KEY,
		project_id TEXT NOT NULL DEFAULT '',
		from_id TEXT NOT NULL,
		from_name TEXT NOT NULL DEFAULT '',
		to_id TEXT NOT NULL,
		to_name TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL,
		body TEXT NOT NULL,
		status TEXT NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_team_messages_inbox ON team_messages(project_id, to_id, status, created_at);
`

func (s *TeamStore) initMemberMail() error {
	_, err := s.db.Exec(memberMailSchema)
	return err
}

// PostMessage files a line from one member to another. A message (not a question or an answer) is refused when
// the recipient already holds maxUnread unread ones.
func (s *TeamStore) PostMessage(ctx context.Context, m TeamMessage, maxUnread int) (TeamMessage, error) {
	m.Body = strings.TrimSpace(clipRunes(strings.TrimSpace(m.Body), mailBodyRunes))
	if m.Body == "" {
		return TeamMessage{}, errors.New("内容不能为空")
	}
	m.ID = "msg_" + uuid.New().String()[:12]
	m.CreatedAt = time.Now().Unix()
	m.Status = mailRead
	if m.Kind == MailMessage {
		m.Status = mailUnread
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return TeamMessage{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if m.Kind == MailMessage && maxUnread > 0 {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM team_messages WHERE project_id=? AND to_id=? AND status=? AND kind=?`,
			m.ProjectID, m.ToID, mailUnread, MailMessage).Scan(&n); err != nil {
			return TeamMessage{}, err
		}
		if n >= maxUnread {
			return TeamMessage{}, ErrInboxFull
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO team_messages(id, project_id, from_id, from_name, to_id, to_name, kind, body, status, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.ProjectID, m.FromID, m.FromName, m.ToID, m.ToName, m.Kind, m.Body, m.Status, m.CreatedAt); err != nil {
		return TeamMessage{}, err
	}
	return m, tx.Commit()
}

// TakeInbox returns the unread messages for a member, oldest first, and marks them read. Anything older than
// retention is dropped first: a message nobody read for that long is stale, and the member would act on news that
// no longer holds.
func (s *TeamStore) TakeInbox(ctx context.Context, project, memberID string, retention time.Duration) ([]TeamMessage, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	cutoff := time.Now().Add(-retention).Unix()
	if _, err := tx.ExecContext(ctx, `DELETE FROM team_messages WHERE created_at < ?`, cutoff); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT id, project_id, from_id, from_name, to_id, to_name, kind, body, status, created_at
		FROM team_messages WHERE project_id=? AND to_id=? AND status=? AND kind=? ORDER BY created_at, rowid`,
		project, memberID, mailUnread, MailMessage)
	if err != nil {
		return nil, err
	}
	var out []TeamMessage
	for rows.Next() {
		var m TeamMessage
		if err := rows.Scan(&m.ID, &m.ProjectID, &m.FromID, &m.FromName, &m.ToID, &m.ToName, &m.Kind, &m.Body, &m.Status, &m.CreatedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE team_messages SET status=? WHERE project_id=? AND to_id=? AND status=? AND kind=?`,
		mailRead, project, memberID, mailUnread, MailMessage); err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

// ListMessages returns a project's lines, newest first (the record of who said what to whom).
func (s *TeamStore) ListMessages(ctx context.Context, project string, limit int) ([]TeamMessage, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, project_id, from_id, from_name, to_id, to_name, kind, body, status, created_at
		FROM team_messages WHERE project_id=? ORDER BY created_at DESC, rowid DESC LIMIT ?`, project, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TeamMessage
	for rows.Next() {
		var m TeamMessage
		if err := rows.Scan(&m.ID, &m.ProjectID, &m.FromID, &m.FromName, &m.ToID, &m.ToName, &m.Kind, &m.Body, &m.Status, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// formatInbox is how a member reads its messages.
func formatInbox(msgs []TeamMessage) string {
	var b strings.Builder
	for i, m := range msgs {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "- 「%s」%s：%s", m.FromName, time.Unix(m.CreatedAt, 0).Format("15:04"), strings.ReplaceAll(m.Body, "\n", "\n  "))
	}
	return b.String()
}
