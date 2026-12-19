package agent

import (
	"context"
	"errors"
	"sync"
)

// ErrMemberCanceled is why a member's run ended when the person stopped that one task (not the manager's whole turn).
var ErrMemberCanceled = errors.New("用户取消了这项任务")

// canceledMemberReport is what the manager reads when the person stopped a member's task. It is a report, not an
// error: an error reads as a failure, and the manager would hand the same task out again.
const canceledMemberReport = "用户取消了这项任务，成员已经停下，任务没有做完。不要重新派发同一任务，除非用户要求；请据已有的产出继续，或向用户说明。"

// memberRuns holds the cancel of every member run going on right now, by the id of its team-board record.
var memberRuns = struct {
	sync.Mutex
	cancel map[string]context.CancelCauseFunc
}{cancel: map[string]context.CancelCauseFunc{}}

// TrackMemberRun returns a context CancelMemberRun can end and the call that forgets it. A run with no board
// record (id "") cannot be named, so it is not tracked.
func TrackMemberRun(ctx context.Context, handoffID string) (context.Context, func()) {
	if handoffID == "" {
		return ctx, func() {}
	}
	rctx, cancel := context.WithCancelCause(ctx)
	memberRuns.Lock()
	memberRuns.cancel[handoffID] = cancel
	memberRuns.Unlock()
	return rctx, func() {
		memberRuns.Lock()
		delete(memberRuns.cancel, handoffID)
		memberRuns.Unlock()
		cancel(nil)
	}
}

// CancelMemberRun ends the run of the member working on a board record. It reports whether there was one.
func CancelMemberRun(handoffID string) bool {
	memberRuns.Lock()
	cancel, ok := memberRuns.cancel[handoffID]
	memberRuns.Unlock()
	if ok {
		cancel(ErrMemberCanceled)
	}
	return ok
}

// MemberRunCanceled reports whether ctx ended because the person stopped this member's task.
func MemberRunCanceled(ctx context.Context) bool {
	return errors.Is(context.Cause(ctx), ErrMemberCanceled)
}
