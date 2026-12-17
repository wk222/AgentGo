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
// rt.ObserveSteer and so on. deps must be bound (Runtime.bindHosts) before use.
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

// dep returns the bound runtime view and fails loudly when the Runtime was assembled without it.
func (h *proactiveHost) dep() proactiveDeps {
	if h.deps == nil {
		panic("bridge: proactive subsystem used before Runtime.bindHosts")
	}
	return h.deps
}
