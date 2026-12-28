package bridge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"

	"agentgo/internal/proactive"
	"agentgo/internal/skills"
	"agentgo/internal/tools"
	"agentgo/internal/workspace"
)

func (r *Runtime) WorkspaceInfo() WorkspaceInfo {
	if r == nil {
		return WorkspaceInfo{}
	}
	return buildWorkspaceInfo(r.WorkspaceRoot())
}

// ErrWorkspaceBusy is returned when a switch is refused because work bound to
// the current workspace is still in flight.
var ErrWorkspaceBusy = errors.New("workspace is busy")

// workspaceBinder rebinds one workspace-scoped resource (for example the code
// tools and their language servers) to root. A returned error aborts the
// switch and rolls the runtime back to the previous workspace.
type workspaceBinder func(root string) error

type workspaceBinderEntry struct {
	id int
	fn workspaceBinder
}

// binderRegistry holds the registered workspace binders in registration order.
type binderRegistry struct {
	mu      sync.Mutex
	entries []workspaceBinderEntry
	nextID  int
}

func (b *binderRegistry) add(fn workspaceBinder) (remove func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	id := b.nextID
	b.entries = append(b.entries, workspaceBinderEntry{id: id, fn: fn})
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		for i, e := range b.entries {
			if e.id == id {
				b.entries = append(b.entries[:i:i], b.entries[i+1:]...)
				return
			}
		}
	}
}

func (b *binderRegistry) snapshot() []workspaceBinderEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]workspaceBinderEntry(nil), b.entries...)
}

// AddWorkspaceBinder registers fn to run after every effective workspace
// change, in registration order. The returned func unregisters it.
func (r *Runtime) AddWorkspaceBinder(fn workspaceBinder) (remove func()) {
	return r.binders.add(fn)
}

func (r *Runtime) runWorkspaceBinders(root string) error {
	for _, e := range r.binders.snapshot() {
		if err := e.fn(root); err != nil {
			return err
		}
	}
	return nil
}

// workspaceBusyReason is empty when the workspace may be switched. Tools bind
// to the workspace of the run that started them, so a switch is refused while a
// run is in flight or waiting for an approval it will resume with.
//
// It names the holders, not just how many there are: the person reading "2 runs
// in progress" cannot act on it, while "conversation A, conversation B" is
// something the UI (and the agent) can jump to. Replit's busy outcome carries a
// holder id for the same reason.
func (r *Runtime) workspaceBusyReason() string {
	if n := r.agentRunner.ActiveRuns(); n > 0 {
		return fmt.Sprintf("%d run(s) in progress; stop them first%s", n, holderSuffix(r.busyRunHolders()))
	}
	if n := r.pending.Len(); n > 0 {
		return fmt.Sprintf("%d request(s) waiting for approval; resolve them first%s", n, holderSuffix(r.busyPendingHolders()))
	}
	return ""
}

// BusyHolders lists the sessions that block a workspace switch, so a caller can
// name them instead of guessing from the counts.
type BusyHolders struct {
	// Running are the sessions with a run in flight.
	Running []string `json:"running"`
	// Waiting are the sessions stopped at an approval or a question.
	Waiting []string `json:"waiting"`
}

// WorkspaceBusyHolders reports which sessions hold the workspace right now.
func (r *Runtime) WorkspaceBusyHolders() BusyHolders {
	return BusyHolders{Running: r.busyRunHolders(), Waiting: r.busyPendingHolders()}
}

func (r *Runtime) busyRunHolders() []string {
	if r.agentRunner == nil {
		return nil
	}
	runs := r.agentRunner.RunningSessions()
	out := make([]string, 0, len(runs))
	for _, run := range runs {
		if run.SessionID != "" {
			out = append(out, run.SessionID)
		}
	}
	return out
}

func (r *Runtime) busyPendingHolders() []string {
	if r.pending == nil {
		return nil
	}
	return r.pending.SessionIDs()
}

// holderSuffix renders ": a, b" for a non-empty holder list, "" otherwise.
func holderSuffix(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	const max = 3
	shown := ids
	if len(shown) > max {
		shown = shown[:max]
	}
	out := strings.Join(shown, ", ")
	if len(ids) > max {
		out += fmt.Sprintf(" and %d more", len(ids)-max)
	}
	return ": " + out
}

// sameWorkspacePath says whether two spellings name the same folder. A plain
// string comparison is not enough: the runtime holds the resolved root, while a
// caller may still pass a short Windows name, a symlink or another letter case,
// and treating those as a different workspace would restart tools, drop
// checkpoints and refuse the switch for no reason.
func sameWorkspacePath(a, b string) bool {
	return workspace.SamePath(a, b)
}

// SetWorkspaceRoot switches the workspace as one unit: refuse while busy,
// update every workspace-scoped component, then run the registered binders.
// If a binder fails the previous workspace is restored, so a failed switch
// leaves the old one fully usable instead of half-moved.
func (r *Runtime) SetWorkspaceRoot(path string) (WorkspaceInfo, error) {
	abs, err := normalizeWorkspaceRoot(path)
	if err != nil {
		return WorkspaceInfo{}, err
	}
	prev := r.WorkspaceRoot()
	changed := !sameWorkspacePath(prev, abs)
	if changed {
		if why := r.workspaceBusyReason(); why != "" {
			return WorkspaceInfo{}, fmt.Errorf("%w: %s", ErrWorkspaceBusy, why)
		}
	}
	if err := r.applyWorkspaceRoot(abs); err != nil {
		return WorkspaceInfo{}, err
	}
	if !changed {
		return buildWorkspaceInfo(abs), nil
	}
	if err := r.runWorkspaceBinders(abs); err != nil {
		if prev == "" {
			return WorkspaceInfo{}, fmt.Errorf("switch workspace to %s: %w", abs, err)
		}
		if rerr := r.applyWorkspaceRoot(prev); rerr != nil {
			return WorkspaceInfo{}, errors.Join(fmt.Errorf("switch workspace to %s: %w", abs, err), fmt.Errorf("restore %s: %w", prev, rerr))
		}
		if berr := r.runWorkspaceBinders(prev); berr != nil {
			log.Printf("[workspace] rebind after rollback to %s: %v", prev, berr)
		}
		return WorkspaceInfo{}, fmt.Errorf("switch workspace to %s failed, kept %s: %w", abs, prev, err)
	}
	if r.turnCheckpoints != nil {
		// Checkpoints belong to the workspace they were taken in; free them now
		// instead of leaving them to the budget. Re-applying the same folder
		// (the !changed return above) keeps them.
		r.turnCheckpoints.Clear()
	}
	return buildWorkspaceInfo(abs), nil
}

// newSkillLoader reads the skills of a workspace plus the user-level folders and any active extension packs.
func newSkillLoader(workspaceRoot, dataDir string, extraDirs ...string) *skills.Loader {
	l := skills.NewLoader(workspaceRoot)
	l.SetCredentialFile(filepath.Join(dataDir, skillCredentialsFile))
	l.SetUsageFile(filepath.Join(dataDir, skillUsageFile))
	l.SetSources(buildSkillSources(dataDir, extraDirs))
	l.Reload()
	return l
}

func buildSkillSources(dataDir string, extraDirs []string) []skills.Source {
	sources := skills.DefaultSources(dataDir)
	for _, dir := range extraDirs {
		if d := strings.TrimSpace(dir); d != "" {
			sources = append(sources, skills.Source{Scope: "extension", Dir: d})
		}
	}
	return sources
}

// SetExtensionDirs updates the extra skills & experts directories contributed by active Extension Packs
// and reloads the skill loader cleanly.
func (r *Runtime) SetExtensionDirs(skillDirs, expertDirs []string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.extraSkillDirs = append([]string(nil), skillDirs...)
	r.extraExpertDirs = append([]string(nil), expertDirs...)
	l := r.skillLoader
	dataDir := r.dataDir
	r.mu.Unlock()

	if l != nil {
		l.SetSources(buildSkillSources(dataDir, skillDirs))
		l.Reload()
	}
}

// SetExtensionProactiveRules updates dynamic discovery rules contributed by active Extension Packs.
func (r *Runtime) SetExtensionProactiveRules(rules []proactive.ExtensionProactiveRule) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.extraProactiveRules = append([]proactive.ExtensionProactiveRule(nil), rules...)
	r.mu.Unlock()
}

// ExtensionProactiveRules returns a copy of active extension-contributed proactive discovery rules.
func (r *Runtime) ExtensionProactiveRules() []proactive.ExtensionProactiveRule {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	out := append([]proactive.ExtensionProactiveRule(nil), r.extraProactiveRules...)
	r.mu.RUnlock()
	return out
}

// applyWorkspaceRoot updates the runtime-owned, workspace-scoped state.
func (r *Runtime) applyWorkspaceRoot(abs string) error {
	var err error
	wsMW := workspace.NewContextMiddleware(abs)
	r.mu.RLock()
	extraSkills := append([]string(nil), r.extraSkillDirs...)
	dataDir := r.dataDir
	r.mu.RUnlock()
	loader := newSkillLoader(abs, dataDir, extraSkills...)

	r.mu.Lock()
	r.workspace = abs
	r.wsMiddleware = wsMW
	r.skillLoader = loader
	// The root is a project: find it again or register it. A failure costs the
	// label, never the switch.
	r.ensureActiveProjectLocked()
	if r.agentPack != nil {
		r.agentPack.Workspace = abs
	}
	policy := r.buildGovernancePolicyAtLocked(abs)
	if r.toolReg != nil {
		if err := tools.RegisterWorkspaceBoundTools(r.toolReg, abs); err != nil {
			r.mu.Unlock()
			return err
		}
		_ = tools.RegisterActivateSkill(r.toolReg, loader)
		// Project-scoped MCP servers follow the project: handshakes take seconds,
		// so the swap runs off the workspace-switch path. ReloadProjectMCPServers
		// serializes itself against rapid successive switches.
		go tools.ReloadProjectMCPServers(context.Background(), r.toolReg, abs)
	}
	if r.agentRunner != nil {
		r.agentRunner.SetWorkspaceRoot(abs, wsMW, policy)
	}
	err = saveAppConfig(r.dataDir, r.llm, r.governanceCfg, WorkspaceConfig{Root: abs})
	r.mu.Unlock()
	if err != nil {
		return err
	}
	if r.workspaceReviews != nil {
		r.workspaceReviews.Clear()
	}
	return nil
}
