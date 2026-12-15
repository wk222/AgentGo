package bridge

import (
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/sessions"
	"agentgo/internal/taskhub"
)

// A conversation shows the project it was filed under, so the running list can
// say which folder each piece of work belongs to.
func TestRunningWorkCarriesTheSessionsProject(t *testing.T) {
	w := buildRunningWork(runningWorkInputs{
		now:    workAt(100),
		runner: []agent.RunningSession{{SessionID: "A", StartedAt: workAt(10)}},
		titles: map[string]string{"A": "修登录"},
		projects: map[string]sessions.ProjectRef{
			"A": {ProjectID: "proj_a", ProjectRoot: `D:\code\alpha`},
		},
	})

	it := workItem(t, w, "session:A")
	if it.ProjectID != "proj_a" || it.ProjectRoot != `D:\code\alpha` {
		t.Fatalf("project = %q / %q", it.ProjectID, it.ProjectRoot)
	}
}

// A task carries its own project; where the session is filed elsewhere (or has
// no binding) the task's root is the one that says where the work actually runs.
func TestRunningWorkPrefersTheTasksOwnProject(t *testing.T) {
	w := buildRunningWork(runningWorkInputs{
		now: workAt(100),
		tasks: []taskhub.Task{{
			ID: "t1", Kind: "manual", SessionID: "A", Input: "整理日志", Status: taskhub.StatusRunning,
			ProjectID: "proj_task", ProjectRoot: `E:\work\beta`,
		}},
		titles: map[string]string{"A": "对话"},
		projects: map[string]sessions.ProjectRef{
			"A": {ProjectID: "proj_session", ProjectRoot: `D:\code\alpha`},
		},
	})

	it := workItem(t, w, "task:t1")
	if it.ProjectID != "proj_task" || it.ProjectRoot != `E:\work\beta` {
		t.Fatalf("task project was overwritten by the session: %+v", it)
	}
}

// Work with no project binding still lists, with empty project fields.
func TestRunningWorkWithoutAProjectIsUnfiled(t *testing.T) {
	w := buildRunningWork(runningWorkInputs{
		now:    workAt(100),
		runner: []agent.RunningSession{{SessionID: "legacy", StartedAt: workAt(10)}},
	})
	it := workItem(t, w, "session:legacy")
	if it.ProjectID != "" || it.ProjectRoot != "" {
		t.Fatalf("unexpected project: %+v", it)
	}
}
