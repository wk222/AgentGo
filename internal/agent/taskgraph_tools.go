package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

const (
	runTaskGraphTool = "run_task_graph"
	getTaskGraphTool = "get_task_graph"
)

type runTaskGraphInput struct {
	Goal          string            `json:"goal,omitempty" jsonschema:"description=What the whole graph is for, in one sentence"`
	Tasks         []TaskSpec        `json:"tasks,omitempty" jsonschema:"description=The tasks. A task starts when every task it depends on is done and receives their results; tasks that do not depend on each other run at the same time"`
	Template      string            `json:"template,omitempty" jsonschema:"description=Name of a saved task template (see task_template) to instantiate instead of writing tasks inline"`
	Vars          map[string]string `json:"vars,omitempty" jsonschema:"description=Values for the template's {{variables}}; date/time/weekday are automatic"`
	Schedule      string            `json:"schedule,omitempty" jsonschema:"description=When set with template: do not run now, register a deterministic deferred run instead — every fire instantiates the template fresh (dates are of the moment) without re-planning. Examples: 每天9点 / cron:0 9 * * 1-5 / at:2026-11-05 09:30"`
	MaxConcurrent int               `json:"max_concurrent,omitempty" jsonschema:"description=Optional: run at most this many tasks at once (cannot raise the configured limit)"`
}

type taskGraphOutput struct {
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

type getTaskGraphInput struct {
	RunID string `json:"run_id,omitempty" jsonschema:"description=The graph id returned by run_task_graph; empty means the latest graph of this conversation"`
}

// RegisterTaskGraphTools adds run_task_graph and get_task_graph. Only the manager (delegation depth 0) can submit
// a graph: a member that wants more done asks the manager.
func RegisterTaskGraphTools(r *tools.Registry, runner *Runner, llm func() LLMSettings, sessionID func(context.Context) string) error {
	if runner == nil || r == nil || !TaskGraphEnabled() {
		return nil
	}
	run, err := utils.InferTool(runTaskGraphTool,
		"Hand the team a whole job at once as a graph of tasks with dependencies. Independent tasks run in parallel, a task "+
			"that depends on others starts when they are done and is given their results. Returns when everything is done, "+
			"something failed, or a member waits for the user's approval. Use it when several members' work depends on each "+
			"other; for one task use invoke_subagent. When a task produces files, list them in its deliverables: a task whose "+
			"files are missing after the member says it is done is marked failed. With template+schedule the run is "+
			"registered instead of started: every fire instantiates the template deterministically — no re-planning, "+
			"dates are of the moment — so prefer it for recurring routines over asking to be woken up.",
		func(ctx context.Context, in runTaskGraphInput) (taskGraphOutput, error) {
			if governance.SubagentDepth(ctx) > 0 {
				return taskGraphOutput{Error: "只有经理能提交任务图；需要更多人手时，把需求告诉经理。"}, nil
			}
			goal, specs := strings.TrimSpace(in.Goal), in.Tasks
			if name := strings.TrimSpace(in.Template); name != "" {
				if runner.teamStore == nil {
					return taskGraphOutput{Error: "团队没有可用的模板存储"}, nil
				}
				tpl, ok, err := runner.teamStore.GetTemplate(ctx, name)
				if err != nil {
					return taskGraphOutput{Error: err.Error()}, nil
				}
				if !ok {
					return taskGraphOutput{Error: fmt.Sprintf("没有叫「%s」的模板；用 task_template 的 list 看现存的", name)}, nil
				}
				g, sp, err := instantiateTemplate(&tpl, in.Vars, time.Now(), loadGraphLimits().maxTasks)
				if err != nil {
					return taskGraphOutput{Error: err.Error()}, nil
				}
				if goal == "" {
					goal = g
				}
				specs = sp
			}
			if sched := strings.TrimSpace(in.Schedule); sched != "" {
				if strings.TrimSpace(in.Template) == "" {
					return taskGraphOutput{Error: "定时执行只支持模板：先把流程用 task_template 存成模板，再带 schedule 调用"}, nil
				}
				if len(in.Tasks) > 0 {
					return taskGraphOutput{Error: "schedule 与内联 tasks 二选一：定时只跑存好的模板"}, nil
				}
				msg, err := scheduleTemplateRun(in.Template, sched, in.Vars, sessionID(ctx))
				if err != nil {
					return taskGraphOutput{Error: err.Error()}, nil
				}
				return taskGraphOutput{Result: msg}, nil
			}
			if len(specs) == 0 {
				return taskGraphOutput{Error: "要么直接给 tasks，要么用 template 指定一张存好的模板"}, nil
			}
			rep, dup, err := runner.StartTaskGraph(ctx, llm(), sessionID(ctx), goal, specs, in.MaxConcurrent)
			if err != nil {
				return taskGraphOutput{Error: err.Error()}, nil
			}
			text := GraphReportText(rep)
			if dup {
				text = "这张任务图已经提交过了，还没结束，这是它现在的情况（没有重复提交）：\n" + text
			}
			return taskGraphOutput{Result: text}, nil
		})
	if err != nil {
		return err
	}
	// Deferred: only the management agent of a team has a use for them, so the other conversations do not pay for
	// the schemas on every turn (the first-turn list has a byte budget). The manager's rules say to fetch them
	// with tool_search.
	r.Declare(tools.Spec{Name: runTaskGraphTool, Source: "builtin", Deferred: true, Risk: governance.RiskHigh})
	r.Declare(tools.Spec{Name: getTaskGraphTool, Source: "builtin", Deferred: true, Risk: governance.RiskLow})
	r.AddTool(run)
	get, err := utils.InferTool(getTaskGraphTool,
		"Read a task graph: each task's state and result. Use it after a graph that was waiting for approval has finished.",
		func(ctx context.Context, in getTaskGraphInput) (taskGraphOutput, error) {
			if runner.teamStore == nil {
				return taskGraphOutput{Error: "团队没有可用的成员名册"}, nil
			}
			runID := strings.TrimSpace(in.RunID)
			if runID == "" {
				latest, ok, err := runner.teamStore.LatestRunOfSession(ctx, sessionID(ctx))
				if err != nil || !ok {
					return taskGraphOutput{Error: "这个对话里还没有任务图"}, nil
				}
				runID = latest.ID
			}
			rep, err := runner.graphReport(ctx, runID)
			if err != nil {
				return taskGraphOutput{Error: err.Error()}, nil
			}
			if rep.Run.SessionID != sessionID(ctx) {
				return taskGraphOutput{Error: "没有这张任务图"}, nil
			}
			return taskGraphOutput{Result: GraphReportText(rep)}, nil
		})
	if err != nil {
		return err
	}
	r.AddTool(get)
	return registerTaskTemplateTool(r, runner)
}
