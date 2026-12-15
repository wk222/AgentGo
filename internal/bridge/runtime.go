package bridge

import (
	"agentgo/internal/core"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agentgo/internal/admin"
	"agentgo/internal/agent"
	"agentgo/internal/agentpack"
	"agentgo/internal/apps"
	"agentgo/internal/capability"
	"agentgo/internal/checkpoint"
	"agentgo/internal/coderuntime"
	"agentgo/internal/engine"
	"agentgo/internal/extpack"
	"agentgo/internal/fastmodel"
	"agentgo/internal/gateway"
	"agentgo/internal/governance"
	"agentgo/internal/ideruntime"
	"agentgo/internal/kanban"
	"agentgo/internal/matrixcore"
	"agentgo/internal/memory"
	"agentgo/internal/notifyprefs"
	"agentgo/internal/plugin"
	"agentgo/internal/proactive"
	"agentgo/internal/projects"
	"agentgo/internal/scheduler"
	"agentgo/internal/sessions"
	"agentgo/internal/skills"
	"agentgo/internal/taskhub"
	"agentgo/internal/threadsub"
	"agentgo/internal/tools"
	"agentgo/internal/trigger"
	"agentgo/internal/userhooks"
	"agentgo/internal/workflow"
	"agentgo/internal/workspace"
)

type Runtime struct {
	engineRouter  *engine.Router      // runtime-owned; shared by all transports
	codetools     coderuntime.Toolbox // current workspace toolbox, published by its plugin
	mu            sync.RWMutex
	dataDir       string
	workspace     string
	llm           LLMConfig
	governanceCfg GovernanceConfig
	memStore      *memory.SQLiteStore
	mem           memory.Engine
	approvals     *governance.ApprovalQueue
	wsMiddleware  *workspace.ContextMiddleware
	sessions      *sessions.Store
	agentRunner   *agent.Runner
	toolReg       *tools.Registry
	capBus        *capability.Bus
	kanban        *kanban.Store
	pending       *core.PendingStore
	resuming      resumeTracker      // turns being carried on after an approval, for GetRunningWork
	turnGate      turnGate           // one turn at a time per conversation
	relay         core.ApprovalRelay // decisions on approvals, for surfaces waiting on another surface
	taskHub       *taskhub.Hub
	sched         *scheduler.Store
	// matrixKernel bounds and records capability-bus follow-ups. Built on first
	// use; nil means this runtime never wired it (tests, CLI).
	matrixKernel     *matrixcore.Kernel
	matrixKernelOnce sync.Once
	// fastModel is the cheap channel for small background tasks (memory
	// journal, distill, reflect, contradiction checks). Built on first use, and
	// its settings are read per call, so a model change takes effect at once.
	fastModelSvc  *fastmodel.Service
	fastModelOnce sync.Once
	// proactive collects the corrections this runtime already records and, in
	// shadow mode, turns repeats into candidates. Nil when the feature is off.
	proactive           *proactiveLoop
	proactiveOnce       sync.Once
	proactiveMu         sync.RWMutex
	onProactiveUpdated  func()
	lastDesktopActivity atomic.Int64
	proactiveForks      *workspace.ForkRegistry
	proactiveForksOnce  sync.Once
	worldEngine         *proactive.WorldEngine
	worldOnce           sync.Once
	userModel           *proactive.UserModelStore
	userModelOnce       sync.Once
	observerMu          sync.Mutex
	observerStop        context.CancelFunc
	observerRunning     atomic.Bool
	notifyPrefs         *notifyprefs.Store // when not to disturb the person, and which pushes they want
	notifyPrefsOnce     sync.Once
	schedRunner         *scheduler.Runner
	triggers            *trigger.Engine
	threads             *threadsub.Store                 // external thread keys → the session that follows them
	sessionMsgRate      rateWindow                       // limits session_message deliveries per sender and per pair
	convCreateRate      rateWindow                       // limits conversation_create per sender and overall
	userHooks           atomic.Pointer[userhooks.Engine] // empty when AGENTGO_USER_HOOKS=0 or the plugin is stopped; use hooksEngine()
	skillLoader         *skills.Loader
	extraSkillDirs      []string
	extraExpertDirs     []string
	extraProactiveRules []proactive.ExtensionProactiveRule
	extSvcMu            sync.RWMutex
	extSvcMgr           *extpack.ServiceManager
	extLLMPresets       []extpack.ResolvedLLMPreset
	wfStore             *workflow.Store
	cpStore             *checkpoint.SQLiteStore
	wfExec              func(ctx context.Context, workflowID, input string) (string, error)
	wfResume            func(ctx context.Context, workflowID, checkPointID, interruptID, resumeJSON string) (string, error)
	gatewaySrv          *gateway.Server
	gatewayBroker       *gateway.Broker
	distillScheduler    *memory.DistillScheduler
	appStore            *apps.Store
	// processApps is the service the process-apps plugin runs the agent's tools on. The desktop screen
	// uses the same one, so what a person starts there and what the agent starts are one set of programs.
	// Nil when the plugin is off or has not been applied yet.
	processApps      atomic.Pointer[apps.ProcessAppService]
	innerAppSessions map[string]innerAppSession
	previewPool      *apps.PreviewServerPool
	appsRoot         string
	adminRunner      *admin.AdminRunner
	interactStore    *tools.InteractionStore
	runTrack         *core.RunTracker
	agentPack        *agentpack.Engine
	workspaceReviews *workspaceReviewStore
	turnCheckpoints  *turnCheckpointStore // per-turn workspace checkpoints (workspace_checkpoint.go)
	supervisor       *ideruntime.ProcessSupervisor
	workspaceFS      *ideruntime.WorkspaceFS
	terminalSvc      *ideruntime.TerminalService
	searchSvc        *ideruntime.SearchService
	gitSvc           *ideruntime.GitService

	// projects records the folders this AgentGo works in; activeProjectID is the
	// project the workspace root belongs to. Both are set by applyWorkspaceRoot,
	// so they follow every switch.
	projects        *projects.Store
	activeProjectID string

	// host owns the runtime's services (see runtime_boot.go). Nil for a Runtime
	// assembled by hand in a test.
	host *plugin.Host
	// approvalGrants is what the person agreed to in this runtime: remembered
	// approvals, saved command rules, app facts, hooks. Nil reads the process-wide
	// set, which is what a hand-assembled runtime (tests) uses.
	approvalGrants *governance.Grants
	// Set by the runtime plugins and shared through the host.
	hybrid        *memory.HybridEngine
	dynStore      *tools.DynamicStore
	policy        governance.Policy
	workspaceHint string // workspace root from config.json, used when the env does not set one

	// resumeFn replaces the agent resume in tests; nil in production.
	resumeFn func(ctx context.Context, pr core.PendingRun, resume *governance.ResumePayload) (*agent.RunResult, error)

	bindMu       sync.Mutex // guards workspaceBinders (see workspace_runtime.go)
	wsBinders    []workspaceBinderEntry
	nextBinderID int
}

func (r *Runtime) Supervisor() *ideruntime.ProcessSupervisor    { return r.supervisor }
func (r *Runtime) WorkspaceFS() *ideruntime.WorkspaceFS         { return r.workspaceFS }
func (r *Runtime) TerminalService() *ideruntime.TerminalService { return r.terminalSvc }

func (r *Runtime) ensureExtServiceManager() *extpack.ServiceManager {
	r.extSvcMu.Lock()
	defer r.extSvcMu.Unlock()
	if r.extSvcMgr == nil {
		logDir := ""
		if r.dataDir != "" {
			logDir = filepath.Join(r.dataDir, "logs")
		}
		r.extSvcMgr = extpack.NewServiceManager(logDir)
	}
	return r.extSvcMgr
}

func (r *Runtime) SyncExtensionServices(svcs []extpack.ResolvedService) {
	if r == nil {
		return
	}
	if len(svcs) == 0 {
		r.StopExtensionServices()
		return
	}
	r.ensureExtServiceManager().Sync(svcs)
}

func (r *Runtime) ExtensionServiceStatuses() []extpack.ServiceStatus {
	if r == nil {
		return []extpack.ServiceStatus{}
	}
	r.extSvcMu.RLock()
	mgr := r.extSvcMgr
	r.extSvcMu.RUnlock()
	if mgr == nil {
		return []extpack.ServiceStatus{}
	}
	return mgr.Statuses()
}

func (r *Runtime) RestartExtensionService(packID, svcID string) (extpack.ServiceStatus, error) {
	if r == nil {
		return extpack.ServiceStatus{}, fmt.Errorf("runtime unavailable")
	}
	return r.ensureExtServiceManager().Restart(packID, svcID)
}

func (r *Runtime) EnsureExtensionServiceReady(ctx context.Context, packID, svcID string, timeout time.Duration) error {
	if r == nil {
		return nil
	}
	r.extSvcMu.RLock()
	mgr := r.extSvcMgr
	r.extSvcMu.RUnlock()
	if mgr == nil {
		return nil
	}
	return mgr.EnsureReady(ctx, packID, svcID, timeout)
}

func (r *Runtime) StopExtensionServices() {
	if r == nil {
		return
	}
	r.extSvcMu.RLock()
	mgr := r.extSvcMgr
	r.extSvcMu.RUnlock()
	if mgr != nil {
		mgr.StopAll()
	}
}

func (r *Runtime) SetExtensionLLMPresets(presets []extpack.ResolvedLLMPreset) {
	if r == nil {
		return
	}
	r.extSvcMu.Lock()
	r.extLLMPresets = append([]extpack.ResolvedLLMPreset(nil), presets...)
	r.extSvcMu.Unlock()
}

func (r *Runtime) ExtensionLLMPresets() []extpack.ResolvedLLMPreset {
	if r == nil {
		return nil
	}
	r.extSvcMu.RLock()
	out := append([]extpack.ResolvedLLMPreset(nil), r.extLLMPresets...)
	r.extSvcMu.RUnlock()
	return out
}
func (r *Runtime) SearchService() *ideruntime.SearchService { return r.searchSvc }
func (r *Runtime) GitService() *ideruntime.GitService       { return r.gitSvc }

func registerActivateSkillOnRegistry(r *tools.Registry, loader *skills.Loader) error {
	return tools.RegisterActivateSkill(r, loader)
}

// Run implements tools.WorkflowRunner.
func (r *Runtime) Run(ctx context.Context, workflowID, input string) (string, error) {
	return r.executeWorkflow(ctx, workflowID, input)
}

// SyncWorkflowTools rebuilds workflow-as-tool first-class tools.
func (r *Runtime) SyncWorkflowTools() error {
	if r.toolReg == nil || r.wfStore == nil {
		return nil
	}
	return tools.SyncAllWorkflowTools(r.toolReg, r.wfStore, r, r.workflowRunContextPtr)
}

func (r *Runtime) DataDir() string { return r.dataDir }

// CreateAdminDurableTask enqueues a multi-step admin goal (PersistentAdminRunner).
func (r *Runtime) CreateAdminDurableTask(ctx context.Context, goal string) (*admin.DurableTask, error) {
	if r.adminRunner == nil {
		return nil, fmt.Errorf("admin runner unavailable")
	}
	return r.adminRunner.EnqueueTask(ctx, goal)
}

// fastModel returns the process-wide fast-model channel, built on first use. It
// falls back to the chat model until a fast model of its own is configured, so
// callers can use it without checking whether one exists.
func (r *Runtime) fastModel() *fastmodel.Service {
	r.fastModelOnce.Do(func() {
		r.fastModelSvc = fastmodel.New(func() fastmodel.Settings {
			cfg := r.LLMConfig()
			return fastmodel.Resolve(fastmodel.MainModel{APIBase: cfg.APIBase, APIKey: cfg.APIKey, Model: cfg.Model})
		})
	})
	return r.fastModelSvc
}

// LLMConfig is the model configuration now in force. It asks the host's model
// service, so a replaced "model" plugin is honoured by every caller; a runtime
// without a host (tests) falls back to the configured value.
func (r *Runtime) LLMConfig() LLMConfig {
	if r.host != nil {
		if v, ok := r.host.Service(svcModel); ok {
			if m, ok := v.(ModelSource); ok {
				return m.LLM()
			}
		}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.llm
}

func (r *Runtime) SetLLMConfig(cfg LLMConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.llm = cfg
	return saveAppConfig(r.dataDir, cfg, r.governanceCfg, WorkspaceConfig{Root: r.workspace})
}

func (r *Runtime) GovernanceConfig() GovernanceConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.governanceCfg
}

func (r *Runtime) SetGovernanceControlMode(mode string) error {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode == "" {
		mode = "balanced"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.governanceCfg.ControlMode = mode
	policy := r.buildGovernancePolicyLocked()
	if r.agentRunner != nil {
		r.agentRunner.SetPolicy(policy)
	}
	return saveAppConfig(r.dataDir, r.llm, r.governanceCfg, WorkspaceConfig{Root: r.workspace})
}

// SetGovernanceSurfaces replaces the per-surface overrides. An empty map clears
// them, which restores "every surface follows ControlMode".
//
// An unknown surface name or mode is rejected rather than dropped: a typo that
// silently does nothing looks like the setting was applied.
func (r *Runtime) SetGovernanceSurfaces(surfaces map[string]string) error {
	clean := make(map[string]string, len(surfaces))
	for name, mode := range surfaces {
		s := governance.Surface(strings.TrimSpace(name))
		if !governance.ValidSurface(s) {
			return fmt.Errorf("unknown surface %q", name)
		}
		m := strings.TrimSpace(strings.ToLower(mode))
		if m != "" && m != "strict" && m != "balanced" && m != "open" {
			return fmt.Errorf("surface %q: unknown mode %q (strict, balanced or open)", name, mode)
		}
		if m != "" {
			clean[string(s)] = m
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(clean) == 0 {
		r.governanceCfg.Surfaces = nil
	} else {
		r.governanceCfg.Surfaces = clean
	}
	policy := r.buildGovernancePolicyLocked()
	if r.agentRunner != nil {
		r.agentRunner.SetPolicy(policy)
	}
	return saveAppConfig(r.dataDir, r.llm, r.governanceCfg, WorkspaceConfig{Root: r.workspace})
}

// buildGovernancePolicyLocked builds the policy the runtime should use right now,
// with the surface overrides applied. Every path that builds a policy goes through
// here, so a surface setting cannot be honoured in one place and forgotten in
// another. The caller holds r.mu.
func (r *Runtime) buildGovernancePolicyLocked() governance.Policy {
	return r.buildGovernancePolicyAtLocked(r.workspace)
}

// buildGovernancePolicyAtLocked is buildGovernancePolicyLocked for a workspace that
// is being switched to: applyWorkspaceRoot holds r.mu and has not stored the new
// root yet, so it passes the root explicitly. The caller holds r.mu.
func (r *Runtime) buildGovernancePolicyAtLocked(root string) governance.Policy {
	mode := strings.TrimSpace(r.governanceCfg.ControlMode)
	if mode == "" {
		mode = "balanced"
	}
	p := governance.BuildPolicy(mode, root)
	// The policy decides from the declarations of the tools this Runtime actually
	// loaded. Reading the process-wide set instead would let a plugin another
	// Runtime unloaded keep granting risk here, and hide this one's own edits.
	if r.toolReg != nil {
		p.Traits = r.toolReg.Declarations().Traits
	}
	p.Grants = r.grants()
	if len(r.governanceCfg.Surfaces) > 0 {
		p = p.WithSurfaces(r.governanceCfg.Surfaces)
	}
	return p
}

func (r *Runtime) GovernancePolicySnapshot() map[string]any {
	r.mu.RLock()
	ws := r.workspace
	p := r.buildGovernancePolicyLocked()
	r.mu.RUnlock()
	snap := p.Control.ToMap()
	snap["pipeline_stages"] = governance.BuildDefaultToolPolicyPipeline().Describe()
	snap["workspace_root"] = ws
	return snap
}

// PolicyAttestation compares the configured preset with what the policy actually
// enforces, for the settings page and the audit trail. A missing hold or block is
// the interesting case: the preset promised it and the runtime would not apply it.
func (r *Runtime) PolicyAttestation() governance.PolicyAttestation {
	r.mu.RLock()
	p := r.buildGovernancePolicyLocked()
	r.mu.RUnlock()
	return governance.AttestPolicy(p)
}

func (r *Runtime) Memory() memory.Engine { return r.mem }

func (r *Runtime) memoryPipeline() *memory.Pipeline {
	if r == nil {
		return nil
	}
	switch m := r.mem.(type) {
	case *memory.EnrichedEngine:
		return m.Pipeline()
	case *memory.HybridEngine:
		return m.Pipeline()
	case *memory.Pipeline:
		return m
	default:
		return nil
	}
}
func (r *Runtime) Approvals() *governance.ApprovalQueue              { return r.approvals }
func (r *Runtime) WorkspaceMiddleware() *workspace.ContextMiddleware { return r.wsMiddleware }
func (r *Runtime) Sessions() *sessions.Store                         { return r.sessions }
func (r *Runtime) AgentRunner() *agent.Runner                        { return r.agentRunner }
func (r *Runtime) CapabilityBus() *capability.Bus                    { return r.capBus }
func (r *Runtime) ToolRegistry() *tools.Registry                     { return r.toolReg }

// declarations is the set this Runtime's tools were declared in, looked up when
// asked: the plugin host exists before the tools plugin has built the registry.
func (r *Runtime) declarations() *tools.Declarations {
	if r == nil || r.toolReg == nil {
		return nil
	}
	return r.toolReg.Declarations()
}

// grants is what this Runtime's person has already agreed to. A runtime without
// its own set (tests, the CLI) shares the process-wide one.
func (r *Runtime) grants() *governance.Grants {
	if r == nil || r.approvalGrants == nil {
		return governance.DefaultGrants()
	}
	return r.approvalGrants
}
func (r *Runtime) WorkspaceRoot() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.workspace
}

func (r *Runtime) Projects() *projects.Store { return r.projects }

// ActiveProject returns the project the current workspace root belongs to, and
// that root. Both are empty until the workspace has been applied.
func (r *Runtime) ActiveProject() (id, root string) {
	r.mu.RLock()
	id, root = r.activeProjectID, r.workspace
	r.mu.RUnlock()
	if id != "" || root == "" || r.projects == nil {
		return id, root
	}
	// Boot applies the root without going through applyWorkspaceRoot, so the
	// first reader registers it.
	r.mu.Lock()
	r.ensureActiveProjectLocked()
	id, root = r.activeProjectID, r.workspace
	r.mu.Unlock()
	return id, root
}
func (r *Runtime) Kanban() *kanban.Store              { return r.kanban }
func (r *Runtime) A2UIStore() *tools.InteractionStore { return r.interactStore }

func (r *Runtime) syncAllCapabilities(ctx context.Context) {
	if r.capBus == nil {
		return
	}

	// 1. Sync static tools from Registry
	if r.toolReg != nil {
		var syncTools []capability.SyncToolDTO
		for _, t := range r.toolReg.GetAllTools() {
			info, err := t.Info(ctx)
			if err == nil && info != nil {
				syncTools = append(syncTools, capability.SyncToolDTO{
					Name:        info.Name,
					Description: info.Desc,
					Scope:       "agent",
					RiskLevel:   toolRiskLabel(r.declarations(), info.Name),
				})
			}
		}
		r.capBus.SyncTools(syncTools)
	}

	// 2. Sync workflows from Store
	if r.wfStore != nil {
		wfs, _ := r.wfStore.List()
		var syncWfs []capability.SyncWorkflowDTO
		for _, w := range wfs {
			syncWfs = append(syncWfs, capability.SyncWorkflowDTO{
				ID:          w.ID,
				Name:        w.Name,
				Description: w.Description,
			})
		}
		r.capBus.SyncWorkflows(syncWfs)
	}

	// 3. Sync inner apps from Store
	if r.appStore != nil {
		innerApps, _ := r.appStore.List(ctx, 100)
		var syncApps []capability.SyncAppDTO
		for _, app := range innerApps {
			syncApps = append(syncApps, capability.SyncAppDTO{
				ID:          app.ID,
				Name:        app.Name,
				Description: app.Description,
				Kind:        app.Kind,
			})
		}
		r.capBus.SyncApps(syncApps)
	}

	// 4. Sync sub-agents from SubagentRegistry
	if r.agentRunner != nil && r.agentRunner.SubagentRegistry() != nil {
		subagents, _ := r.agentRunner.SubagentRegistry().List(ctx, 100)
		var syncAgents []capability.SyncAgentDTO
		for _, sub := range subagents {
			syncAgents = append(syncAgents, capability.SyncAgentDTO{
				ID:           sub.ID,
				Name:         sub.Name,
				Role:         sub.Role,
				SystemPrompt: sub.SystemPrompt,
			})
		}
		r.capBus.SyncAgents(syncAgents)
	}
}
