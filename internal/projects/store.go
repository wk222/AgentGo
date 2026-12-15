// Package projects keeps the folders a person works in as first-class projects.
//
// A project is identified by its normalized root, not by a name the person
// typed: two spellings of the same folder (short Windows name, another letter
// case, a symlink) are one project. The name is only what the UI shows.
//
// Nothing here touches the workspace itself. The bridge still owns the single
// active workspace root; a project is the durable record of "this folder is one
// of mine", which sessions and background tasks are then bound to.
package projects

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"agentgo/internal/workspace"
)

// ErrNotFound is returned by Get, Rename and Delete when no project has that id.
var ErrNotFound = errors.New("project not found")

// Project is one folder the person works in.
//
// LastOpenedAt is in unix seconds, like every other timestamp in the database.
// It is not what the list is ordered by: two opens inside the same second are
// common (switching projects is the main thing a person does with this list),
// so OpenSeq, a counter that only ever grows, decides what "most recent" means.
type Project struct {
	ID           string `json:"id"`
	Root         string `json:"root"`
	Name         string `json:"name"`
	CreatedAt    int64  `json:"created_at"`
	LastOpenedAt int64  `json:"last_opened_at"`
	OpenSeq      int64  `json:"open_seq"`
}

// Store persists projects in the shared SQLite database.
type Store struct{ db *sql.DB }

// Open creates the table when it is missing and returns a store. Existing
// databases need no migration: the table is additive.
func Open(db *sql.DB) (*Store, error) {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS projects (
			id             TEXT PRIMARY KEY,
			root           TEXT NOT NULL,
			name           TEXT NOT NULL,
			created_at     INTEGER NOT NULL,
			last_opened_at INTEGER NOT NULL,
			open_seq       INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_projects_root ON projects(root);
	`)
	if err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

const cols = `id, root, name, created_at, last_opened_at, open_seq`

type scanner interface{ Scan(dest ...any) error }

func scan(r scanner) (Project, error) {
	var p Project
	err := r.Scan(&p.ID, &p.Root, &p.Name, &p.CreatedAt, &p.LastOpenedAt, &p.OpenSeq)
	return p, err
}

// List returns every project, the most recently opened first.
func (s *Store) List(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM projects ORDER BY open_seq DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		p, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Get returns one project by id.
func (s *Store) Get(ctx context.Context, id string) (Project, error) {
	p, err := scan(s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM projects WHERE id = ?`, strings.TrimSpace(id)))
	if errors.Is(err, sql.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	return p, err
}

// FindByRoot returns the project for a folder, however it is spelled. The
// folder need not exist any more: a project outlives the directory it named.
func (s *Store) FindByRoot(ctx context.Context, root string) (Project, bool, error) {
	list, err := s.List(ctx)
	if err != nil {
		return Project{}, false, err
	}
	for _, p := range list {
		if workspace.SamePath(p.Root, root) {
			return p, true, nil
		}
	}
	return Project{}, false, nil
}

// EnsureForRoot returns the project for a folder, creating it the first time
// and marking it opened every time. name is only used when the project is new;
// an existing project keeps the name it was given.
//
// The root must be a real directory (workspace.NormalizeRoot checks that), so a
// typo cannot become a project. Two processes racing on the same new folder can
// still both insert; the loser leaves a duplicate that FindByRoot resolves to
// the first row, which is harmless because nothing is keyed by project id
// except the bindings written after this returns.
func (s *Store) EnsureForRoot(ctx context.Context, root, name string) (Project, error) {
	abs, err := workspace.NormalizeRoot(root)
	if err != nil {
		return Project{}, err
	}
	existing, ok, err := s.FindByRoot(ctx, abs)
	if err != nil {
		return Project{}, err
	}
	now := time.Now().Unix()
	if ok {
		if err := s.Touch(ctx, existing.ID); err != nil {
			return Project{}, err
		}
		existing.LastOpenedAt = now
		return existing, nil
	}
	seq, err := s.nextSeq(ctx)
	if err != nil {
		return Project{}, err
	}
	p := Project{
		ID:           "proj_" + uuid.New().String()[:12],
		Root:         abs,
		Name:         strings.TrimSpace(name),
		CreatedAt:    now,
		LastOpenedAt: now,
		OpenSeq:      seq,
	}
	if p.Name == "" {
		p.Name = filepath.Base(abs)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO projects (id, root, name, created_at, last_opened_at, open_seq) VALUES (?, ?, ?, ?, ?, ?)
	`, p.ID, p.Root, p.Name, p.CreatedAt, p.LastOpenedAt, p.OpenSeq)
	if err != nil {
		return Project{}, err
	}
	return p, nil
}

// nextSeq is the next "opened" number. Two processes sharing the database can
// pick the same number; the list then falls back to the id, which costs a
// stable order and nothing else.
func (s *Store) nextSeq(ctx context.Context) (int64, error) {
	var seq int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(open_seq), 0) + 1 FROM projects`).Scan(&seq)
	return seq, err
}

// Touch marks a project as opened now.
func (s *Store) Touch(ctx context.Context, id string) error {
	seq, err := s.nextSeq(ctx)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET last_opened_at = ?, open_seq = ? WHERE id = ?`,
		time.Now().Unix(), seq, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	return affected(res)
}

// Rename changes what a project is called. The root, and so the project's
// identity, does not change.
func (s *Store) Rename(ctx context.Context, id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("project name is empty")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET name = ? WHERE id = ?`, name, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	return affected(res)
}

// Delete removes a project. Sessions and tasks keep the root snapshot they were
// bound with, so their history stays readable.
func (s *Store) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return err
	}
	return affected(res)
}

func affected(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
