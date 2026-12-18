package agent

import (
	"context"
	"fmt"
	"strings"
)

// RunSubagentProfile runs a sub-task with an optional registered profile (role/system prompt).
func (r *Runner) RunSubagentProfile(ctx context.Context, cfg LLMSettings, sessionID string, profile SubagentDef, task string) (string, error) {
	task = strings.TrimSpace(task)
	if task == "" {
		return "", fmt.Errorf("empty subagent task")
	}
	var prompt string
	if strings.TrimSpace(profile.SystemPrompt) != "" {
		prompt = fmt.Sprintf("%s\n\n[子任务]\n%s\n请专注完成，简洁汇报。", strings.TrimSpace(profile.SystemPrompt), task)
	} else {
		prompt = fmt.Sprintf("[子智能体任务] %s\n请专注完成上述子任务，简洁汇报结果。", task)
	}
	if hint := strings.TrimSpace(profile.ModelHint); hint != "" && cfg.Model == "" {
		cfg.Model = hint
	}
	sid := sessionID
	if profile.Name != "" {
		sid = sessionID + ":sub:" + profile.Name
	}
	res, err := r.Generate(ctx, cfg, sid, prompt, nil)
	if err != nil {
		return "", err
	}
	return subagentReport(res), nil
}

// subagentReport is what the delegating agent reads. A child that finished its work with tool
// calls can end on an empty message; handing that back verbatim reads as "nothing happened" and
// the parent dispatches the same task again.
func subagentReport(res *RunResult) string {
	if res == nil {
		return "子智能体没有返回内容。"
	}
	if text := strings.TrimSpace(res.Content); text != "" {
		return res.Content
	}
	if res.PendingApproval != nil {
		return fmt.Sprintf("子智能体停在了需要批准的操作上（%s），任务没有完成。", res.PendingApproval.ToolName)
	}
	if res.UsedTools {
		return "子智能体已经执行完毕（调用了工具），但没有给出文字汇报。不要重复派发同一任务；请据已有的工具产出汇总，或换一种问法追问。"
	}
	return "子智能体没有返回内容。"
}

// SetSubagentRegistry attaches the persisted subagent catalog.
func (r *Runner) SetSubagentRegistry(reg *SubagentRegistry) {
	r.subagentReg = reg
}

// SubagentRegistry returns the registry when configured.
func (r *Runner) SubagentRegistry() *SubagentRegistry {
	return r.subagentReg
}
