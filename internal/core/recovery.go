package core

import (
	"context"
	"encoding/json"
	"log"
	"os"

	"agentgo/internal/checkpoint"
	"agentgo/internal/engine"
	"agentgo/internal/governance"
	"agentgo/internal/sessions"
)

// ApprovalQueue is the part of the approval queue recovery needs.
// *governance.ApprovalQueue implements it.
type ApprovalQueue interface {
	ApprovalResolver
	GetRequest(ctx context.Context, id string) (*governance.ApprovalRequest, error)
}

// CheckpointReader looks a checkpoint up by id. *checkpoint.SQLiteStore
// implements it.
type CheckpointReader interface {
	Get(ctx context.Context, checkPointID string) ([]byte, bool, error)
}

// Recovery decides what becomes of pending runs whose owner is gone or whose
// approval can no longer be given. Approvals and Checkpoints may be nil (then
// the corresponding checks are skipped); Sessions and Pending are required.
type Recovery struct {
	Sessions     *sessions.Store
	Pending      *PendingStore
	Approvals    ApprovalQueue
	Checkpoints  CheckpointReader
	ProcessAlive func(pid int) bool // nil: every other pid is treated as dead
}

func (r *Recovery) alive(pid int) bool {
	return r.ProcessAlive != nil && r.ProcessAlive(pid)
}

// Runs that stop for a decision are kept in pending_runs (see pending.go), and
// the agent's checkpoint is durable, so a restart does not have to lose them.
// This file decides what becomes of such a run when its owner is gone or its
// approval can no longer be given.
//
// The rule that shapes everything here: recovery never executes a tool. A run
// that cannot be resumed from the user's own decision is closed with an explicit
// reason; it is not retried. That is what keeps "at most one execution per tool
// call" true across crashes.

const (
	ReasonExpired     = "审批已过期；工具没有被执行"
	ReasonMissing     = "找不到该审批请求；工具没有被执行"
	ReasonInterrupted = "审批已批准，但进程在恢复运行前停止；工具没有被重新执行，请重新发起任务"
	ReasonLost        = "进程在等待审批时停止，且待恢复的运行已丢失；工具没有被执行"
)

// resumabilityProblem says why a pending run could never be resumed, or "" when
// it looks resumable. It only looks at what resuming needs: the interrupt id and
// the agent's checkpoint.
func (r *Recovery) resumabilityProblem(ctx context.Context, pr PendingRun) string {
	if pr.ResumeKind == "workflow" {
		return "" // resumed through the workflow engine, which validates its own checkpoint
	}
	if !NeedsCheckpointFor(pr.ResumeKind) {
		// This kind starts a fresh run, so there is no checkpoint to look for. Armor-break
		// is one (see core.Resumer); asking by kind rather than by the pseudo tool name
		// means recovery does not have to know which questions those are.
		return ""
	}
	if pr.InterruptID == "" {
		return "该审批没有对应的检查点标识，无法恢复；工具没有被执行"
	}
	if r.Checkpoints == nil {
		return ""
	}
	_, ok, err := r.Checkpoints.Get(ctx, checkpoint.CheckpointIDForSession(pr.SessionID))
	if err != nil {
		return "" // cannot tell; leave it to the resume to fail loudly
	}
	if !ok {
		return "检查点已不存在，无法恢复；工具没有被执行"
	}
	return ""
}

// judgePending decides the fate of a pending run whose owner is gone. keep is
// true when the run can still be resumed by a decision; otherwise res/extra
// describe how its log run is closed.
//
// An ask_user question is not in the approval queue by design, so a missing
// request is normal for it.
func (r *Recovery) judgePending(ctx context.Context, pr PendingRun) (keep bool, res engine.RunResult, extra map[string]any) {
	failed := func(reason string) (bool, engine.RunResult, map[string]any) {
		return false, engine.RunResult{Error: reason}, map[string]any{"resolution": "recovered"}
	}
	status := "pending"
	if q := r.Approvals; q != nil && pr.ToolName != "ask_user" {
		req, err := q.GetRequest(ctx, pr.ApprovalID)
		if err != nil {
			return true, engine.RunResult{}, nil // cannot tell: do not destroy anything
		}
		if req == nil {
			status = "missing"
		} else {
			status = req.Status
		}
	}
	switch status {
	case "pending":
		if reason := r.resumabilityProblem(ctx, pr); reason != "" {
			// It can never be resumed, so do not leave an approval card open for it.
			if q := r.Approvals; q != nil && pr.ToolName != "ask_user" {
				_ = q.Resolve(ctx, pr.ApprovalID, false, "recovery: "+reason, "system", nil)
			}
			return failed(reason)
		}
		return true, engine.RunResult{}, nil
	case "rejected":
		return false, engine.RunResult{}, map[string]any{"resolution": "rejected"}
	case "expired":
		return failed(ReasonExpired)
	case "approved":
		// The decision was recorded but the process stopped before the run
		// resumed. Whether the tool ran is unknown, so it is not run again.
		return failed(ReasonInterrupted)
	default:
		return failed(ReasonMissing)
	}
}

// closeAwaitingRun commits the session's log run, but only if the log shows it
// paused for approval: anything else is not ours to close.
func (r *Recovery) closeAwaitingRun(ctx context.Context, sessionID string, res engine.RunResult, extra map[string]any) {
	st := r.Sessions
	if st == nil || sessionID == "" {
		return
	}
	state, err := st.LastRunState(ctx, sessionID)
	if err != nil || state.Status != sessions.RunAwaitingApproval {
		return
	}
	CommitRun(r.Sessions, sessionID, state.RunID, res, extra)
}

// Recover runs once at startup. It adopts runs that a dead process left
// waiting (so they can still be approved), closes the ones that cannot be
// resumed, and closes paused runs that no pending run refers to any more.
// Rows owned by a live process are never touched: desktop, TUI and headless
// processes share one database.
func (r *Recovery) Recover(ctx context.Context) (adopted, closed int) {
	st := r.Sessions
	if st == nil || r.Pending == nil {
		return 0, 0
	}
	rows, err := st.ListPendingRuns(ctx)
	if err != nil {
		log.Printf("[recover] list pending runs: %v", err)
		return 0, 0
	}
	self := os.Getpid()
	for _, row := range rows {
		if row.OwnerPID == self || r.alive(row.OwnerPID) {
			continue
		}
		var pr PendingRun
		if err := json.Unmarshal([]byte(row.PayloadJSON), &pr); err != nil || pr.ApprovalID == "" {
			// Without its description the run cannot be resumed.
			log.Printf("[recover] pending run %s is unreadable (%v); dropping it", row.ApprovalID, err)
			_ = st.DeletePendingRun(ctx, row.ApprovalID)
			r.closeAwaitingRun(ctx, row.SessionID, engine.RunResult{Error: ReasonMissing}, map[string]any{"resolution": "recovered"})
			closed++
			continue
		}
		keep, res, extra := r.judgePending(ctx, pr)
		if keep {
			r.Pending.Set(pr) // re-saves it under this process
			adopted++
			continue
		}
		_ = st.DeletePendingRun(ctx, row.ApprovalID)
		r.closeAwaitingRun(ctx, pr.SessionID, res, extra)
		closed++
	}

	// Paused runs with nothing left to resume them: the process stopped between
	// taking the pending run and finishing, or the row was lost.
	left, err := st.ListPendingRuns(ctx)
	if err != nil {
		return adopted, closed
	}
	held := make(map[string]bool, len(left))
	for _, p := range left {
		held[p.SessionID] = true
	}
	awaiting, err := st.ListAwaitingRuns(ctx)
	if err != nil {
		log.Printf("[recover] list awaiting runs: %v", err)
		return adopted, closed
	}
	for _, a := range awaiting {
		if held[a.SessionID] {
			continue
		}
		CommitRun(r.Sessions, a.SessionID, a.RunID, engine.RunResult{Error: ReasonLost}, map[string]any{"resolution": "recovered"})
		closed++
	}
	if adopted+closed > 0 {
		log.Printf("[recover] pending runs: adopted=%d closed=%d", adopted, closed)
	}
	return adopted, closed
}

// SweepExpired lets go of runs this process holds whose approval has
// expired: they can never be decided any more, and a held run blocks workspace
// switching. It only acts on expiry; a decision that is being applied right now
// shows up as approved/rejected and is left to resolveApproval.
func (r *Recovery) SweepExpired(ctx context.Context) {
	q := r.Approvals
	if q == nil || r.Pending == nil {
		return
	}
	for _, pr := range r.Pending.Snapshot() {
		if pr.ToolName == "ask_user" {
			continue
		}
		req, err := q.GetRequest(ctx, pr.ApprovalID)
		if err != nil || req == nil || req.Status != "expired" {
			continue
		}
		// Claim it like a decision would, so a racing decision and this sweep
		// cannot both act on the run.
		if _, ok := r.Pending.Take(pr.ApprovalID); !ok {
			continue
		}
		r.closeAwaitingRun(ctx, pr.SessionID, engine.RunResult{Error: ReasonExpired}, map[string]any{"resolution": "expired"})
		log.Printf("[recover] released pending run %s: %s", pr.ApprovalID, ReasonExpired)
	}
}
