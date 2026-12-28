package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool/utils"

	"agentgo/internal/governance"
	"agentgo/internal/tools"
)

const taskTemplateTool = "task_template"

type taskTemplateInput struct {
	Action      string     `json:"action" jsonschema:"description=save | list | get | delete"`
	Name        string     `json:"name,omitempty" jsonschema:"description=Template name; for save it is the key a later save replaces"`
	Description string     `json:"description,omitempty" jsonschema:"description=What this pipeline is for; shown in list"`
	Goal        string     `json:"goal,omitempty" jsonschema:"description=One sentence for the whole run; may carry {{variables}}"`
	Tasks       []TaskSpec `json:"tasks,omitempty" jsonschema:"description=The task shape to keep. Texts may carry {{variables}}: date/time/datetime/weekday fill themselves, everything else is asked for at run time"`
}

type taskTemplateOutput struct {
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

// registerTaskTemplateTool adds task_template: the manager keeps a reusable pipeline by saving the graph shape
// once, then runs it by name — a daily operations pipeline is the same every morning and should not be replanned.
func registerTaskTemplateTool(r *tools.Registry, runner *Runner) error {
	tpl, err := utils.InferTool(taskTemplateTool,
		"Keep a task graph as a reusable template (save), see what is saved (list/get), or drop one (delete). "+
			"A template freezes a recurring pipeline — same members, same order, same deliverables — so running it is a "+
			"run_task_graph with template=<name> instead of planning the tasks again. Write {{variables}} into goal/task "+
			"texts for what changes every run; {{date}} {{time}} {{datetime}} {{weekday}} fill themselves.",
		func(ctx context.Context, in taskTemplateInput) (taskTemplateOutput, error) {
			if governance.SubagentDepth(ctx) > 0 {
				return taskTemplateOutput{Error: "只有经理能管理任务模板。"}, nil
			}
			if runner.teamStore == nil {
				return taskTemplateOutput{Error: "团队没有可用的模板存储"}, nil
			}
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "save":
				t, err := runner.teamStore.SaveTemplate(ctx, TaskTemplate{
					Name: strings.TrimSpace(in.Name), Description: strings.TrimSpace(in.Description),
					Goal: strings.TrimSpace(in.Goal), Tasks: in.Tasks,
				}, loadGraphLimits().maxTasks)
				if err != nil {
					return taskTemplateOutput{Error: err.Error()}, nil
				}
				need := templateVars(&t)
				msg := fmt.Sprintf("模板「%s」已保存（%d 个任务）。运行：run_task_graph template=%q", t.Name, len(t.Tasks), t.Name)
				if len(need) > 0 {
					msg += fmt.Sprintf("，vars 里要给：%s", strings.Join(need, "、"))
				}
				return taskTemplateOutput{Result: msg}, nil
			case "list":
				list, err := runner.teamStore.ListTemplates(ctx)
				if err != nil {
					return taskTemplateOutput{Error: err.Error()}, nil
				}
				if len(list) == 0 {
					return taskTemplateOutput{Result: "还没有保存任何模板"}, nil
				}
				var b strings.Builder
				fmt.Fprintf(&b, "已保存 %d 张模板：\n", len(list))
				for i, t := range list {
					need := templateVars(&t)
					fmt.Fprintf(&b, "%d. %s（%d 个任务）", i+1, t.Name, len(t.Tasks))
					if t.Description != "" {
						fmt.Fprintf(&b, "——%s", t.Description)
					}
					if len(need) > 0 {
						fmt.Fprintf(&b, "；需要变量：%s", strings.Join(need, "、"))
					}
					b.WriteString("\n")
				}
				return taskTemplateOutput{Result: strings.TrimRight(b.String(), "\n")}, nil
			case "get":
				t, ok, err := runner.teamStore.GetTemplate(ctx, strings.TrimSpace(in.Name))
				if err != nil {
					return taskTemplateOutput{Error: err.Error()}, nil
				}
				if !ok {
					return taskTemplateOutput{Error: fmt.Sprintf("没有叫「%s」的模板", in.Name)}, nil
				}
				var b strings.Builder
				fmt.Fprintf(&b, "模板「%s」：%s\n目标：%s\n任务：\n", t.Name, t.Description, t.Goal)
				for _, task := range t.Tasks {
					fmt.Fprintf(&b, "- [%s] %s → %s", task.ID, task.Agent, task.Title)
					if len(task.DependsOn) > 0 {
						fmt.Fprintf(&b, "（等 %s）", strings.Join(task.DependsOn, "、"))
					}
					fmt.Fprintf(&b, "\n  %s\n", task.Task)
				}
				return taskTemplateOutput{Result: strings.TrimRight(b.String(), "\n")}, nil
			case "delete":
				if err := runner.teamStore.DeleteTemplate(ctx, strings.TrimSpace(in.Name)); err != nil {
					return taskTemplateOutput{Error: err.Error()}, nil
				}
				return taskTemplateOutput{Result: fmt.Sprintf("模板「%s」已删除（如果它存在过）", in.Name)}, nil
			default:
				return taskTemplateOutput{Error: "action 必须是 save | list | get | delete"}, nil
			}
		})
	if err != nil {
		return err
	}
	r.Declare(tools.Spec{Name: taskTemplateTool, Source: "builtin", Deferred: true, Risk: governance.RiskLow})
	r.AddTool(tpl)
	return nil
}
