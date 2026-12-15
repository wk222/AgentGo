package studio

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/checkpoint"
	"agentgo/internal/workflow"

	_ "modernc.org/sqlite"
)

// makeTestClip writes a short real mp4 with ffmpeg, or skips the test when ffmpeg is not installed.
func makeTestClip(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	p := filepath.Join(t.TempDir(), "clip.mp4")
	out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", "testsrc=duration=3:size=720x1280:rate=24",
		"-f", "lavfi", "-i", "sine=duration=3", "-shortest", "-pix_fmt", "yuv420p", p).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	return p
}

type flowEnv struct {
	db   *sql.DB
	cp   *checkpoint.SQLiteStore
	wf   *workflow.Store
	stop func()
}

// openFlow opens (or reopens) the SQLite file, the way a freshly started process would.
func openFlow(t *testing.T, dbPath string, d Deps) flowEnv {
	t.Helper()
	t.Setenv("AGENTGO_WORKFLOW_CHECKPOINT", "1")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	wf, err := workflow.NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := checkpoint.OpenSQLiteStore(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := wf.Save(SliceWorkflow()); err != nil {
		t.Fatal(err)
	}
	dispose, err := Register(d)
	if err != nil {
		t.Fatal(err)
	}
	return flowEnv{db: db, cp: cp, wf: wf, stop: func() { dispose(); _ = db.Close() }}
}

func (e flowEnv) rc(runID, input string) workflow.RunContext {
	return workflow.RunContext{
		Vars: workflow.NewVarBag(), RunID: runID, Input: input, CheckPointStore: e.cp,
		CheckPointID: workflow.CheckpointID(SliceWorkflowID, runID),
	}
}

func flowDeps(t *testing.T, c Config, p VideoProvider, v VisionAsker) Deps {
	return Deps{Cfg: c, Provider: p, Vision: v, Logf: t.Logf}
}

const passReply = `{"has_subtitle": false, "subtitle_text": "", "dog_count": 1, "all_paws_on_ground": true, "notes": "一只金黄垂耳狗正面站立"}`

// The whole slice through the real workflow engine, with a "restart" between the pause and the answer.
// What it proves: the run pauses at the human step, survives the process going away, resumes on the answer,
// and the clip is not made a second time.
func TestSliceSurvivesRestart(t *testing.T) {
	clip := makeTestClip(t)
	c := testCfg(t)
	dbPath := filepath.Join(c.Root, "wf.db")
	tk := newTicket(t)
	tk.DurationS = 3
	tk.ExpectDogs = 1
	ticket := toJSON(tk)

	// process 1: run until the human step
	p1 := &fakeProvider{clip: clip}
	env := openFlow(t, dbPath, flowDeps(t, c, p1, fakeVision{reply: passReply}))
	def, err := env.wf.Get(SliceWorkflowID)
	if err != nil {
		t.Fatal(err)
	}
	_, runErr := workflow.Execute(context.Background(), def, env.rc("run1", ticket))
	ie, ok := workflow.AsInterrupt(runErr)
	if !ok {
		t.Fatalf("expected the run to pause at ask_user, got: %v", runErr)
	}
	if p1.submits.Load() != 1 {
		t.Fatalf("process 1 submits = %d", p1.submits.Load())
	}
	env.stop() // the process goes away

	// process 2: nothing in memory survives except the files and the database
	p2 := &fakeProvider{clip: clip}
	env2 := openFlow(t, dbPath, flowDeps(t, c, p2, fakeVision{reply: passReply}))
	defer env2.stop()
	def2, err := env2.wf.Get(SliceWorkflowID)
	if err != nil {
		t.Fatal(err)
	}
	// the resuming host reads the run's original input from its run record (core.WorkflowRuntime.Resume does)
	out, err := workflow.ResumeExecute(context.Background(), def2, env2.rc("run1", ticket), ie.InterruptID, "approve")
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if !strings.Contains(out, "ingested") {
		t.Fatalf("output after approve: %s", out)
	}
	if p2.submits.Load() != 0 || p2.polls.Load() != 0 {
		t.Fatalf("resume must not touch the provider: submits=%d polls=%d", p2.submits.Load(), p2.polls.Load())
	}
	if _, err := os.Stat(filepath.Join(c.projectDir(tk.Project), "manifest.json")); err != nil {
		t.Fatalf("manifest missing: %v", err)
	}
	b, _ := os.ReadFile(c.SpendLedger)
	if n := strings.Count(string(b), `"status":"submitted"`); n != 1 {
		t.Fatalf("one submitted line expected in the ledger, got %d", n)
	}
}

func TestSliceHaltsOnSubtitleWithoutAskingAHuman(t *testing.T) {
	clip := makeTestClip(t)
	c := testCfg(t)
	tk := newTicket(t)
	tk.DurationS = 3
	bad := `{"has_subtitle": true, "subtitle_text": "我是大黄蜂", "dog_count": 1, "all_paws_on_ground": true}`
	env := openFlow(t, filepath.Join(c.Root, "wf.db"), flowDeps(t, c, &fakeProvider{clip: clip}, fakeVision{reply: bad}))
	defer env.stop()
	def, _ := env.wf.Get(SliceWorkflowID)
	_, err := workflow.Execute(context.Background(), def, env.rc("run-bad", toJSON(tk)))
	if err == nil {
		t.Fatal("a clip with a subtitle must stop the run")
	}
	if _, paused := workflow.AsInterrupt(err); paused {
		t.Fatalf("the run must stop, not ask a human: %v", err)
	}
	if !strings.Contains(err.Error(), "质检未通过") {
		t.Fatalf("error should explain itself: %v", err)
	}
}

func TestSlicePreflightStopsBeforeAnySpend(t *testing.T) {
	clip := makeTestClip(t)
	c := testCfg(t)
	tk := newTicket(t)
	tk.Prompt = "狗在说话" // no no-subtitle rule
	p := &fakeProvider{clip: clip}
	env := openFlow(t, filepath.Join(c.Root, "wf.db"), flowDeps(t, c, p, fakeVision{reply: passReply}))
	defer env.stop()
	def, _ := env.wf.Get(SliceWorkflowID)
	_, err := workflow.Execute(context.Background(), def, env.rc("run-pre", toJSON(tk)))
	if err == nil || !strings.Contains(err.Error(), "预检未通过") {
		t.Fatalf("expected a preflight failure, got: %v", err)
	}
	if p.submits.Load() != 0 {
		t.Fatal("preflight failure must not reach the provider")
	}
}
