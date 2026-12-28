package agent

import (
	"fmt"
	"sync"
)

// TemplateScheduleHandler registers a deferred deterministic run of a team
// template. The bridge wires it to the scheduler; the agent layer only knows
// the contract. spec is any schedule description the scheduler understands
// ("每天9点", "cron:0 9 * * 1-5", ...); the returned string tells the manager
// what was registered, including the first fire time.
type TemplateScheduleHandler func(template, spec string, vars map[string]string, originSession string) (string, error)

var templateSched struct {
	sync.RWMutex
	fn TemplateScheduleHandler
}

// SetTemplateScheduleHandler wires the scheduler into run_task_graph; nil
// disables scheduling (the tool then says so instead of failing oddly).
func SetTemplateScheduleHandler(fn TemplateScheduleHandler) {
	templateSched.Lock()
	templateSched.fn = fn
	templateSched.Unlock()
}

func scheduleTemplateRun(template, spec string, vars map[string]string, originSession string) (string, error) {
	templateSched.RLock()
	fn := templateSched.fn
	templateSched.RUnlock()
	if fn == nil {
		return "", fmt.Errorf("这个环境没有可用的调度器")
	}
	return fn(template, spec, vars, originSession)
}
