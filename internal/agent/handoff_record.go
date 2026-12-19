package agent

import (
	"context"
	"errors"
)

// recordHandoff notes a task given to a registered member in the team record and returns the call that closes it.
// A call to nobody on the roster (a generic sub-agent) is not a hand-off, and a missing store records nothing;
// the returned function is always safe to call.
func (r *Runner) recordHandoff(ctx context.Context, sessionID string, profile SubagentDef, in invokeSubagentInput, task string) func(context.Context, error, string) {
	_, finish := r.beginHandoff(ctx, sessionID, profile, in, task)
	return finish
}

// beginHandoff is recordHandoff that also returns the record's id ("" when nothing was recorded), for a run that
// may stop for the person and be finished later by someone else.
func (r *Runner) beginHandoff(ctx context.Context, sessionID string, profile SubagentDef, in invokeSubagentInput, task string) (string, func(context.Context, error, string)) {
	nothing := func(context.Context, error, string) {}
	if r == nil || r.teamStore == nil || profile.ID == "" {
		return "", nothing
	}
	name := profile.Name
	if name == "" {
		name = in.AgentName
	}
	id, err := r.teamStore.BeginHandoff(ctx, sessionID, profile.ID, name, in.Title, task)
	if err != nil {
		return "", nothing
	}
	return id, func(ctx context.Context, runErr error, result string) {
		status := HandoffDone
		switch {
		case errors.Is(runErr, ErrMemberCanceled):
			status, result = HandoffCanceled, ErrMemberCanceled.Error()
		case errors.Is(runErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
			status, result = HandoffCanceled, "已取消"
		case runErr != nil:
			status, result = HandoffFailed, runErr.Error()
		}
		// The caller's context may be what was cancelled; the record must still be written.
		_ = r.teamStore.FinishHandoff(context.WithoutCancel(ctx), id, status, result)
	}
}

// markHandoffWaiting records that the member stopped for the person; the hand-off is neither running nor done.
func (r *Runner) markHandoffWaiting(ctx context.Context, id, note string) {
	if r == nil || r.teamStore == nil || id == "" {
		return
	}
	_ = r.teamStore.FinishHandoff(context.WithoutCancel(ctx), id, HandoffWaiting, note)
}
