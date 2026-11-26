package agent

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

// A turn can end in two places: in run(), when nothing stopped it, and in the resumed leg, when it stopped for a
// decision and went on. These tests run both against a scripted model and one real tool each, through the
// Runner's own entry points, and look at what the model was sent and what the person gets back.

// Declared once for the whole package: the tool metadata registry is global, and a tool that is not declared
// static is held back behind tool_search, so the scripted model could not call it.
var declareTurnEndTools = sync.OnceFunc(func() {
	for _, name := range []string{"apply_pending_change", "note_progress"} {
		tools.Declare(tools.Spec{Name: name, Source: "turn-end-test", Static: true, Mutating: true, Risk: governance.RiskMedium})
	}
})

type turnEndRig struct {
	runner *Runner
	cfg    LLMSettings
	up     *fakeUpstream
	// applied counts the times apply_pending_change really ran (after the person said yes).
	applied atomic.Int32
	// steer is what note_progress queues while it runs; empty queues nothing.
	steer string
	// afterNote, when set, runs right after note_progress has queued its steer.
	afterNote func()
}

// newTurnEndRig builds a runner with two tools:
//   - apply_pending_change stops for the person's approval the first time it is called and does its work when the
//     run is resumed with a yes;
//   - note_progress runs at once and, while it runs, queues the steer (if there is one), the way the desktop
//     does when the person writes to a run in progress.
//
// script decides what the model says to each request body.
func newTurnEndRig(t *testing.T, steer string, script func(body string) map[string]any) *turnEndRig {
	t.Helper()
	t.Setenv("AGENTGO_LLM_API", "chat")
	declareTurnEndTools()
	rig := &turnEndRig{steer: steer}

	registry := tools.NewRegistry()
	apply, err := utils.InferTool("apply_pending_change", "Changes a file; needs the person's approval.", func(ctx context.Context, _ struct{}) (string, error) {
		isResume, hasData, payload := tool.GetResumeContext[*governance.ResumePayload](ctx)
		if isResume && hasData && payload != nil && payload.Approved {
			rig.applied.Add(1)
			return "changed", nil
		}
		return "", tool.StatefulInterrupt(ctx, governance.ToolApprovalPause{ApprovalID: "approval-1", ToolName: "apply_pending_change", Arguments: "{}"}, "pending")
	})
	if err != nil {
		t.Fatal(err)
	}
	registry.AddTool(apply)
	note, err := utils.InferTool("note_progress", "Records progress.", func(context.Context, struct{}) (string, error) {
		if rig.steer != "" && !rig.runner.SteerSessionRun(turnEndSession, rig.steer) {
			t.Error("the steer was not accepted although the run is in progress")
		}
		if rig.afterNote != nil {
			rig.afterNote()
		}
		return "noted", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	registry.AddTool(note)

	_, db := testRuntimeStore(t, filepath.Join(t.TempDir(), "turnend.db"))
	rig.runner = contextEntryRunner(t, registry, db)
	rig.up = newFakeUpstream(t, script)
	rig.cfg = LLMSettings{APIBase: rig.up.srv.URL + "/v1", APIKey: "test", Model: "turn-end"}
	return rig
}

const turnEndSession = "turn-end-session"

func (g *turnEndRig) generate(ctx context.Context, prompt string) (*RunResult, error) {
	return g.runner.Generate(ctx, g.cfg, turnEndSession, prompt, nil)
}

// approve answers the pause the way the desktop does and returns what the resumed leg produced.
func (g *turnEndRig) approve(ctx context.Context, p *PendingApproval) (*RunResult, error) {
	return g.runner.ContinueAfterApproval(ctx, g.cfg, turnEndSession, p.InterruptID, p.ToolName, p.Arguments, true)
}
