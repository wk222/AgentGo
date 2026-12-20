package taskhub

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Event types for Wails/SSE-style subscription (task:event).
const (
	EventChunk  = "chunk"
	EventDone   = "done"
	EventError  = "error"
	EventStatus = "status"
	EventAsk    = "ask"
)

// Task status.
const (
	StatusQueued    = "queued"
	StatusRunning   = "running"
	StatusCompleted = "completed"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
)

// Task is a background job independent of the chat UI thread.
type Task struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // chat, workflow, cron
	SessionID string `json:"session_id,omitempty"`
	Input     string `json:"input,omitempty"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
	Result    string `json:"result,omitempty"`
	Error     string `json:"error,omitempty"`
	// ProjectID/ProjectRoot name the project the task runs in; "" when it has
	// none (see SetProjectResolver / SetDefaultProject).
	ProjectID   string `json:"project_id,omitempty"`
	ProjectRoot string `json:"project_root,omitempty"`
	// DenyTools names tools the run must go without (StartRestricted). It is for the process that started the task:
	// it is neither stored nor shown.
	DenyTools []string `json:"-"`
}

// Event is an append-only log entry for reconnect (after_seq).
type Event struct {
	Seq       int64  `json:"seq"`
	TaskID    string `json:"task_id"`
	Type      string `json:"type"`
	Payload   string `json:"payload"`
	CreatedAt int64  `json:"created_at"`
}

// Hub manages background tasks and event streams.
type Hub struct {
	db       *sql.DB
	mu       sync.RWMutex
	emitters []func(taskID string, ev Event)
	runFn    func(ctx context.Context, t Task, emit func(Event)) error

	// live holds the tasks this process is running right now. The table cannot say
	// that: a row left at "running" by a process that died looks exactly the same.
	liveMu sync.Mutex
	live   map[string]*liveTask

	// projects is how a new task learns which project it belongs to.
	projects projectState
}

type liveTask struct {
	task   Task
	cancel context.CancelFunc
}

func New(db *sql.DB) (*Hub, error) {
	h := &Hub{db: db}
	if err := h.migrate(); err != nil {
		return nil, err
	}
	return h, nil
}

func (h *Hub) SetEmitter(fn func(taskID string, ev Event)) {
	h.emitters = []func(taskID string, ev Event){fn}
}

func (h *Hub) AddEmitter(fn func(taskID string, ev Event)) {
	if fn == nil {
		return
	}
	h.emitters = append(h.emitters, fn)
}
func (h *Hub) SetRunner(fn func(ctx context.Context, t Task, emit func(Event)) error) {
	h.runFn = fn
}

func (h *Hub) migrate() error {
	_, err := h.db.Exec(`
CREATE TABLE IF NOT EXISTS tasks (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  session_id TEXT,
  input TEXT,
  status TEXT NOT NULL,
  result TEXT,
  error TEXT,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS task_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id TEXT NOT NULL,
  seq INTEGER NOT NULL,
  type TEXT NOT NULL,
  payload TEXT,
  created_at INTEGER NOT NULL,
  UNIQUE(task_id, seq)
);
CREATE INDEX IF NOT EXISTS idx_task_events_task ON task_events(task_id, seq);
`)
	if err != nil {
		return err
	}
	_, err = h.db.Exec(taskProjectsSchema)
	return err
}

func (h *Hub) appendEvent(taskID, typ, payload string) Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	var seq int64
	_ = h.db.QueryRow(`SELECT COALESCE(MAX(seq),0)+1 FROM task_events WHERE task_id=?`, taskID).Scan(&seq)
	now := time.Now().Unix()
	_, _ = h.db.Exec(`INSERT INTO task_events (task_id, seq, type, payload, created_at) VALUES (?,?,?,?,?)`,
		taskID, seq, typ, payload, now)
	ev := Event{Seq: seq, TaskID: taskID, Type: typ, Payload: payload, CreatedAt: now}
	for _, fn := range h.emitters {
		if fn != nil {
			fn(taskID, ev)
		}
	}
	return ev
}

// Start enqueues and runs a task in the background. The task is filed under the
// project its session belongs to, or the hub's default project when the session
// has none (see SetProjectResolver / SetDefaultProject).
func (h *Hub) Start(kind, sessionID, input string) (Task, error) {
	return h.start(kind, sessionID, input, "", "", nil)
}

// StartRestricted is Start for a task whose run must not be given the named tools (a conversation started on
// behalf of an extension, reading text nobody vetted).
func (h *Hub) StartRestricted(kind, sessionID, input string, denyTools []string) (Task, error) {
	return h.start(kind, sessionID, input, "", "", denyTools)
}

// StartInProject is Start with the project named by the caller, for a task that
// does not run in a session.
func (h *Hub) StartInProject(kind, sessionID, input, projectID, projectRoot string) (Task, error) {
	return h.start(kind, sessionID, input, projectID, projectRoot, nil)
}

func (h *Hub) start(kind, sessionID, input, projectID, projectRoot string, denyTools []string) (Task, error) {
	projectID, projectRoot = strings.TrimSpace(projectID), strings.TrimSpace(projectRoot)
	if projectID == "" || projectRoot == "" {
		projectID, projectRoot = h.projectFor(sessionID)
	}
	id := uuid.NewString()
	now := time.Now().Unix()
	t := Task{
		ID: id, Kind: kind, SessionID: sessionID, Input: input, Status: StatusQueued,
		CreatedAt: now, UpdatedAt: now, ProjectID: projectID, ProjectRoot: projectRoot, DenyTools: denyTools,
	}
	_, err := h.db.Exec(`INSERT INTO tasks (id, kind, session_id, input, status, created_at, updated_at) VALUES (?,?,?,?,?,?,?)`,
		t.ID, t.Kind, t.SessionID, t.Input, t.Status, t.CreatedAt, t.UpdatedAt)
	if err != nil {
		return Task{}, err
	}
	if err := h.setTaskProject(t.ID, t.ProjectID, t.ProjectRoot); err != nil {
		return Task{}, err
	}
	h.appendEvent(id, EventStatus, `{"status":"queued"}`)
	ctx, cancel := context.WithCancel(context.Background())
	h.track(t, cancel)
	go h.runTask(ctx, t)
	return t, nil
}

func (h *Hub) runTask(ctx context.Context, t Task) {
	defer h.untrack(t.ID)
	if h.runFn == nil {
		h.fail(t.ID, "no task runner configured")
		return
	}
	h.setStatus(t.ID, StatusRunning)
	h.markLive(t.ID, StatusRunning)
	h.appendEvent(t.ID, EventStatus, `{"status":"running"}`)
	emit := func(ev Event) {
		if ev.Type == EventError && ctx.Err() != nil {
			return // stopping a task is not a failure; "cancelled" says it
		}
		if ev.TaskID == "" {
			ev.TaskID = t.ID
		}
		h.appendEvent(t.ID, ev.Type, ev.Payload)
	}
	err := h.runFn(ctx, t, emit)
	switch {
	case err != nil && ctx.Err() != nil:
		// The only thing that ends this context is Cancel. A task that finished
		// anyway, just as the user pressed it, keeps its result.
		h.cancelled(t.ID)
	case err != nil:
		h.fail(t.ID, err.Error())
	default:
		h.complete(t.ID, "")
	}
}

func (h *Hub) track(t Task, cancel context.CancelFunc) {
	h.liveMu.Lock()
	defer h.liveMu.Unlock()
	if h.live == nil {
		h.live = make(map[string]*liveTask)
	}
	h.live[t.ID] = &liveTask{task: t, cancel: cancel}
}

func (h *Hub) untrack(id string) {
	h.liveMu.Lock()
	lt := h.live[id]
	delete(h.live, id)
	h.liveMu.Unlock()
	if lt != nil {
		lt.cancel() // release the context's resources once the task is over
	}
}

func (h *Hub) markLive(id, status string) {
	h.liveMu.Lock()
	defer h.liveMu.Unlock()
	if lt := h.live[id]; lt != nil {
		lt.task.Status = status
		lt.task.UpdatedAt = time.Now().Unix()
	}
}

// Active returns the tasks this process is running (or about to), oldest first.
// Tasks other processes started, and rows a dead process left at "running", are
// not in it: nothing here could stop them, and they are not running here.
func (h *Hub) Active() []Task {
	h.liveMu.Lock()
	out := make([]Task, 0, len(h.live))
	for _, lt := range h.live {
		out = append(out, lt.task)
	}
	h.liveMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt != out[j].CreatedAt {
			return out[i].CreatedAt < out[j].CreatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Cancel asks a task this process is running to stop. It returns false when the
// task is not running here (already finished, or somebody else's). The task ends
// as "cancelled" once its runner returns.
func (h *Hub) Cancel(id string) bool {
	h.liveMu.Lock()
	lt := h.live[id]
	h.liveMu.Unlock()
	if lt == nil {
		return false
	}
	lt.cancel()
	return true
}

// CancelBySession asks every task filed under a conversation to stop and
// returns how many were running here. Deleting a conversation uses it: a
// background task would otherwise keep working for a session that is gone.
func (h *Hub) CancelBySession(sessionID string) int {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return 0
	}
	h.liveMu.Lock()
	var targets []*liveTask
	for _, lt := range h.live {
		if lt.task.SessionID == sessionID {
			targets = append(targets, lt)
		}
	}
	h.liveMu.Unlock()
	for _, lt := range targets {
		lt.cancel()
	}
	return len(targets)
}

func (h *Hub) cancelled(id string) {
	now := time.Now().Unix()
	_, _ = h.db.Exec(`UPDATE tasks SET status=?, updated_at=? WHERE id=?`, StatusCancelled, now, id)
	h.appendEvent(id, EventStatus, `{"status":"cancelled"}`)
}

func (h *Hub) setStatus(id, status string) {
	now := time.Now().Unix()
	_, _ = h.db.Exec(`UPDATE tasks SET status=?, updated_at=? WHERE id=?`, status, now, id)
}

func (h *Hub) complete(id, result string) {
	now := time.Now().Unix()
	_, _ = h.db.Exec(`UPDATE tasks SET status=?, result=?, updated_at=? WHERE id=?`, StatusCompleted, result, now, id)
	h.appendEvent(id, EventDone, fmt.Sprintf(`{"result":%q}`, result))
}

func (h *Hub) fail(id, errMsg string) {
	now := time.Now().Unix()
	_, _ = h.db.Exec(`UPDATE tasks SET status=?, error=?, updated_at=? WHERE id=?`, StatusFailed, errMsg, now, id)
	b, _ := json.Marshal(map[string]string{"error": errMsg})
	h.appendEvent(id, EventError, string(b))
}

// taskColumns is what List and Get read, in Scan order. A task is inserted without
// a result or an error, and a finished one has only one of the two, so those
// columns are NULL for every row sooner or later; database/sql cannot scan a NULL
// into a string, and without the COALESCE the whole list failed on the first task.
const taskColumns = `id, kind, COALESCE(session_id,''), COALESCE(input,''), status, COALESCE(result,''), COALESCE(error,''), created_at, updated_at`

// List returns recent tasks.
func (h *Hub) List(limit int) ([]Task, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := h.db.Query(`SELECT `+taskColumnsWithProject+
		` FROM tasks LEFT JOIN task_projects p ON p.task_id = tasks.id ORDER BY tasks.updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.Kind, &t.SessionID, &t.Input, &t.Status, &t.Result, &t.Error, &t.CreatedAt, &t.UpdatedAt,
			&t.ProjectID, &t.ProjectRoot); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// EventsSince returns events with seq > afterSeq (reconnect without loss).
func (h *Hub) EventsSince(taskID string, afterSeq int64) ([]Event, error) {
	rows, err := h.db.Query(`SELECT seq, task_id, type, payload, created_at FROM task_events WHERE task_id=? AND seq>? ORDER BY seq ASC`, taskID, afterSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.Seq, &e.TaskID, &e.Type, &e.Payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (h *Hub) Get(taskID string) (Task, error) {
	var t Task
	err := h.db.QueryRow(`SELECT `+taskColumnsWithProject+
		` FROM tasks LEFT JOIN task_projects p ON p.task_id = tasks.id WHERE tasks.id=?`, taskID).
		Scan(&t.ID, &t.Kind, &t.SessionID, &t.Input, &t.Status, &t.Result, &t.Error, &t.CreatedAt, &t.UpdatedAt,
			&t.ProjectID, &t.ProjectRoot)
	return t, err
}
