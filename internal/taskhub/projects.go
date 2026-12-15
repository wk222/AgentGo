package taskhub

import (
	"strings"
	"sync"
)

// task_projects binds a background task to the project (internal/projects) it
// runs in. Both the id and the root are stored: the id groups tasks in the UI,
// the root is the snapshot that keeps a finished task readable after the
// project is renamed or removed. No foreign key, so a task row written by an
// older build still loads.
const taskProjectsSchema = `
CREATE TABLE IF NOT EXISTS task_projects (
  task_id      TEXT PRIMARY KEY,
  project_id   TEXT NOT NULL,
  project_root TEXT NOT NULL
);`

// taskColumnsWithProject is taskColumns plus the project binding, for the
// queries that join task_projects. The order matches what List and Get scan.
const taskColumnsWithProject = taskColumns + `, COALESCE(p.project_id,''), COALESCE(p.project_root,'')`

// projectState is how a task learns which project it belongs to. The hub knows
// nothing about sessions or projects itself: the bridge hands it a resolver and
// a default, and a task with neither simply carries no project.
type projectState struct {
	mu          sync.RWMutex
	resolver    func(sessionID string) (projectID, projectRoot string)
	defaultID   string
	defaultRoot string
}

// SetProjectResolver tells the hub how to find the project a session belongs
// to. It is consulted by Start for a task that was not given a project.
func (h *Hub) SetProjectResolver(fn func(sessionID string) (projectID, projectRoot string)) {
	h.projects.mu.Lock()
	h.projects.resolver = fn
	h.projects.mu.Unlock()
}

// SetDefaultProject sets the project a task gets when its session has none:
// the project the workspace root is in.
func (h *Hub) SetDefaultProject(projectID, projectRoot string) {
	h.projects.mu.Lock()
	h.projects.defaultID, h.projects.defaultRoot = strings.TrimSpace(projectID), strings.TrimSpace(projectRoot)
	h.projects.mu.Unlock()
}

// projectFor is the project a task in this session belongs to: the session's
// own, or the default when it has none.
func (h *Hub) projectFor(sessionID string) (string, string) {
	h.projects.mu.RLock()
	resolver, defID, defRoot := h.projects.resolver, h.projects.defaultID, h.projects.defaultRoot
	h.projects.mu.RUnlock()
	if resolver != nil {
		if id, root := resolver(sessionID); id != "" && root != "" {
			return id, root
		}
	}
	return defID, defRoot
}

// setTaskProject files a task under a project. An empty project leaves the task
// unbound, which is how every task written before this feature reads.
func (h *Hub) setTaskProject(taskID, projectID, projectRoot string) error {
	if projectID == "" || projectRoot == "" {
		return nil
	}
	_, err := h.db.Exec(`INSERT INTO task_projects (task_id, project_id, project_root) VALUES (?,?,?)
		ON CONFLICT(task_id) DO UPDATE SET project_id = excluded.project_id, project_root = excluded.project_root`,
		taskID, projectID, projectRoot)
	return err
}
