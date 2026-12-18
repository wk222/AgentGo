package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/callbacks"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"

	"agentgo/internal/agent"
	"agentgo/internal/capability"
	"agentgo/internal/checkpoint"
	"agentgo/internal/config"
	"agentgo/internal/governance"
	"agentgo/internal/scheduler"
	"agentgo/internal/tools"
	"agentgo/internal/workflow"
)

// WorkflowRuntime runs workflows: it builds the RunContext (model, tools, sub
// workflows, scheduler, checkpoints), executes or resumes a definition, and
// records the run. It is a snapshot of what the host has wired at the time; the
// host builds a fresh one per call. Nil dependencies degrade (no governance
// without Approvals, no cron without Sched, ...).
type WorkflowRuntime struct {
	Store       *workflow.Store
	Tools       *tools.Registry
	Approvals   *governance.ApprovalQueue
	Runner      *agent.Runner
	Bus         *capability.Bus
	Sched       *scheduler.Store
	Checkpoints *checkpoint.SQLiteStore
	LLM         agent.LLMSettings
	// ChatOnce is the plain model call used when there is no API key or runner.
	ChatOnce func(ctx context.Context, system, user string) (string, error)
	// OnEvent persists/forwards workflow step events.
	OnEvent func(workflow.Event)
}

var errNoWorkflowStore = fmt.Errorf("workflow store unavailable")

// stoppedForPerson is the error for an agent run that stopped for an approval or a question. A workflow node has no
// card to show and no way to resume the run later, so it must fail the node; passing the (empty or partial) text on
// would make a step that never ran look finished.
func stoppedForPerson(res *agent.RunResult) error {
	if res == nil || res.PendingApproval == nil {
		return nil
	}
	return fmt.Errorf("工作流里的智能体停在了需要人决定的地方（%s），这一步没有完成；需要批准的工具请先在对话里放行，或改用不需要批准的做法", res.PendingApproval.ToolName)
}

func (r *WorkflowRuntime) chatOnce(ctx context.Context, system, user string) (string, error) {
	if r.ChatOnce == nil {
		return "", fmt.Errorf("model unavailable")
	}
	return r.ChatOnce(ctx, system, user)
}

// RunContext builds a mutable RunContext for Eino compose graph tools (shared pointer, per-invoke Input).
func (r *WorkflowRuntime) RunContext(workflowID string) *workflow.RunContext {
	return r.RunContextWithCallbacks(workflowID, nil)
}

func (r *WorkflowRuntime) RunContextWithCallbacks(workflowID string, toolCallbacks []callbacks.Handler) *workflow.RunContext {
	wid := workflowID
	rc := &workflow.RunContext{
		Vars: workflow.NewVarBag(),
	}
	cfg := r.LLM
	rc.LLMGenerate = func(ctx context.Context, prompt string) (string, error) {
		if cfg.APIKey == "" || r.Runner == nil {
			return r.chatOnce(ctx, "", prompt)
		}
		res, err := r.Runner.Generate(ctx, cfg, "", prompt, nil)

		if err != nil {
			return "", err
		}
		if err := stoppedForPerson(res); err != nil {
			return "", err
		}
		return res.Content, nil
	}
	rc.ToolRunner = r.ToolRunner(context.Background(), toolCallbacks)
	rc.RunSubworkflow = func(ctx context.Context, subID, subInput string) (string, error) {
		return r.Execute(ctx, subID, subInput)
	}
	if r.Store != nil {
		// Custom nodes (type "custom:<id>") are looked up in the same store as workflows.
		rc.ResolveNode = r.Store.GetNode
	}
	rc.AgentRun = func(ctx context.Context, sessionID, prompt string) (string, error) {
		if cfg.APIKey == "" || r.Runner == nil {
			return r.chatOnce(ctx, "", prompt)
		}
		res, err := r.Runner.Generate(ctx, cfg, sessionID, prompt, nil)

		if err != nil {
			return "", err
		}
		if err := stoppedForPerson(res); err != nil {
			return "", err
		}
		return res.Content, nil
	}
	rc.ScheduleCron = func(ctx context.Context, spec, prompt, sessionID string) (string, error) {
		if r.Sched == nil {
			return "", fmt.Errorf("scheduler unavailable")
		}
		job, err := r.Sched.Create("workflow:"+wid, spec, prompt, sessionID)
		if err != nil {
			return "", err
		}
		return job.ID, nil
	}
	rc.LeaseStore = workflow.DefaultLeaseStore()
	if r.Checkpoints != nil && workflowCheckpointEnabled() {
		rc.CheckPointStore = r.Checkpoints
	}
	return rc
}

func (r *WorkflowRuntime) EffectivePolicy() governance.Policy {
	policy := governance.DefaultPolicy()
	if r.Runner != nil {
		policy = r.Runner.EffectivePolicy()
	}
	return policy
}

func (r *WorkflowRuntime) ToolCallbacks() []callbacks.Handler {
	if r.Bus == nil {
		return nil
	}
	return []callbacks.Handler{agent.NewTraceCallbackHandler(r.Bus)}
}

func (r *WorkflowRuntime) Governance() *governance.GovernanceMiddleware {
	if r.Approvals == nil {
		return nil
	}
	return governance.NewGovernanceMiddleware(r.Approvals, r.EffectivePolicy())
}

func (r *WorkflowRuntime) ToolRunner(ctx context.Context, cbs []callbacks.Handler) workflow.ToolRunner {
	if bridge, err := r.ToolsBridge(ctx, cbs); err == nil {
		return bridge
	}
	return workflow.ToolRunnerFunc(func(ctx context.Context, toolName, argsJSON string) (string, error) {
		return r.ToolInvoke(ctx, toolName, argsJSON)
	})
}

func (r *WorkflowRuntime) ToolsBridge(ctx context.Context, cbs []callbacks.Handler) (*workflow.ToolsBridge, error) {
	if r.Tools == nil {
		return nil, fmt.Errorf("tool registry unavailable")
	}
	toolMW := []compose.ToolMiddleware{agent.ComposeToolHealMiddleware()}
	if r.Approvals != nil {
		toolMW = append(toolMW, governance.ComposeToolMiddleware(r.Approvals, r.EffectivePolicy()))
	}
	reg := r.Tools
	return workflow.NewToolsBridge(ctx, workflow.ToolsBridgeConfig{
		Tools:               reg.GetAllTools(),
		ToolCallMiddlewares: toolMW,
		Callbacks:           cbs,
		Lookup: func(name string) (tool.BaseTool, bool) {
			return reg.Get(name)
		},
	})
}

func (r *WorkflowRuntime) ToolInvoke(ctx context.Context, toolName, argsJSON string) (string, error) {
	if r.Tools == nil {
		return "", fmt.Errorf("tool registry unavailable")
	}
	return tools.GovernedInvokeJSON(ctx, r.Tools, r.Governance(), toolName, argsJSON)
}

func workflowCheckpointEnabled() bool {
	return config.WorkflowCheckpoint.On()
}

func (r *WorkflowRuntime) Execute(ctx context.Context, workflowID, input string) (string, error) {
	if r.Store == nil {
		return "", errNoWorkflowStore
	}
	def, err := r.Store.Get(workflowID)
	if err != nil {
		return "", err
	}
	runID := workflowID + ":" + fmt.Sprintf("%d", time.Now().UnixNano())
	bus := workflow.DefaultSignalBus()

	rc := r.RunContextWithCallbacks(workflowID, r.ToolCallbacks())
	rc.RunID = runID
	rc.Input = input
	rc.CheckPointID = workflow.CheckpointID(workflowID, runID)
	rc.SignalWait = func(ctx context.Context, name string, timeout time.Duration) (string, error) {
		return bus.Wait(ctx, runID, name, timeout)
	}
	rc.SignalEmit = func(ctx context.Context, name, payload string) {
		bus.Emit(runID, name, payload)
	}
	rc.OnEvent = r.OnEvent

	if r.Store != nil {
		_ = r.Store.SaveRun(workflow.RunRecord{
			ID:         runID,
			WorkflowID: workflowID,
			Input:      input,
			Status:     "running",
		})
	}

	out, err := workflow.Execute(ctx, def, *rc)

	if r.Store != nil {
		status := "completed"
		var errStr string
		if err != nil {
			if _, ok := workflow.AsInterrupt(err); ok {
				status = "paused"
			} else {
				status = "failed"
			}
			errStr = err.Error()
		}
		_ = r.Store.SaveRun(workflow.RunRecord{
			ID:         runID,
			WorkflowID: workflowID,
			Input:      input,
			Output:     out,
			Status:     status,
			Error:      errStr,
		})
	}

	if err == nil && r.Bus != nil {
		r.Bus.PublishWorkflowDone(ctx, agent.SessionIDFromContext(ctx), workflowID, out)
	}
	return out, err
}

func (r *WorkflowRuntime) Resume(ctx context.Context, workflowID, checkPointID, interruptID, resumeJSON string) (string, error) {
	if r.Store == nil {
		return "", errNoWorkflowStore
	}
	def, err := r.Store.Get(workflowID)
	if err != nil {
		return "", err
	}
	runID := checkPointID
	if prefix := "wf:" + workflowID + ":"; strings.HasPrefix(checkPointID, prefix) {
		runID = strings.TrimPrefix(checkPointID, prefix)
	}
	rc := r.resumeRunContext(workflowID, checkPointID, runID)
	r.markRunRunning(workflowID, runID)

	out, err := workflow.ResumeExecute(ctx, def, *rc, interruptID, parseWorkflowResumeData(resumeJSON))
	r.saveRunOutcome(workflowID, runID, out, err)
	return out, err
}

// ResumeFromGeneration continues a run from an earlier pause instead of its
// latest one (checkpoint time travel). The run's own slot is where progress
// lands again, so the generation it came from stays as it was.
func (r *WorkflowRuntime) ResumeFromGeneration(ctx context.Context, workflowID, checkPointID string, generation int, resumeJSON string) (string, error) {
	if r.Store == nil {
		return "", errNoWorkflowStore
	}
	def, err := r.Store.Get(workflowID)
	if err != nil {
		return "", err
	}
	runID := checkPointID
	if prefix := "wf:" + workflowID + ":"; strings.HasPrefix(checkPointID, prefix) {
		runID = strings.TrimPrefix(checkPointID, prefix)
	}
	rc := r.resumeRunContext(workflowID, checkPointID, runID)
	r.markRunRunning(workflowID, runID)

	out, err := workflow.ResumeFromGeneration(ctx, def, *rc, generation, parseWorkflowResumeData(resumeJSON))
	r.saveRunOutcome(workflowID, runID, out, err)
	return out, err
}

// Lineage lists the pauses recorded for a run's checkpoint, oldest first.
func (r *WorkflowRuntime) Lineage(ctx context.Context, checkPointID string) ([]workflow.LineageEntry, error) {
	if r.Checkpoints == nil || !workflowCheckpointEnabled() {
		return nil, fmt.Errorf("workflow checkpoints are unavailable")
	}
	return workflow.LoadLineage(ctx, r.Checkpoints, strings.TrimSpace(checkPointID))
}

// resumeRunContext builds the context a resumed run needs: its own slot, the
// input it started with (the resumed graph does not carry it) and the signal bus.
func (r *WorkflowRuntime) resumeRunContext(workflowID, checkPointID, runID string) *workflow.RunContext {
	bus := workflow.DefaultSignalBus()
	rc := r.RunContextWithCallbacks(workflowID, r.ToolCallbacks())
	rc.RunID = runID
	rc.CheckPointID = strings.TrimSpace(checkPointID)
	if r.Store != nil {
		if runRec, getErr := r.Store.GetRun(runID); getErr == nil {
			rc.Input = runRec.Input
		}
	}
	rc.SignalWait = func(ctx context.Context, name string, timeout time.Duration) (string, error) {
		return bus.Wait(ctx, runID, name, timeout)
	}
	rc.SignalEmit = func(ctx context.Context, name, payload string) {
		bus.Emit(runID, name, payload)
	}
	rc.OnEvent = r.OnEvent
	return rc
}

func (r *WorkflowRuntime) markRunRunning(workflowID, runID string) {
	if r.Store == nil {
		return
	}
	if runRec, getErr := r.Store.GetRun(runID); getErr == nil {
		runRec.Status = "running"
		_ = r.Store.SaveRun(runRec)
		return
	}
	_ = r.Store.SaveRun(workflow.RunRecord{
		ID:         runID,
		WorkflowID: workflowID,
		Status:     "running",
	})
}

func (r *WorkflowRuntime) saveRunOutcome(workflowID, runID, out string, err error) {
	if r.Store == nil {
		return
	}
	status := "completed"
	var errStr string
	if err != nil {
		if _, ok := workflow.AsInterrupt(err); ok {
			status = "paused"
		} else {
			status = "failed"
		}
		errStr = err.Error()
	}
	if runRec, getErr := r.Store.GetRun(runID); getErr == nil {
		runRec.Status = status
		runRec.Output = out
		runRec.Error = errStr
		runRec.UpdatedAt = time.Now().Unix()
		_ = r.Store.SaveRun(runRec)
		return
	}
	_ = r.Store.SaveRun(workflow.RunRecord{
		ID:         runID,
		WorkflowID: workflowID,
		Status:     status,
		Output:     out,
		Error:      errStr,
	})
}

// parseWorkflowResumeData turns the IPC payload into what the paused node
// expects: an approval payload when it looks like one, otherwise the raw JSON.
func parseWorkflowResumeData(resumeJSON string) any {
	if strings.TrimSpace(resumeJSON) == "" {
		return nil
	}
	var resumeData any
	var probe struct {
		Approved *bool `json:"approved"`
	}
	if err := json.Unmarshal([]byte(resumeJSON), &probe); err == nil && probe.Approved != nil {
		var approvalResume governance.ResumePayload
		if err := json.Unmarshal([]byte(resumeJSON), &approvalResume); err == nil {
			resumeData = approvalResume
		}
	}
	if resumeData == nil {
		_ = json.Unmarshal([]byte(resumeJSON), &resumeData)
	}
	return resumeData
}
