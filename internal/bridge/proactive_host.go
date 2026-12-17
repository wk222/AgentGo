package bridge

import (
	"context"
	"sync"
	"sync/atomic"

	"agentgo/internal/admin"
	"agentgo/internal/agent"
	"agentgo/internal/apps"
	"agentgo/internal/experts"
	"agentgo/internal/kanban"
	"agentgo/internal/memory"
	"agentgo/internal/notifyprefs"
	"agentgo/internal/proactive"
	"agentgo/internal/scheduler"
	"agentgo/internal/sessions"
	"agentgo/internal/taskhub"
	"agentgo/internal/workflow"
	"agentgo/internal/workspace"
)

// proactiveHost is the proactive subsystem: its own state plus the narrow view of the rest of
// the runtime it needs (deps). Runtime embeds it, so its methods stay callable as rt.proactiveFor,
// rt.ObserveSteer and so on. deps must be bound (Runtime.bindProactive) before use.
type proactiveHost struct {
	deps proactiveDeps

	// proactive collects the corrections this runtime already records and, in shadow mode, turns
	// repeats into candidates. Nil when the feature is off.
	proactive          *proactiveLoop
	proactiveOnce      sync.Once
	proactiveMu        sync.RWMutex
	onProactiveUpdated func()
	proactiveForks     *workspace.ForkRegistry
	proactiveForksOnce sync.Once
	worldEngine        *proactive.WorldEngine
	worldOnce          sync.Once
	userModel          *proactive.UserModelStore
	userModelOnce      sync.Once
	observerMu         sync.Mutex
	observerStop       context.CancelFunc
	observerRunning    atomic.Bool
}

// proactiveDeps is everything the proactive subsystem reads from the rest of the runtime. The
// stores are returned at call time because plugins attach them after boot.
type proactiveDeps interface {
	DataDir() string
	WorkspaceRoot() string
	LLMConfig() LLMConfig
	AgentRunner() *agent.Runner
	CreateAdminDurableTask(ctx context.Context, goal string) (*admin.DurableTask, error)
	SyncWorkflowTools() error
	ExtensionProactiveRules() []proactive.ExtensionProactiveRule
	createKanbanFollowup(ctx context.Context, title string) (string, error)
	desktopApps() *apps.DesktopService
	expertLibrary() experts.Catalog
	maybeShowAmbientToast(deliveryID string, world proactive.WorldState, inQuiet bool)
	notifyPrefsStore() *notifyprefs.Store
	sessionStore() (*sessions.Store, error)

	AppStore() *apps.Store
	Kanban() *kanban.Store
	Memory() memory.Engine
	Scheduler() *scheduler.Store
	TaskHub() *taskhub.Hub
	WorkflowStore() *workflow.Store
	WorkflowExec() func(ctx context.Context, workflowID, input string) (string, error)
}

// proactiveRuntime exposes a Runtime as proactiveDeps: the embedded Runtime supplies the methods,
// the accessors below supply the stores.
type proactiveRuntime struct{ *Runtime }

var _ proactiveDeps = proactiveRuntime{}

func (p proactiveRuntime) AppStore() *apps.Store          { return p.appStore }
func (p proactiveRuntime) Kanban() *kanban.Store          { return p.kanban }
func (p proactiveRuntime) Memory() memory.Engine          { return p.mem }
func (p proactiveRuntime) Scheduler() *scheduler.Store    { return p.sched }
func (p proactiveRuntime) TaskHub() *taskhub.Hub          { return p.taskHub }
func (p proactiveRuntime) WorkflowStore() *workflow.Store { return p.wfStore }
func (p proactiveRuntime) WorkflowExec() func(ctx context.Context, workflowID, input string) (string, error) {
	return p.wfExec
}

// dep returns the bound runtime view and fails loudly when the Runtime was assembled without it.
func (h *proactiveHost) dep() proactiveDeps {
	if h.deps == nil {
		panic("bridge: proactive subsystem used before Runtime.bindProactive")
	}
	return h.deps
}

// bindProactive wires the proactive subsystem to this runtime and returns it.
func (rt *Runtime) bindProactive() *Runtime {
	rt.proactiveHost.deps = proactiveRuntime{rt}
	return rt
}
