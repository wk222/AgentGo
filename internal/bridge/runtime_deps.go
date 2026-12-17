package bridge

import (
	"context"

	"agentgo/internal/apps"
	"agentgo/internal/core"
	"agentgo/internal/kanban"
	"agentgo/internal/memory"
	"agentgo/internal/scheduler"
	"agentgo/internal/taskhub"
	"agentgo/internal/workflow"
)

// runtimeDeps is the Runtime as seen by the subsystem hosts (proactiveHost, matrixHost): the
// embedded Runtime supplies its methods, the accessors below supply the stores that plugins attach
// after boot, so they are read at call time.
type runtimeDeps struct{ *Runtime }

var (
	_ proactiveDeps = runtimeDeps{}
	_ matrixDeps    = runtimeDeps{}
)

func (d runtimeDeps) AppStore() *apps.Store          { return d.appStore }
func (d runtimeDeps) Kanban() *kanban.Store          { return d.kanban }
func (d runtimeDeps) Memory() memory.Engine          { return d.mem }
func (d runtimeDeps) Pending() *core.PendingStore    { return d.pending }
func (d runtimeDeps) Scheduler() *scheduler.Store    { return d.sched }
func (d runtimeDeps) TaskHub() *taskhub.Hub          { return d.taskHub }
func (d runtimeDeps) WorkflowStore() *workflow.Store { return d.wfStore }
func (d runtimeDeps) WorkflowExec() func(ctx context.Context, workflowID, input string) (string, error) {
	return d.wfExec
}

// bindHosts wires the subsystem hosts to this runtime and returns it. A Runtime assembled by hand
// (tests) must call it before using proactive or matrix.
func (rt *Runtime) bindHosts() *Runtime {
	d := runtimeDeps{rt}
	rt.proactiveHost.deps = d
	rt.matrixHost.deps = d
	return rt
}
