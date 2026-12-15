package bridge

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"agentgo/internal/agent"
	"agentgo/internal/sessions"
	"agentgo/internal/workspace"
)

func TestBootRegistersTheWorkspaceAsAProject(t *testing.T) {
	rt := boot(t)
	if rt.Projects() == nil {
		t.Fatal("the projects plugin did not start")
	}
	id, root := rt.ActiveProject()
	if id == "" || root == "" {
		t.Fatalf("active project = %q / %q, want both set", id, root)
	}
	if !workspace.SamePath(root, rt.WorkspaceRoot()) {
		t.Fatalf("active project root %q is not the workspace root %q", root, rt.WorkspaceRoot())
	}
	p, err := rt.Projects().Get(context.Background(), id)
	if err != nil {
		t.Fatalf("get active project: %v", err)
	}
	if !workspace.SamePath(p.Root, rt.WorkspaceRoot()) {
		t.Fatalf("stored root %q is not the workspace root %q", p.Root, rt.WorkspaceRoot())
	}

	reply := (&AppService{rt: rt}).ListProjects()
	if reply.ActiveID != id {
		t.Fatalf("ListProjects active_id = %q, want %q", reply.ActiveID, id)
	}
	if len(reply.Projects) != 1 || reply.Projects[0].ID != id || reply.Projects[0].Name == "" {
		t.Fatalf("ListProjects = %+v", reply)
	}
}

func TestNewSessionIsBoundToTheActiveProject(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}

	res := svc.NewSession("新对话")
	if res["success"] != true {
		t.Fatalf("NewSession = %+v", res)
	}
	id, _ := res["id"].(string)
	if id == "" {
		t.Fatalf("NewSession returned no id: %+v", res)
	}
	ref, err := rt.Sessions().Project(context.Background(), id)
	if err != nil {
		t.Fatalf("project of the new session: %v", err)
	}
	activeID, activeRoot := rt.ActiveProject()
	if ref.ProjectID != activeID || !workspace.SamePath(ref.ProjectRoot, activeRoot) {
		t.Fatalf("session project = %+v, want %q / %q", ref, activeID, activeRoot)
	}

	// Binding again is not a move: a session that already has a project keeps it.
	other := t.TempDir()
	if err := rt.Sessions().SetProject(context.Background(), id, "proj_other", other); err != nil {
		t.Fatalf("rebind: %v", err)
	}
	rt.bindSessionToActiveProject(context.Background(), id)
	if ref, _ = rt.Sessions().Project(context.Background(), id); ref.ProjectID != "proj_other" {
		t.Fatalf("an already bound session was moved to %+v", ref)
	}
}

func TestSwitchingTheWorkspaceSwitchesTheProject(t *testing.T) {
	rt := boot(t)
	first, firstRoot := rt.ActiveProject()
	if first == "" {
		t.Fatal("no project after boot")
	}

	dir := t.TempDir()
	if _, err := rt.SetWorkspaceRoot(dir); err != nil {
		t.Fatalf("switch workspace: %v", err)
	}
	second, root := rt.ActiveProject()
	if second == "" || second == first {
		t.Fatalf("project after the switch = %q (was %q)", second, first)
	}
	if !workspace.SamePath(root, dir) {
		t.Fatalf("root after the switch = %q, want %q", root, dir)
	}

	// Going back finds the first project again: the folder is the identity.
	if _, err := rt.SetWorkspaceRoot(firstRoot); err != nil {
		t.Fatalf("switch back: %v", err)
	}
	if back, _ := rt.ActiveProject(); back != first {
		t.Fatalf("project after switching back = %q, want %q", back, first)
	}
	reply := (&AppService{rt: rt}).ListProjects()
	if len(reply.Projects) != 2 {
		t.Fatalf("ListProjects has %d projects, want 2: %+v", len(reply.Projects), reply)
	}
}

// The sidebar groups conversations by project, so every row has to say which
// project it is in and what that project is called.
func TestListSessionsSaysWhichProjectEachSessionIsIn(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}
	ctx := context.Background()
	activeID, activeRoot := rt.ActiveProject()
	if activeID == "" {
		t.Fatal("no project after boot")
	}
	p, err := rt.Projects().Get(ctx, activeID)
	if err != nil {
		t.Fatal(err)
	}

	created := svc.NewSession("有项目的对话")
	boundID, _ := created["id"].(string)
	if boundID == "" {
		t.Fatalf("NewSession = %+v", created)
	}
	// A conversation from before projects existed: it must not claim one.
	old, err := rt.Sessions().Create(ctx, "老对话")
	if err != nil {
		t.Fatal(err)
	}

	rows := svc.ListSessions()
	rowOf := func(id string) map[string]any {
		t.Helper()
		for _, r := range rows {
			if r["id"] == id {
				return r
			}
		}
		t.Fatalf("ListSessions has no row for %s: %+v", id, rows)
		return nil
	}

	bound := rowOf(boundID)
	if bound["project_id"] != activeID {
		t.Fatalf("project_id = %v, want %q", bound["project_id"], activeID)
	}
	if root, _ := bound["project_root"].(string); !workspace.SamePath(root, activeRoot) {
		t.Fatalf("project_root = %v, want %q", bound["project_root"], activeRoot)
	}
	if bound["project_name"] != p.Name {
		t.Fatalf("project_name = %v, want %q", bound["project_name"], p.Name)
	}

	if legacy := rowOf(old.ID); legacy["project_id"] != nil || legacy["project_root"] != nil {
		t.Fatalf("an unbound session must not claim a project: %+v", legacy)
	}
}

// Running work gets its project from the conversation's binding, and its name
// from the projects that still exist.
func TestRunningWorkRowsCarryTheirProjectName(t *testing.T) {
	w := buildRunningWork(runningWorkInputs{
		now:          workAt(100),
		runner:       []agent.RunningSession{{SessionID: "A", StartedAt: workAt(10)}},
		projects:     map[string]sessions.ProjectRef{"A": {ProjectID: "proj_a", ProjectRoot: `D:\code\alpha`}},
		projectNames: map[string]string{"proj_a": "Alpha"},
	})
	a := workItem(t, w, "session:A")
	if a.ProjectID != "proj_a" || a.ProjectRoot != `D:\code\alpha` || a.ProjectName != "Alpha" {
		t.Fatalf("A = %+v", a)
	}

	// A project that was removed keeps the root snapshot and has no name.
	w = buildRunningWork(runningWorkInputs{
		now:      workAt(100),
		runner:   []agent.RunningSession{{SessionID: "B", StartedAt: workAt(10)}},
		projects: map[string]sessions.ProjectRef{"B": {ProjectID: "proj_gone", ProjectRoot: `E:\work\beta`}},
	})
	b := workItem(t, w, "session:B")
	if b.ProjectRoot != `E:\work\beta` || b.ProjectName != "" {
		t.Fatalf("B = %+v", b)
	}
}

// Adding only registers; opening switches; the active project cannot be removed.
func TestAddOpenRenameRemoveProject(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}
	ctx := context.Background()
	first, _ := rt.ActiveProject()
	if first == "" {
		t.Fatal("no project after boot")
	}
	dir := t.TempDir()

	added := svc.AddProject(dir)
	if added["success"] != true {
		t.Fatalf("AddProject = %+v", added)
	}
	p, _ := added["project"].(ProjectInfo)
	if p.ID == "" || p.ID == first {
		t.Fatalf("the new project = %+v (active is %q)", p, first)
	}
	if !workspace.SamePath(p.Root, dir) {
		t.Fatalf("project root = %q, want %q", p.Root, dir)
	}
	if id, _ := rt.ActiveProject(); id != first {
		t.Fatalf("AddProject must not switch, active project is now %q", id)
	}
	if res := svc.AddProject(filepath.Join(dir, "does-not-exist")); res["success"] != false {
		t.Fatalf("a folder that does not exist must not become a project: %+v", res)
	}

	opened := svc.OpenProject(p.ID)
	if opened["success"] != true {
		t.Fatalf("OpenProject = %+v", opened)
	}
	if !workspace.SamePath(rt.WorkspaceRoot(), dir) {
		t.Fatalf("workspace root = %q, want %q", rt.WorkspaceRoot(), dir)
	}
	if id, _ := rt.ActiveProject(); id != p.ID {
		t.Fatalf("active project after opening = %q, want %q", id, p.ID)
	}
	if ws, ok := opened["workspace"].(map[string]any); !ok || ws["success"] != true {
		t.Fatalf("OpenProject must report the workspace it switched to: %+v", opened)
	}

	renamed := svc.RenameProject(p.ID, "新名字")
	if renamed["success"] != true {
		t.Fatalf("RenameProject = %+v", renamed)
	}
	stored, err := rt.Projects().Get(ctx, p.ID)
	if err != nil || stored.Name != "新名字" {
		t.Fatalf("stored project = %+v (%v)", stored, err)
	}

	if res := svc.RemoveProject(p.ID); res["success"] != false {
		t.Fatalf("the active project must not be removable: %+v", res)
	}
	if res := svc.RemoveProject(first); res["success"] != true {
		t.Fatalf("RemoveProject = %+v", res)
	}
	if _, err := rt.Projects().Get(ctx, first); err == nil {
		t.Fatal("the removed project is still there")
	}
	if res := svc.OpenProject("proj_nope"); res["success"] != false {
		t.Fatalf("an unknown project must not open: %+v", res)
	}
}

// The walkthrough a person would do by hand, end to end through the IPC
// surface: two projects, a conversation in each, the grouping they produce, the
// gate between them, and the way back.
func TestTheProjectWalkthroughEndToEnd(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}
	a, b := t.TempDir(), t.TempDir()

	pa, _ := svc.AddProject(a)["project"].(ProjectInfo)
	pb, _ := svc.AddProject(b)["project"].(ProjectInfo)
	if pa.ID == "" || pb.ID == "" || pa.ID == pb.ID {
		t.Fatalf("two folders must be two projects: %+v / %+v", pa, pb)
	}

	// A conversation in each project.
	if res := svc.OpenProject(pa.ID); res["success"] != true {
		t.Fatalf("open A: %+v", res)
	}
	sa, _ := svc.NewSession("A 里的对话")["id"].(string)
	if res := svc.OpenProject(pb.ID); res["success"] != true {
		t.Fatalf("open B: %+v", res)
	}
	sb, _ := svc.NewSession("B 里的对话")["id"].(string)
	if sa == "" || sb == "" {
		t.Fatalf("sessions = %q / %q", sa, sb)
	}

	// The list is what the sidebar groups by: every row says which project it is in.
	filed := map[string]string{}
	for _, r := range svc.ListSessions() {
		if id, _ := r["id"].(string); id != "" {
			filed[id], _ = r["project_id"].(string)
		}
	}
	if filed[sa] != pa.ID || filed[sb] != pb.ID {
		t.Fatalf("conversations are not filed under their own projects: %v", filed)
	}

	// The gate: while B is open, a plain turn of A's conversation is refused.
	if err := rt.ensureSessionProjectActive(sa); err == nil || !errors.Is(err, ErrProjectMismatch) {
		t.Fatalf("A's conversation must be refused while B is open, got %v", err)
	}
	// Naming the conversation's own project for this run is allowed.
	if root, err := rt.resolveTurnProject(sa, pa.Root, false); err != nil || root == "" || !workspace.SamePath(root, a) {
		t.Fatalf("naming the conversation's own project must be allowed, got %q (%v)", root, err)
	}
	// Switching back is what makes a plain turn work again.
	if res := svc.OpenProject(pa.ID); res["success"] != true {
		t.Fatalf("back to A: %+v", res)
	}
	if err := rt.ensureSessionProjectActive(sa); err != nil {
		t.Fatalf("after switching back A's turn must pass: %v", err)
	}
	if err := rt.ensureSessionProjectActive(sb); err == nil {
		t.Fatal("B's conversation must be the refused one now")
	}
}

// Filing an old conversation under a project is a one-time sort-out: a
// conversation that already has one keeps it.
func TestAssignSessionProjectFilesOnlyUnboundSessions(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}
	ctx := context.Background()
	activeID, activeRoot := rt.ActiveProject()
	if activeID == "" {
		t.Fatal("no project after boot")
	}

	old, err := rt.Sessions().Create(ctx, "老对话")
	if err != nil {
		t.Fatal(err)
	}
	res := svc.AssignSessionProject(old.ID, activeID)
	if res["success"] != true {
		t.Fatalf("AssignSessionProject = %+v", res)
	}
	ref, err := rt.Sessions().Project(ctx, old.ID)
	if err != nil || ref.ProjectID != activeID || !workspace.SamePath(ref.ProjectRoot, activeRoot) {
		t.Fatalf("session project = %+v (%v), want %q / %q", ref, err, activeID, activeRoot)
	}

	if again := svc.AssignSessionProject(old.ID, activeID); again["success"] != false {
		t.Fatalf("a bound session must not be reassigned: %+v", again)
	}
	if res := svc.AssignSessionProject("", activeID); res["success"] != false {
		t.Fatalf("an empty session id must be refused: %+v", res)
	}
	if res := svc.AssignSessionProject("sess_nope", "proj_nope"); res["success"] != false {
		t.Fatalf("an unknown project must be refused: %+v", res)
	}
}
