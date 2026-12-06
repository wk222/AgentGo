package proactive

import "strings"

// ObservedToolCall represents a recorded tool invocation from session CallTrace.
type ObservedToolCall struct {
	Name     string
	ArgsJSON string
}

// DistilledStep describes one node in a synthesized multi-step workflow.
type DistilledStep struct {
	Type     string // tool | llm | notify
	Title    string
	ToolName string
	ArgsJSON string
	Prompt   string
}

var skipDistillTools = map[string]bool{
	"todo_write":       true,
	"update_plan":      true,
	"delete_file":      true,
	"remove_file":      true,
	"ask_user":         true,
	"request_approval": true,
}

// DistillWorkflowSteps synthesizes a safe multi-node workflow sequence
// (up to 3 distinct tool nodes -> LLM synthesis node -> optional notify node)
// from an accepted habit and its observed tool trajectory.
func DistillWorkflowSteps(taskTitle, prompt string, calls []ObservedToolCall) []DistilledStep {
	var steps []DistilledStep
	lastSig := ""
	for _, c := range calls {
		name := strings.TrimSpace(c.Name)
		if name == "" || skipDistillTools[strings.ToLower(name)] {
			continue
		}
		args := strings.TrimSpace(c.ArgsJSON)
		if args == "" {
			args = "{}"
		}
		sig := name + "|" + args
		if sig == lastSig {
			continue
		}
		lastSig = sig
		steps = append(steps, DistilledStep{
			Type:     "tool",
			Title:    "调用 " + name,
			ToolName: name,
			ArgsJSON: args,
		})
		if len(steps) >= 3 {
			break
		}
	}

	llmPrompt := strings.TrimSpace(prompt)
	if llmPrompt == "" {
		llmPrompt = strings.TrimSpace(taskTitle)
	}
	if len(steps) > 0 {
		llmPrompt = "结合前置工具执行输出：\n{{last}}\n\n按以下要求整理交付结果：\n" + llmPrompt
	} else if !strings.Contains(llmPrompt, "{{input}}") && !strings.Contains(llmPrompt, "{{last}}") {
		llmPrompt = llmPrompt + "\n\n补充输入：{{input}}"
	}

	steps = append(steps, DistilledStep{
		Type:   "llm",
		Title:  "汇总与生成结论",
		Prompt: llmPrompt,
	})

	hay := strings.ToLower(taskTitle + " " + prompt)
	if strings.Contains(hay, "周报") || strings.Contains(hay, "日报") || strings.Contains(hay, "汇报") ||
		strings.Contains(hay, "提醒") || strings.Contains(hay, "通知") || strings.Contains(hay, "简报") {
		steps = append(steps, DistilledStep{
			Type:   "notify",
			Title:  "推送结果通知",
			Prompt: "{{last}}",
		})
	}
	return steps
}
