package agent

import (
	"context"
	"fmt"
	"time"
)

// RunTemplateGraph looks the named template up, instantiates it at this very
// moment — date and time variables render now, so a deferred run speaks of the
// moment it fires, not of when it was scheduled — and starts the graph. It is
// the deterministic execution path: no agent re-plans what a template already
// decides. The scheduler fires it; run_task_graph uses it for template+run-now.
func (r *Runner) RunTemplateGraph(ctx context.Context, cfg LLMSettings, sessionID, templateName string, vars map[string]string, goal string) (GraphReport, bool, error) {
	if r.teamStore == nil {
		return GraphReport{}, false, fmt.Errorf("团队没有可用的模板存储")
	}
	tpl, ok, err := r.teamStore.GetTemplate(ctx, templateName)
	if err != nil {
		return GraphReport{}, false, err
	}
	if !ok {
		return GraphReport{}, false, fmt.Errorf("没有叫「%s」的模板", templateName)
	}
	g, specs, err := instantiateTemplate(&tpl, vars, time.Now(), loadGraphLimits().maxTasks)
	if err != nil {
		return GraphReport{}, false, err
	}
	if goal == "" {
		goal = g
	}
	return r.StartTaskGraph(ctx, cfg, sessionID, goal, specs, 0)
}
