package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const taskTemplateSchema = `
	CREATE TABLE IF NOT EXISTS team_templates (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		goal TEXT NOT NULL DEFAULT '',
		tasks TEXT NOT NULL DEFAULT '[]',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX IF NOT EXISTS idx_team_templates_name ON team_templates(name);
`

// initTaskTemplates creates the template table; called with the rest of the team store setup.
func (s *TeamStore) initTaskTemplates() error {
	_, err := s.db.Exec(taskTemplateSchema)
	return err
}

// SaveTemplate inserts or replaces a template by name. The specs are validated as a graph before storing, so a
// template that can never instantiate never gets saved.
func (s *TeamStore) SaveTemplate(ctx context.Context, t TaskTemplate, maxTasks int) (TaskTemplate, error) {
	t.Name = strings.TrimSpace(t.Name)
	if !templateNamePattern.MatchString(t.Name) {
		return t, fmt.Errorf("模板名「%s」不合法：汉字、字母、数字、- 和 _，最长 40 个字符", t.Name)
	}
	if len(t.Tasks) == 0 {
		return t, fmt.Errorf("模板至少需要一个任务")
	}
	if err := validateTaskGraph(t.Tasks, maxTasks); err != nil {
		return t, fmt.Errorf("模板不合法：%v", err)
	}
	raw, err := json.Marshal(t.Tasks)
	if err != nil {
		return t, err
	}
	now := time.Now().Unix()
	if t.ID == "" {
		t.ID = uuid.NewString()
		t.CreatedAt = now
	}
	t.UpdatedAt = now
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO team_templates (id, name, description, goal, tasks, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET description=excluded.description, goal=excluded.goal,
			tasks=excluded.tasks, updated_at=excluded.updated_at`,
		t.ID, t.Name, t.Description, t.Goal, string(raw), t.CreatedAt, t.UpdatedAt)
	return t, err
}

// GetTemplate reads one template by name.
func (s *TeamStore) GetTemplate(ctx context.Context, name string) (TaskTemplate, bool, error) {
	var t TaskTemplate
	var raw string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, description, goal, tasks, created_at, updated_at FROM team_templates WHERE name=?`, name).
		Scan(&t.ID, &t.Name, &t.Description, &t.Goal, &raw, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, false, nil
	}
	if err != nil {
		return t, false, err
	}
	if err := json.Unmarshal([]byte(raw), &t.Tasks); err != nil {
		return t, false, fmt.Errorf("模板「%s」存的内容坏了：%v", name, err)
	}
	return t, true, nil
}

// ListTemplates returns every template, newest change first, with the variable names each one needs filled.
func (s *TeamStore) ListTemplates(ctx context.Context) ([]TaskTemplate, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, description, goal, tasks, created_at, updated_at FROM team_templates ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TaskTemplate{}
	for rows.Next() {
		var t TaskTemplate
		var raw string
		if err := rows.Scan(&t.ID, &t.Name, &t.Description, &t.Goal, &raw, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &t.Tasks); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteTemplate removes one by name; missing is not an error.
func (s *TeamStore) DeleteTemplate(ctx context.Context, name string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM team_templates WHERE name=?`, name)
	return err
}
