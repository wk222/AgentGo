package bridge

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"agentgo/internal/applog"
	"agentgo/internal/projects"
	"agentgo/internal/taskhub"
)

// ErrProjectMismatch is why a turn or a background task is refused: it belongs
// to a project other than the one the workspace root is in. The front end can
// match on the prefix to offer "switch to that project".
var ErrProjectMismatch = errors.New("project_mismatch")

// ProjectInfo is one project as the UI sees it. Root is the normalized folder
// the project stands for; Name is only what to call it.
type ProjectInfo struct {
	ID           string `json:"id"`
	Root         string `json:"root"`
	Name         string `json:"name"`
	CreatedAt    int64  `json:"created_at"`
	LastOpenedAt int64  `json:"last_opened_at"`
}

// ProjectListReply is ListProjects' answer: every project this AgentGo knows,
// most recently opened first, and which one the workspace root is in now.
type ProjectListReply struct {
	ActiveID string        `json:"active_id"`
	Projects []ProjectInfo `json:"projects"`
}

// ListProjects lists the projects, read-only. Switching between them still goes
// through SetWorkspaceRoot; this only says what there is to switch to.
func (s *AppService) ListProjects() ProjectListReply {
	if s.rt == nil || s.rt.projects == nil {
		return ProjectListReply{Projects: []ProjectInfo{}}
	}
	list, err := s.rt.projects.List(context.Background())
	if err != nil {
		applog.Session("ListProjects err=%v", err)
		return ProjectListReply{Projects: []ProjectInfo{}}
	}
	out := make([]ProjectInfo, 0, len(list))
	for _, p := range list {
		out = append(out, projectInfo(p))
	}
	activeID, _ := s.rt.ActiveProject()
	return ProjectListReply{ActiveID: activeID, Projects: out}
}

func projectInfo(p projects.Project) ProjectInfo {
	return ProjectInfo{
		ID:           p.ID,
		Root:         p.Root,
		Name:         p.Name,
		CreatedAt:    p.CreatedAt,
		LastOpenedAt: p.LastOpenedAt,
	}
}

// AddProject registers a folder as a project and does not switch to it. The
// folder has to exist: a typo cannot become a project.
func (s *AppService) AddProject(path string) map[string]any {
	if s.rt == nil || s.rt.projects == nil {
		return map[string]any{"success": false, "error": "projects unavailable"}
	}
	p, err := s.rt.projects.EnsureForRoot(context.Background(), path, "")
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "project": projectInfo(p)}
}

// OpenProject switches the workspace to a project's root. A refused switch says
// who is holding the workspace, exactly as SetWorkspaceRoot does.
func (s *AppService) OpenProject(projectID string) map[string]any {
	if s.rt == nil || s.rt.projects == nil {
		return map[string]any{"success": false, "error": "projects unavailable"}
	}
	ctx := context.Background()
	p, err := s.rt.projects.Get(ctx, strings.TrimSpace(projectID))
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	info, err := s.rt.SetWorkspaceRoot(p.Root)
	if err != nil {
		return s.workspaceSwitchFailure(err)
	}
	// The switch marks the project as opened; report it as it is now.
	if fresh, gerr := s.rt.projects.Get(ctx, p.ID); gerr == nil {
		p = fresh
	}
	return map[string]any{"success": true, "project": projectInfo(p), "workspace": workspaceInfoMap(info)}
}

// RenameProject changes only what a project is called; its root, and so its
// identity, stays.
func (s *AppService) RenameProject(projectID, name string) map[string]any {
	if s.rt == nil || s.rt.projects == nil {
		return map[string]any{"success": false, "error": "projects unavailable"}
	}
	ctx := context.Background()
	id := strings.TrimSpace(projectID)
	if err := s.rt.projects.Rename(ctx, id, name); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	p, err := s.rt.projects.Get(ctx, id)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "project": projectInfo(p)}
}

// RemoveProject forgets a project. The active one cannot be removed: it is the
// folder the app is working in right now. Sessions and tasks keep the root
// snapshot they were bound with, so their history stays readable.
func (s *AppService) RemoveProject(projectID string) map[string]any {
	if s.rt == nil || s.rt.projects == nil {
		return map[string]any{"success": false, "error": "projects unavailable"}
	}
	id := strings.TrimSpace(projectID)
	if activeID, _ := s.rt.ActiveProject(); id != "" && id == activeID {
		return map[string]any{"success": false, "error": "当前项目不能移除：它就是现在打开的工作区"}
	}
	if err := s.rt.projects.Delete(context.Background(), id); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true}
}

// AssignSessionProject files a conversation that has no project under one. A
// conversation that already has a project keeps it: it was created in that
// folder, and this is for sorting out old ones, not for moving history.
func (s *AppService) AssignSessionProject(sessionID, projectID string) map[string]any {
	if s.rt == nil || s.rt.projects == nil {
		return map[string]any{"success": false, "error": "projects unavailable"}
	}
	st := s.rt.Sessions()
	if st == nil {
		return map[string]any{"success": false, "error": "sessions unavailable"}
	}
	ctx := context.Background()
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return map[string]any{"success": false, "error": "empty session_id"}
	}
	ref, err := st.Project(ctx, sid)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	if ref.ProjectID != "" {
		return map[string]any{"success": false, "error": "这条对话已经有项目了"}
	}
	p, err := s.rt.projects.Get(ctx, strings.TrimSpace(projectID))
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	if err := st.SetProject(ctx, sid, p.ID, p.Root); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{"success": true, "project": projectInfo(p)}
}

// projectNames maps project id -> display name for every known project, so a
// list can label its rows with one query instead of one per row. A project that
// was removed has no entry: the row keeps the root snapshot it was bound with,
// and the UI falls back to the path.
func (r *Runtime) projectNames(ctx context.Context) map[string]string {
	if r == nil || r.projects == nil {
		return nil
	}
	list, err := r.projects.List(ctx)
	if err != nil {
		return nil
	}
	out := make(map[string]string, len(list))
	for _, p := range list {
		out[p.ID] = p.Name
	}
	return out
}

// ensureActiveProjectLocked makes the current workspace root a project and
// remembers which one it is. The caller holds r.mu for writing.
//
// Boot applies the root in the workspace plugin without going through
// applyWorkspaceRoot, so this is also what registers the project the first time
// somebody asks for it.
func (r *Runtime) ensureActiveProjectLocked() {
	if r.projects == nil || r.workspace == "" {
		return
	}
	p, err := r.projects.EnsureForRoot(context.Background(), r.workspace, "")
	if err != nil {
		log.Printf("[projects] register %s: %v", r.workspace, err)
		return
	}
	r.activeProjectID = p.ID
	if r.taskHub != nil {
		r.taskHub.SetDefaultProject(p.ID, p.Root)
	}
}

// ensureSessionProjectActive refuses a turn whose conversation belongs to a
// project other than the one the workspace root is in. There is one workspace
// at a time, so running it here would work in the wrong folder. A conversation
// with no project (an old one, or one from a transport that does not bind) is
// let through: it has never said where it belongs.
func (r *Runtime) ensureSessionProjectActive(sessionID string) error {
	st := r.Sessions()
	if st == nil || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	ref, err := st.Project(context.Background(), sessionID)
	if err != nil || ref.ProjectRoot == "" {
		return nil
	}
	if sameWorkspacePath(ref.ProjectRoot, r.WorkspaceRoot()) {
		return nil
	}
	return fmt.Errorf("%w: this conversation belongs to %s; switch the workspace to it first",
		ErrProjectMismatch, ref.ProjectRoot)
}

// ensureTaskProjectActive is ensureSessionProjectActive for a background task.
func (r *Runtime) ensureTaskProjectActive(t taskhub.Task) error {
	if strings.TrimSpace(t.ProjectRoot) == "" || sameWorkspacePath(t.ProjectRoot, r.WorkspaceRoot()) {
		return nil
	}
	return fmt.Errorf("%w: this task belongs to %s; switch the workspace to it first",
		ErrProjectMismatch, t.ProjectRoot)
}

// resolveTurnProject decides which folder a turn is governed under.
//
// With no explicit workspace it keeps the original rule: a conversation bound
// to another project is refused until the app switches to it. An explicit
// workspace is the user choosing "run this in its project" for this turn; it
// must match the conversation's stored binding, so a request cannot point a
// conversation at an arbitrary folder. The returned root is empty when the
// middleware default (the active workspace) already applies.
func (r *Runtime) resolveTurnProject(sessionID, requested string, allowBound bool) (string, error) {
	requested = strings.TrimSpace(requested)
	st := r.Sessions()
	if st == nil || strings.TrimSpace(sessionID) == "" {
		if requested != "" && !sameWorkspacePath(requested, r.WorkspaceRoot()) {
			return "", fmt.Errorf("%w: no conversation is bound to %s", ErrProjectMismatch, requested)
		}
		return "", nil
	}
	ref, err := st.Project(context.Background(), sessionID)
	if err != nil {
		return "", nil
	}
	active := r.WorkspaceRoot()
	if requested != "" {
		if ref.ProjectRoot == "" || !sameWorkspacePath(requested, ref.ProjectRoot) {
			want := ref.ProjectRoot
			if want == "" {
				want = active
			}
			return "", fmt.Errorf("%w: this conversation belongs to %s, not %s", ErrProjectMismatch, want, requested)
		}
		if sameWorkspacePath(requested, active) {
			return "", nil
		}
		return ref.ProjectRoot, nil
	}
	if ref.ProjectRoot != "" && !sameWorkspacePath(ref.ProjectRoot, active) {
		if allowBound {
			return ref.ProjectRoot, nil
		}
		return "", fmt.Errorf("%w: this conversation belongs to %s; switch the workspace to it first or choose that project for that run",
			ErrProjectMismatch, ref.ProjectRoot)
	}
	return "", nil
}

// authorizeTaskProject returns the root a background task may run in. Manual
// starts were asked for by a person and may run in another known project;
// scheduled and event-driven kinds keep the active-workspace gate. When a
// manual task names a conversation, its project must agree with that
// conversation's binding.
func (r *Runtime) authorizeTaskProject(t taskhub.Task) (string, error) {
	root := strings.TrimSpace(t.ProjectRoot)
	if root == "" || sameWorkspacePath(root, r.WorkspaceRoot()) {
		return "", nil
	}
	if t.Kind != "manual" {
		return "", fmt.Errorf("%w: this task belongs to %s; switch the workspace to it first",
			ErrProjectMismatch, root)
	}
	known := false
	if r.projects != nil {
		if list, err := r.projects.List(context.Background()); err == nil {
			for _, p := range list {
				if sameWorkspacePath(p.Root, root) {
					known = true
					break
				}
			}
		}
	}
	if !known {
		return "", fmt.Errorf("%w: %s is not a known project", ErrProjectMismatch, root)
	}
	if sid := strings.TrimSpace(t.SessionID); sid != "" && r.Sessions() != nil {
		if ref, err := r.Sessions().Project(context.Background(), sid); err == nil && ref.ProjectRoot != "" &&
			!sameWorkspacePath(ref.ProjectRoot, root) {
			return "", fmt.Errorf("%w: task project %s does not match conversation project %s",
				ErrProjectMismatch, root, ref.ProjectRoot)
		}
	}
	return root, nil
}

// bindSessionToActiveProject files a session that has no project yet under the
// project the workspace root is in. A session that already has one keeps it: it
// was created in that folder, and a later delivery must not move its history.
func (r *Runtime) bindSessionToActiveProject(ctx context.Context, sessionID string) {
	st := r.Sessions()
	if st == nil {
		return
	}
	id, root := r.ActiveProject()
	if id == "" || root == "" {
		return
	}
	ref, err := st.Project(ctx, sessionID)
	if err != nil || ref.ProjectID != "" {
		return
	}
	if err := st.SetProject(ctx, sessionID, id, root); err != nil {
		log.Printf("[projects] bind session %s: %v", sessionID, err)
	}
}
