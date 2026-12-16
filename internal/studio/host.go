package studio

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agentgo/internal/checkpoint"
	"agentgo/internal/config"
	"agentgo/internal/workflow"

	_ "modernc.org/sqlite"
)

// Host runs the slice workflow outside the agentgo apps: it owns the SQLite file, the checkpoint store and a small
// per-run state file. It is the harness for proving pause/restart/resume with real processes; the same nodes run
// unchanged inside agentgo-web once registered there.
type Host struct {
	d       Deps
	db      *sql.DB
	cp      *checkpoint.SQLiteStore
	wf      *workflow.Store
	dispose func()
}

// RunState is what a person (or a UI) needs to know about a run, written after every step so it survives a restart.
type RunState struct {
	RunID       string `json:"run_id"`
	Status      string `json:"status"` // running | paused | completed | failed
	Ticket      string `json:"ticket"`
	InterruptID string `json:"interrupt_id,omitempty"`
	Review      string `json:"review,omitempty"` // text shown to the human at the pause
	Output      string `json:"output,omitempty"`
	Error       string `json:"error,omitempty"`
	UpdatedAt   string `json:"updated_at"`
}

func (c Config) runStatePath(runID string) string {
	return filepath.Join(c.Root, "runs", runID+".json")
}

// OpenHost opens <root>/workflow.db (creating it) and registers the studio nodes.
func OpenHost(d Deps) (*Host, error) {
	if err := os.MkdirAll(d.Cfg.Root, 0o755); err != nil {
		return nil, err
	}
	// ask_user needs the checkpoint store; the engine only offers it when this is on.
	config.WorkflowCheckpoint.Set(true)
	db, err := sql.Open("sqlite", filepath.Join(d.Cfg.Root, "workflow.db"))
	if err != nil {
		return nil, err
	}
	h := &Host{d: d, db: db}
	if h.wf, err = workflow.NewStore(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if h.cp, err = checkpoint.OpenSQLiteStore(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err = h.wf.Save(SliceWorkflow()); err != nil {
		_ = db.Close()
		return nil, err
	}
	dispose, err := Register(d)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	h.dispose = dispose
	return h, nil
}

func (h *Host) Close() {
	if h.dispose != nil {
		h.dispose()
	}
	_ = h.db.Close()
}

func (h *Host) rc(runID, input string) workflow.RunContext {
	return workflow.RunContext{
		Vars: workflow.NewVarBag(), RunID: runID, Input: input, CheckPointStore: h.cp,
		CheckPointID: workflow.CheckpointID(SliceWorkflowID, runID),
	}
}

func (h *Host) save(s *RunState) {
	s.UpdatedAt = time.Now().Format(time.RFC3339)
	_ = writeJSONAtomic(h.d.Cfg.runStatePath(s.RunID), s)
}

// LoadRun reads the saved state of a run.
func (h *Host) LoadRun(runID string) (RunState, error) {
	var s RunState
	if err := readJSON(h.d.Cfg.runStatePath(runID), &s); err != nil {
		return s, fmt.Errorf("run %s: %w", runID, err)
	}
	return s, nil
}

// settle turns an engine result into a saved RunState.
func (h *Host) settle(s RunState, out string, err error) RunState {
	if err == nil {
		s.Status, s.Output, s.Error, s.InterruptID, s.Review = "completed", out, "", "", ""
	} else if ie, ok := workflow.AsInterrupt(err); ok {
		s.Status, s.InterruptID, s.Error = "paused", ie.InterruptID, ""
		s.Review = workflow.MetaFromInterrupt(ie).Prompt
	} else {
		s.Status, s.Error = "failed", err.Error()
	}
	h.save(&s)
	return s
}

// Prepare records a run as queued without starting it, so a UI can show it at once while a worker picks it up.
// A run id may be used once.
func (h *Host) Prepare(runID, ticket string) (RunState, error) {
	if runID == "" || strings.ContainsAny(runID, `\/:*?"<>|`) {
		return RunState{}, fmt.Errorf("run id %q is empty or has characters not allowed in a file name", runID)
	}
	if _, err := ParseTicket(ticket); err != nil {
		return RunState{}, err
	}
	if _, err := h.LoadRun(runID); err == nil {
		return RunState{}, fmt.Errorf("run %s already exists; use resume or pick another id", runID)
	}
	s := RunState{RunID: runID, Status: "queued", Ticket: ticket}
	h.save(&s)
	return s, nil
}

// Execute runs a prepared run (or retries an interrupted or failed one) until it finishes or pauses for a human.
// Retrying is safe for money: the clip's job is keyed by content and saved before polling, so a second
// pass reuses it instead of submitting again.
func (h *Host) Execute(ctx context.Context, runID string) (RunState, error) {
	s, err := h.LoadRun(runID)
	if err != nil {
		return s, err
	}
	switch s.Status {
	case "queued", "interrupted", "failed", "running":
	default:
		return s, fmt.Errorf("run %s is %s and cannot be started", runID, s.Status)
	}
	def, err := h.wf.Get(SliceWorkflowID)
	if err != nil {
		return s, err
	}
	s.Status, s.Error = "running", ""
	h.save(&s)
	out, err := workflow.Execute(ctx, def, h.rc(runID, s.Ticket))
	return h.settle(s, out, err), nil
}

// Run prepares and executes one ticket in the calling goroutine.
func (h *Host) Run(ctx context.Context, runID, ticket string) (RunState, error) {
	if _, err := h.Prepare(runID, ticket); err != nil {
		return RunState{}, err
	}
	return h.Execute(ctx, runID)
}

// ListRuns returns every saved run, newest first.
func (h *Host) ListRuns() []RunState {
	entries, _ := os.ReadDir(filepath.Join(h.d.Cfg.Root, "runs"))
	var out []RunState
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if s, err := h.LoadRun(strings.TrimSuffix(e.Name(), ".json")); err == nil {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

// MarkStale turns runs left "running" or "queued" by a previous process into "interrupted": nobody is working
// on them now, and a UI that kept saying "running" would wait for ever. Call once at start-up.
func (h *Host) MarkStale() int {
	n := 0
	for _, s := range h.ListRuns() {
		if s.Status == "running" || s.Status == "queued" {
			s.Status = "interrupted"
			s.Error = "服务重启时这一步被中断；点重试继续（已提交的视频任务不会重复提交）"
			h.save(&s)
			n++
		}
	}
	return n
}

// Resume answers a paused run ("approve" or "reject:reason").
func (h *Host) Resume(ctx context.Context, runID, answer string) (RunState, error) {
	s, err := h.LoadRun(runID)
	if err != nil {
		return s, err
	}
	if s.Status != "paused" || s.InterruptID == "" {
		return s, fmt.Errorf("run %s is %s, not waiting for an answer", runID, s.Status)
	}
	def, err := h.wf.Get(SliceWorkflowID)
	if err != nil {
		return s, err
	}
	out, err := workflow.ResumeExecute(ctx, def, h.rc(runID, s.Ticket), s.InterruptID, answer)
	return h.settle(s, out, err), nil
}
