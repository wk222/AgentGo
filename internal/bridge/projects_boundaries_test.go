package bridge

import (
	"context"
	"sync"
	"testing"

	"agentgo/internal/coderuntime"
	"agentgo/internal/engine"
	"agentgo/internal/workspace"
)

// stubToolbox is a toolbox with one tool that only counts its calls.
type stubToolbox struct{ tools []coderuntime.Tool }

func (s *stubToolbox) Tools() []coderuntime.Tool                       { return s.tools }
func (s *stubToolbox) LSPStates() map[string]coderuntime.LSPClientInfo { return nil }
func (s *stubToolbox) LSPDiagnostics(string) any                       { return nil }
func (s *stubToolbox) StartLSP(context.Context, string)                {}
func (s *stubToolbox) StopAllLSPs(context.Context)                     {}
func (s *stubToolbox) SetLSPEventListener(func(coderuntime.LSPEvent))  {}
func (s *stubToolbox) Close()                                          {}

// Checkpoints belong to the folder they were taken in: a project switch drops
// them, and a rollback cannot reach back across it.
func TestTurnCheckpointsDoNotSurviveAProjectSwitch(t *testing.T) {
	rt := boot(t)
	rt.turnCheckpoints = newTurnCheckpointStore()
	svc := &AppService{rt: rt}
	sid := "sess_switch"

	_, req := rt.beginTurnCheckpoint(context.Background(), engine.RunRequest{SessionID: sid, Input: "edit here"})
	id, _ := req.StartedExtra[startedCheckpoint].(string)
	if id == "" {
		t.Fatalf("the active turn got no checkpoint: %v", req.StartedExtra)
	}
	if n := len(svc.ListTurnCheckpoints(sid)["checkpoints"].([]workspace.CheckpointInfo)); n != 1 {
		t.Fatalf("the active project's turn is not listed (%d): %v", n, svc.ListTurnCheckpoints(sid))
	}

	if _, err := rt.SetWorkspaceRoot(t.TempDir()); err != nil {
		t.Fatalf("switch: %v", err)
	}
	if n := len(svc.ListTurnCheckpoints(sid)["checkpoints"].([]workspace.CheckpointInfo)); n != 0 {
		t.Fatalf("checkpoints of the old project survived the switch (%d)", n)
	}
	if res := svc.RollbackToTurn(sid, id); res["success"] == true {
		t.Fatalf("a rollback reached across the switch: %v", res)
	}
}

// Switching the workspace while everything else reads it: the readers must see
// a consistent root, and the project gates must answer from it.
func TestSwitchingTheWorkspaceUnderConcurrentReads(t *testing.T) {
	rt := boot(t)
	svc := &AppService{rt: rt}
	dirs := []string{t.TempDir(), t.TempDir()}
	sid := "sess_race"
	if err := rt.Sessions().SetProject(context.Background(), sid, "proj_x", dirs[0]); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = rt.WorkspaceRoot()
				_, _ = rt.ActiveProject()
				_ = rt.ensureSessionProjectActive(sid)
				_, _ = rt.resolveTurnProject(sid, "", false)
				_ = svc.ListProjects()
			}
		}()
	}
	for i := 0; i < 6; i++ {
		if _, err := rt.SetWorkspaceRoot(dirs[i%2]); err != nil {
			close(stop)
			wg.Wait()
			t.Fatalf("switch %d: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()
}
