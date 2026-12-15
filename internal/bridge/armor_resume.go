package bridge

import (
	"context"
	"errors"

	"agentgo/internal/agent"
	"agentgo/internal/core"
	"agentgo/internal/governance"
)

// armorResumer makes armor-break one resumable kind instead of a fake tool name.
//
// Armor-break's pause asks a question about what to do next: approve, and the runtime rolls
// the hesitant turn out of the model view and runs the model again. Nothing was paused
// mid-call, so there is no checkpoint to return to and no tool to re-execute. Resuming it
// therefore starts a fresh run, which is what NeedsCheckpoint reports and what the recovery
// path reads: an armor-break pause that outlived its process is still resumable, while an
// ordinary tool pause without a checkpoint is not.
//
// This type holds the runtime rather than being a free function because the continuation
// needs the model settings of the process that is resuming it.
type armorResumer struct {
	rt *Runtime
}

func (a armorResumer) Kind() string { return agent.ArmorBreakKind }

// NeedsCheckpoint is false: approving this starts a fresh run, so recovery must not treat a
// missing checkpoint as a reason to drop the request.
func (a armorResumer) NeedsCheckpoint() bool { return false }

func (a armorResumer) Resume(ctx context.Context, pr core.PendingRun, _ *governance.ResumePayload) (*agent.RunResult, error) {
	runner := a.rt.AgentRunner()
	if runner == nil {
		return nil, errors.New("智能体运行器不可用，无法恢复")
	}
	return runner.ContinueArmorBreak(ctx, a.rt.AgentLLMSettings(), pr.SessionID, pr.Arguments, nil)
}

// registerContributedResumers registers the kinds this runtime owns. It is called once from
// the runtime boot path, explicitly rather than from init, so the set of resumable kinds is
// visible where the runtime is assembled.
//
// A kind that is already registered is left alone: two runtimes in one process (a test rig
// building several) would otherwise fail the second time. Both handlers do the same thing,
// so which one wins does not change behaviour.
func registerContributedResumers(rt *Runtime) {
	if rt == nil {
		return
	}
	if _, ok := core.ResumerFor(agent.ArmorBreakKind); ok {
		return
	}
	_ = core.RegisterResumer(armorResumer{rt: rt})
}
