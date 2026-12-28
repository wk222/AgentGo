// Package teamledger is the team's shared notebook: structured, longitudinal,
// and — most importantly — partly written by tools rather than the model.
//
// It differs from the memory system in kind, not degree: memory is knowledge
// the agent accumulates; the ledger is coordination state the team shares
// across sessions and members. Three design commitments carried over from
// production:
//
//   - issues are a state machine, not notes: open → improved → closed/muted,
//     each keyed to a subject+aspect so the same real-world thing accumulates
//     history instead of being re-described every session
//   - entries are tool-committed facts (a channel send that really went out),
//     written by the tool that did the deed — never by the model's say-so,
//     because "I sent it" is exactly the kind of claim that drifts from truth
//   - what the ledger records are records, not facts: feedback saying "fixed"
//     is a clue; an issue closes when fresh evidence says so
package teamledger

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS issues(
	key TEXT PRIMARY KEY, subject TEXT, aspect TEXT, value TEXT,
	status TEXT NOT NULL DEFAULT 'open', first_at TEXT, last_at TEXT, due_at TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS entries(
	id INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT, kind TEXT, source TEXT, ref TEXT, summary TEXT);`

var (
	// Statuses form the honest lifecycle: open is being tracked, improved means
	// evidence moved the right way, closed means fresh evidence confirmed it,
	// muted means deliberately not tracked anymore.
	Statuses = map[string]bool{"open": true, "improved": true, "closed": true, "muted": true}
	keyClean = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)
)

type Ledger struct {
	mu  sync.Mutex
	dir string
	now func() time.Time
}

// Open roots the ledger at dir; each scope (project) gets its own database so
// projects never leak into each other.
func Open(dir string) (*Ledger, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Ledger{dir: dir, now: time.Now}, nil
}

func scopeFile(scope string) string {
	s := keyClean.ReplaceAllString(scope, "_")
	if s == "" {
		return "ledger.db"
	}
	return "ledger-" + s + ".db"
}

func (l *Ledger) db(scope string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", filepath.Join(l.dir, scopeFile(scope)))
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// Close is a no-op kept for API stability: handles are per-operation.
func (l *Ledger) Close() {}

func issueKey(subject, aspect string) string {
	return keyClean.ReplaceAllString(strings.ToLower(strings.TrimSpace(subject)), "_") + "|" +
		keyClean.ReplaceAllString(strings.ToLower(strings.TrimSpace(aspect)), "_")
}

// UpsertIssue records or updates one tracked issue. first_at is written only
// on first sight; last_at always moves. The value is the latest observed
// state in the reporter's own words — evidence, not verdict.
func (l *Ledger) UpsertIssue(ctx context.Context, scope, subject, aspect, value, status, dueAt string) (string, error) {
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(aspect) == "" {
		return "", fmt.Errorf("issue 需要 subject 和 aspect（追的是什么东西的哪个方面）")
	}
	if status == "" {
		status = "open"
	}
	if !Statuses[status] {
		return "", fmt.Errorf("status 只能是 open / improved / closed / muted")
	}
	db, err := l.db(scope)
	if err != nil {
		return "", err
	}
	defer db.Close()
	key := issueKey(subject, aspect)
	now := l.now().Format(time.RFC3339)
	_, err = db.ExecContext(ctx, `INSERT INTO issues(key,subject,aspect,value,status,first_at,last_at,due_at)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value,status=excluded.status,last_at=excluded.last_at,
		due_at=CASE WHEN excluded.due_at!='' THEN excluded.due_at ELSE issues.due_at END`,
		key, subject, aspect, value, status, now, now, dueAt)
	return key, err
}

// Issue is one tracked row.
type Issue struct {
	Key, Subject, Aspect, Value, Status, FirstAt, LastAt, DueAt string
}

// ListIssues returns open/improved issues first — the ones needing attention.
func (l *Ledger) ListIssues(ctx context.Context, scope string, includeClosed bool) ([]Issue, error) {
	db, err := l.db(scope)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	q := `SELECT key,subject,aspect,value,status,first_at,last_at,due_at FROM issues`
	if !includeClosed {
		q += ` WHERE status IN ('open','improved')`
	}
	q += ` ORDER BY CASE status WHEN 'open' THEN 0 WHEN 'improved' THEN 1 ELSE 2 END, last_at DESC`
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Issue
	for rows.Next() {
		var i Issue
		if err := rows.Scan(&i.Key, &i.Subject, &i.Aspect, &i.Value, &i.Status, &i.FirstAt, &i.LastAt, &i.DueAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// CommitEntry is the tool-side ledger: the tool that actually did something
// writes the fact. kind is producer-defined (channel_send, report…), ref is
// the external evidence (message id, receipt), summary human-readable.
func (l *Ledger) CommitEntry(ctx context.Context, scope, kind, source, ref, summary string) error {
	if strings.TrimSpace(kind) == "" {
		return fmt.Errorf("entry 需要 kind")
	}
	db, err := l.db(scope)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `INSERT INTO entries(at,kind,source,ref,summary) VALUES(?,?,?,?,?)`,
		l.now().Format(time.RFC3339), kind, source, ref, summary)
	return err
}

// Entry is one committed fact.
type Entry struct {
	ID       int64  `json:"id"`
	At       string `json:"at"`
	Kind     string `json:"kind"`
	Source   string `json:"source"`
	Ref      string `json:"ref"`
	Summary  string `json:"summary"`
}

// Entries returns recent committed facts, newest first.
func (l *Ledger) Entries(ctx context.Context, scope string, limit int) ([]Entry, error) {
	db, err := l.db(scope)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	if limit <= 0 {
		limit = 20
	}
	rows, err := db.QueryContext(ctx, `SELECT id,at,kind,source,ref,summary FROM entries ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.Source, &e.Ref, &e.Summary); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
