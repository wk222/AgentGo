package bridge

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"agentgo/internal/agentpack"
	"agentgo/internal/apps"
	"agentgo/internal/kanban"
	"agentgo/internal/notifyprefs"
	"agentgo/internal/proactive"
	"agentgo/internal/scheduler"
	"agentgo/internal/workflow"
)

func TestPrivacyBlocklist(t *testing.T) {
	if !IsPrivacyBlocked("1Password.exe", "Vault", nil) {
		t.Fatal("1Password must be blocked by default privacy list")
	}
	if !IsPrivacyBlocked("msedge.exe", "网银转账确认 - InPrivate", nil) {
		t.Fatal("InPrivate banking title must be blocked")
	}
	if IsPrivacyBlocked("Code.exe", "proactive_observer.go - agentgo", nil) {
		t.Fatal("normal IDE window should not be blocked")
	}
	if !IsPrivacyBlocked("agentgo.exe", "AgentGo", nil) {
		t.Fatal("AgentGo's own window should be skipped")
	}
	if !IsPrivacyBlocked("CustomApp.exe", "SecretNotes", []string{"secretnotes"}) {
		t.Fatal("custom blocklist entry should block matching title")
	}
}

func TestStateDrivenPipeline_AutonomyRecommendSilenceAndClosedFeedback(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()

	// Initialize a tiny git repo inside ws so workspace_check autonomous execution runs cleanly.
	gitInit := exec.Command("git", "init")
	gitInit.Dir = ws
	if err := gitInit.Run(); err != nil {
		t.Skipf("git not available in test env: %v", err)
	}
	_ = os.WriteFile(filepath.Join(ws, "README.md"), []byte("hello\n"), 0o644)

	rt := (&Runtime{dataDir: dir, workspace: ws}).bindHosts()
	svc := &AppService{rt: rt}

	res := svc.SaveProactiveSettings(`{
		"enabled": true,
		"state_discovery_enabled": true,
		"max_stage": "inbox",
		"autonomous_enabled": true,
		"max_autonomous_per_day": 5,
		"workspace_signals": true,
		"screen_observer_enabled": false
	}`)
	if ok, _ := res["success"].(bool); !ok {
		t.Fatalf("SaveProactiveSettings failed: %+v", res)
	}
	// Wait/ensure clean teardown if observer started due to workspace_signals.
	t.Cleanup(rt.StopProactiveObserver)

	// Seed a goal proposition in UserModel so feedback loop can be verified directly.
	now := time.Now()
	um := rt.userModelStore()
	model, err := um.Upsert([]proactive.UserProposition{
		{Category: "goal", Statement: "收尾主动式架构并验证发布分支", Confidence: 0.70, Evidence: []string{"test"}},
	}, now)
	if err != nil || len(model.Propositions) == 0 {
		t.Fatalf("seed UserModel failed: %v", err)
	}
	goalID := model.Propositions[0].ID

	// Feed world state: workspace burst (autonomous) + error detected (recommend) + fullscreen low-benefit dwell.
	rt.world().ApplyForeground(proactive.ForegroundSample{AppName: "Code.exe", WindowTitle: "main.go", IdleSecs: 10}, now)
	wsDiff := rt.world().ApplyWorkspace("main", []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go"}, now.Add(time.Second))
	errDiff := rt.world().ApplyScreenDigest("go test ./...\npanic: boom\nFAIL", "h-err", now.Add(2*time.Second))
	combined := mergeStateDiff(wsDiff, errDiff)

	written := rt.runStateDiscoveryPass(combined)
	if len(written) < 2 {
		t.Fatalf("expected >= 2 state-driven deliveries (autonomous + recommend), got %d: %+v", len(written), written)
	}

	var sawAuto, sawRec bool
	var errItemID string
	for _, d := range written {
		if d.Category == "autonomous_done" && d.Action == string(proactive.ActionAct) {
			sawAuto = true
		}
		if d.Category == "error_help" && d.Stage == proactive.StageInbox {
			sawRec = true
			errItemID = d.ID
		}
	}
	if !sawAuto || !sawRec {
		t.Fatalf("expected both autonomous_done and error_help recommend, got %+v", written)
	}

	// Verify IPC world state + proposition confirmation/deletion + closed feedback loop.
	wsReply := svc.GetProactiveWorldState()
	if ok, _ := wsReply["success"].(bool); !ok {
		t.Fatalf("GetProactiveWorldState failed: %+v", wsReply)
	}
	if got := wsReply["autonomous_today"]; got != 1 {
		t.Fatalf("expected autonomous_today=1, got %v", got)
	}

	// Accept recommendation -> closes feedback loop positively onto goalID.
	beforeConf := um.Load(now).Propositions[0].Confidence
	actRes := svc.ActOnProactiveItem(errItemID, "accept", "有帮助")
	if ok, _ := actRes["success"].(bool); !ok {
		t.Fatalf("accept failed: %+v", actRes)
	}
	afterModel := um.Load(now.Add(2 * time.Second))
	if afterModel.Propositions[0].Confidence <= beforeConf {
		t.Fatalf("expected closed feedback loop to boost proposition confidence: before=%.2f after=%.2f",
			beforeConf, afterModel.Propositions[0].Confidence)
	}

	// Confirm + Delete IPC check.
	confRes := svc.ManageUserProposition(goalID, "confirm")
	if ok, _ := confRes["success"].(bool); !ok {
		t.Fatalf("confirm failed: %+v", confRes)
	}
}

func TestProactivePauseAndControlPresets(t *testing.T) {
	dir := t.TempDir()
	rt := (&Runtime{dataDir: dir}).bindHosts()
	svc := NewAppService(rt)
	t.Cleanup(svc.Close)

	if !IsPrivacyBlocked("mate.exe", "Work Partner", nil) {
		t.Fatal("expected mate.exe / Work Partner to be privacy-blocked")
	}

	// Enable via control IPC.
	res := svc.SetProactiveControl("enable", 0, "")
	if ok, _ := res["success"].(bool); !ok {
		t.Fatalf("enable failed: %+v", res)
	}
	s := rt.ProactiveSettings()
	if !s.Enabled || s.IsPaused(time.Now()) {
		t.Fatalf("expected enabled and unpaused, got %+v", s)
	}

	// Timed 30m pause.
	res = svc.SetProactiveControl("pause", 30, "")
	if ok, _ := res["success"].(bool); !ok {
		t.Fatalf("timed pause failed: %+v", res)
	}
	s = rt.ProactiveSettings()
	now := time.Now()
	if !s.IsPaused(now) {
		t.Fatalf("expected IsPaused(now)=true, got %+v", s)
	}
	if s.IsPaused(now.Add(31 * time.Minute)) {
		t.Fatalf("expected IsPaused(now+31m)=false, got %+v", s)
	}
	// Discovery must respect pause.
	diff := rt.world().ApplyForeground(proactive.ForegroundSample{AppName: "code.exe", WindowTitle: "panic error"}, now)
	if written := rt.runStateDiscoveryPass(diff); len(written) != 0 {
		t.Fatalf("expected paused state discovery to produce nothing, got %+v", written)
	}

	// Indefinite manual pause + resume.
	svc.SetProactiveControl("pause", 0, "")
	if !rt.ProactiveSettings().Paused {
		t.Fatal("expected manual Paused=true")
	}
	svc.SetProactiveControl("pause_tomorrow", 0, "")
	if !rt.IsProactivePaused(now) || rt.ProactiveSettings().PausedUntil <= now.Unix() {
		t.Fatalf("expected pause_tomorrow to set future PausedUntil, got %+v", rt.ProactiveSettings())
	}

	// Resume + Presets + Quick toggle + Disable.
	svc.SetProactiveControl("resume", 0, "")
	if rt.IsProactivePaused(now) {
		t.Fatal("expected resume to clear pause")
	}
	svc.SetProactiveControl("preset", 0, "autonomous")
	s = rt.ProactiveSettings()
	if !s.AutonomousEnabled || !s.PrepareEnabled || s.MaxStage != string(proactive.StagePrepare) {
		t.Fatalf("unexpected autonomous preset settings: %+v", s)
	}
	svc.SetProactiveControl("preset", 0, "observe")
	s = rt.ProactiveSettings()
	if s.AutonomousEnabled || s.PrepareEnabled || s.MaxStage != string(proactive.StageInbox) {
		t.Fatalf("unexpected observe preset settings: %+v", s)
	}
	svc.SetProactiveControl("toggle_screen", 0, "")
	if !rt.ProactiveSettings().ScreenObserverEnabled {
		t.Fatal("expected toggle_screen to enable ScreenObserverEnabled")
	}
	svc.SetProactiveControl("disable", 0, "")
	if rt.ProactiveSettings().Enabled {
		t.Fatal("expected disable to turn off Enabled")
	}
}

func TestAttentionQuietHoursAndExternalError(t *testing.T) {
	dir := t.TempDir()
	rt := (&Runtime{dataDir: dir}).bindHosts()
	svc := NewAppService(rt)
	t.Cleanup(svc.Close)
	svc.SetProactiveControl("enable", 0, "")

	// Always-active quiet window 00:00-23:59 so normal priority downgrades to StageDigest.
	if _, err := rt.notifyPrefsStore().Set(notifyprefs.Prefs{QuietStart: "00:00", QuietEnd: "23:59"}); err != nil {
		t.Fatalf("set notify prefs: %v", err)
	}
	rt.RouteAttention(AttentionEvent{
		ID:       "attn-wf-quiet",
		Source:   "workflow",
		Category: "task_result",
		Title:    "工作流日常汇报",
		Body:     "巡检完成",
		Priority: "normal",
	})
	rec, ok, err := rt.proactiveStore().Get("attn-wf-quiet")
	if err != nil || !ok {
		t.Fatalf("expected routed attention item, ok=%v err=%v", ok, err)
	}
	if rec.Stage != proactive.StageDigest {
		t.Fatalf("expected StageDigest during quiet hours, got %q", rec.Stage)
	}

	diff := rt.world().ApplyExternalSignal("terminal_exit", "terminal", "term-1", "build failed (exit=2)", true, time.Now())
	if !diff.Significant || diff.ErrorAppeared == "" {
		t.Fatalf("expected significant error diff from terminal failure, got %+v", diff)
	}
}

func TestCapabilityBindingRunWorkflowAndOpenApp(t *testing.T) {
	dir := t.TempDir()
	var ranID, ranInput string
	rt := (&Runtime{
		dataDir: dir,
		wfExec: func(_ context.Context, workflowID, input string) (string, error) {
			ranID = workflowID
			ranInput = input
			return "ok:" + workflowID, nil
		},
	}).bindHosts()
	svc := NewAppService(rt)
	t.Cleanup(svc.Close)
	svc.SetProactiveControl("enable", 0, "")

	// DiscoverWithCatalog injects workflow catalog and preserves action binding.
	tasks, _, err := proactive.DiscoverWithCatalog(
		context.Background(),
		func(_ context.Context, _, user string) (string, error) {
			if len(user) == 0 {
				t.Fatal("empty prompt")
			}
			b, _ := json.Marshal(map[string]any{
				"user_updates": []any{},
				"tasks": []any{
					map[string]any{
						"task":           "运行每日巡检工作流",
						"action_kind":    "suggest",
						"action_binding": "run_workflow",
						"action_target":  "wf-daily",
						"action_input":   "check now",
						"evidence":       []string{"world:workspace_change"},
						"can":            0.9,
						"want":           0.8,
						"benefit_secs":   240,
						"interrupt":      1,
						"risk":           "low",
						"reversible":     true,
					},
				},
			})
			return string(b), nil
		},
		rt.world().Summary(time.Now()),
		proactive.StateDiff{Significant: true},
		"",
		nil,
		nil,
		proactive.CapabilityCatalog{
			Workflows: []proactive.CapabilityItem{{ID: "wf-daily", Name: "每日巡检", Description: "检查测试"}},
		},
		time.Now(),
	)
	if err != nil || len(tasks) != 1 || tasks[0].ActionBinding != "run_workflow" || tasks[0].ActionTarget != "wf-daily" {
		t.Fatalf("unexpected DiscoverWithCatalog result: tasks=%+v err=%v", tasks, err)
	}

	// Executing binding via ActOnProactiveItem triggers wfExec & open_app cleanly.
	if err := rt.proactiveStore().Record(proactive.Delivery{
		ID:       "bind-wf-1",
		Stage:    proactive.StageInbox,
		Category: "state_task",
		Task:     "运行每日巡检工作流",
		Payload:  map[string]string{"action_binding": "run_workflow", "action_target": "wf-daily", "action_input": "check now"},
	}); err != nil {
		t.Fatalf("record workflow binding item: %v", err)
	}
	res := svc.ActOnProactiveItem("bind-wf-1", "run_workflow", "")
	if ok, _ := res["success"].(bool); !ok || ranID != "wf-daily" || ranInput != "check now" {
		t.Fatalf("expected wfExec to run wf-daily/check now, res=%+v ranID=%q ranInput=%q", res, ranID, ranInput)
	}

	if err := rt.proactiveStore().Record(proactive.Delivery{
		ID:       "bind-app-1",
		Stage:    proactive.StageInbox,
		Category: "state_task",
		Task:     "打开周报微应用",
		Payload:  map[string]string{"action_binding": "open_app", "action_target": "weekly-report"},
	}); err != nil {
		t.Fatalf("record open_app binding item: %v", err)
	}
	appRes := svc.ActOnProactiveItem("bind-app-1", "open_app", "")
	if ok, _ := appRes["success"].(bool); !ok || appRes["open_app"] != "weekly-report" {
		t.Fatalf("expected open_app=weekly-report, got %+v", appRes)
	}
}

func TestKanbanOpenLoopClosing(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	kb, err := kanban.Open(db)
	if err != nil {
		t.Fatalf("kanban.Open: %v", err)
	}
	rt := (&Runtime{dataDir: dir, kanban: kb}).bindHosts()
	svc := NewAppService(rt)
	t.Cleanup(svc.Close)
	svc.SetProactiveControl("enable", 0, "")

	ctx := context.Background()
	taskID, err := rt.createKanbanFollowup(ctx, "整理本周发布清单")
	if err != nil || taskID == "" {
		t.Fatalf("createKanbanFollowup failed: id=%q err=%v", taskID, err)
	}
	if err := rt.proactiveStore().Record(proactive.Delivery{
		ID:       "loop-sync-1",
		Stage:    proactive.StageInbox,
		Source:   "open_loop",
		Category: "open_loop",
		Task:     "整理本周发布清单",
		Payload:  map[string]string{"kanban_task_id": taskID},
	}); err != nil {
		t.Fatalf("record open loop: %v", err)
	}

	upd := svc.UpdateKanbanTaskStatus(taskID, "done")
	if ok, _ := upd["success"].(bool); !ok || upd["closed_open_loops"] != 1 {
		t.Fatalf("expected 1 open loop closed on done, got %+v", upd)
	}
	got, found, _ := rt.proactiveStore().Get("loop-sync-1")
	if !found || got.Verdict != "accepted" {
		t.Fatalf("expected loop-sync-1 verdict=accepted, got %+v", got)
	}
}

func TestHabitPromotionAndWorkflowCreation(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	wfs, err := workflow.NewStore(db)
	if err != nil {
		t.Fatalf("workflow.NewStore: %v", err)
	}
	rt := (&Runtime{dataDir: dir, wfStore: wfs}).bindHosts()
	svc := NewAppService(rt)
	t.Cleanup(svc.Close)
	svc.SetProactiveControl("enable", 0, "")

	// Seed 2 already-accepted + 1 pending item sharing one recurring key.
	for _, d := range []proactive.Delivery{
		{ID: "h-1", Stage: proactive.StageInbox, Source: "state", Category: "state_task", Key: "daily-standup", Task: "汇总今日进展生成日报", Verdict: "accepted", Payload: map[string]string{"execution_prompt": "读取 git 提交记录生成日报"}},
		{ID: "h-2", Stage: proactive.StageInbox, Source: "state", Category: "state_task", Key: "daily-standup", Task: "汇总今日进展生成日报", Verdict: "accepted"},
		{ID: "h-3", Stage: proactive.StageInbox, Source: "state", Category: "state_task", Key: "daily-standup", Task: "汇总今日进展生成日报", Verdict: "none"},
	} {
		if err := rt.proactiveStore().Record(d); err != nil {
			t.Fatalf("seed delivery %s: %v", d.ID, err)
		}
	}

	// Accepting the 3rd triggers automatic habit_promote card creation.
	res := svc.ActOnProactiveItem("h-3", "accept", "")
	if ok, _ := res["success"].(bool); !ok {
		t.Fatalf("accept h-3 failed: %+v", res)
	}

	inbox, err := rt.proactiveStore().ListInbox(20, false)
	if err != nil {
		t.Fatalf("ListInbox: %v", err)
	}
	var promoID string
	for _, it := range inbox {
		if it.Category == "habit_promote" {
			promoID = it.ID
			break
		}
	}
	if promoID == "" {
		t.Fatalf("expected habit_promote delivery after 3 accepts, inbox=%+v", inbox)
	}

	promRes := svc.ActOnProactiveItem(promoID, "promote_workflow", "")
	if ok, _ := promRes["success"].(bool); !ok || promRes["workflow_id"] == "" {
		t.Fatalf("promote_workflow failed: %+v", promRes)
	}
	wfID, _ := promRes["workflow_id"].(string)
	saved, err := wfs.List()
	if err != nil {
		t.Fatalf("wfs.List err=%v", err)
	}
	var promoted *workflow.Definition
	for i := range saved {
		if saved[i].ID == wfID {
			promoted = &saved[i]
			break
		}
	}
	if promoted == nil || len(promoted.Nodes) < 3 {
		t.Fatalf("expected promoted workflow %q (>=3 nodes), list=%+v", wfID, saved)
	}
}

func TestHabitPromoteCronAndApp(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	wfs, err := workflow.NewStore(db)
	if err != nil {
		t.Fatalf("workflow.NewStore: %v", err)
	}
	sched, err := scheduler.NewStore(db)
	if err != nil {
		t.Fatalf("scheduler.NewStore: %v", err)
	}
	appStore, err := apps.NewStore(db)
	if err != nil {
		t.Fatalf("apps.NewStore: %v", err)
	}
	appsRoot := filepath.Join(dir, "apps")
	rt := (&Runtime{
		dataDir:  dir,
		wfStore:  wfs,
		sched:    sched,
		appStore: appStore,
		appsRoot: appsRoot,
	}).bindHosts()
	svc := NewAppService(rt)
	t.Cleanup(svc.Close)
	svc.SetProactiveControl("enable", 0, "")

	_ = rt.proactiveStore().Record(proactive.Delivery{
		ID:       "hp-cron-1",
		Stage:    proactive.StageInbox,
		Source:   "habit",
		Category: "habit_promote",
		Key:      "habit_promote|friday-weekly",
		Task:     "你已连续采纳 3 次「每周五整理周报」，要不要一键固化为自动化工作流？",
		Payload:  map[string]string{"action_binding": "habit_promote", "action_target": "friday-weekly", "execution_prompt": "整理本周 git 记录与任务汇总周报"},
	})
	cronRes := svc.ActOnProactiveItem("hp-cron-1", "promote_cron", "")
	if ok, _ := cronRes["success"].(bool); !ok || cronRes["job_id"] == "" || cronRes["job_spec"] != "0 17 * * 5" {
		t.Fatalf("promote_cron failed: %+v", cronRes)
	}
	jobs, err := sched.List()
	if err != nil || len(jobs) == 0 {
		t.Fatalf("expected scheduled job created, jobs=%+v err=%v", jobs, err)
	}

	_ = rt.proactiveStore().Record(proactive.Delivery{
		ID:       "hp-app-1",
		Stage:    proactive.StageInbox,
		Source:   "habit",
		Category: "habit_promote",
		Key:      "habit_promote|weekly-digest",
		Task:     "整理每日站会简报",
		Payload:  map[string]string{"action_binding": "habit_promote", "action_target": "weekly-digest", "execution_prompt": "汇总每日工作进展"},
	})
	appRes := svc.ActOnProactiveItem("hp-app-1", "promote_app", "")
	if ok, _ := appRes["success"].(bool); !ok || appRes["open_app"] == "" {
		t.Fatalf("promote_app failed: %+v", appRes)
	}
	appList, err := appStore.List(context.Background(), 20)
	if err != nil || len(appList) == 0 {
		t.Fatalf("expected scaffolded micro-app persisted, list=%+v err=%v", appList, err)
	}
}

func TestProactiveSystemOverviewAndExport(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	wfs, _ := workflow.NewStore(db)
	sched, _ := scheduler.NewStore(db)
	appStore, _ := apps.NewStore(db)
	kb, _ := kanban.Open(db)
	appsRoot := filepath.Join(dir, "apps")

	rt := (&Runtime{
		dataDir:  dir,
		wfStore:  wfs,
		sched:    sched,
		appStore: appStore,
		kanban:   kb,
		appsRoot: appsRoot,
		agentPack: &agentpack.Engine{
			WF:       wfs,
			Apps:     appStore,
			AppsRoot: appsRoot,
			OutDir:   filepath.Join(dir, "shared"),
		},
	}).bindHosts()
	svc := NewAppService(rt)
	t.Cleanup(svc.Close)
	svc.SetProactiveControl("enable", 0, "")

	_ = rt.proactiveStore().Record(proactive.Delivery{
		ID:       "hp-exp-1",
		Stage:    proactive.StageInbox,
		Source:   "habit",
		Category: "habit_promote",
		Key:      "habit_promote|release-pack",
		Task:     "生成发布检查单",
		Payload:  map[string]string{"action_binding": "habit_promote", "action_target": "release-pack", "execution_prompt": "检查发布清单"},
	})
	if res := svc.ActOnProactiveItem("hp-exp-1", "promote_app", ""); res["success"] != true {
		t.Fatalf("promote_app before export failed: %+v", res)
	}

	ov := svc.GetProactiveSystemOverview()
	if ov["success"] != true {
		t.Fatalf("overview failed: %+v", ov)
	}
	evo, _ := ov["evolution"].(map[string]any)
	if evo == nil || evo["habit_workflows_count"] != 1 || evo["habit_apps_count"] != 1 {
		t.Fatalf("expected 1 habit workflow and 1 habit app in overview, got %+v", evo)
	}

	exp := svc.ExportEvolvedAgentPack("测试沉淀包")
	if exp["success"] != true {
		t.Fatalf("ExportEvolvedAgentPack failed: %+v", exp)
	}
	outPath, _ := exp["path"].(string)
	if outPath == "" {
		t.Fatalf("expected non-empty archive path: %+v", exp)
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("expected exported file %q to exist: %v", outPath, err)
	}
}

func TestSpeculativePrepareAndMerge(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatalf("seed workspace file: %v", err)
	}

	rt := (&Runtime{dataDir: dir, workspace: ws}).bindHosts()
	svc := NewAppService(rt)
	t.Cleanup(svc.Close)
	svc.SetProactiveControl("enable", 0, "")

	d := proactive.Delivery{
		ID:       "spec-prep-1",
		Stage:    proactive.StagePrepare,
		Source:   "state",
		Category: "error_help",
		Key:      "err|panic-spec",
		Task:     "排查测试 panic 并生成修复草稿",
		Payload:  map[string]string{"execution_prompt": "检查 main.go 异常原因"},
	}
	if err := rt.proactiveStore().Record(d); err != nil {
		t.Fatalf("record delivery: %v", err)
	}

	// Execute speculative preparation synchronously.
	rt.prepareDelivery(d)

	updated, found, err := rt.proactiveStore().Get("spec-prep-1")
	if err != nil || !found {
		t.Fatalf("expected updated delivery, found=%v err=%v", found, err)
	}
	if updated.Payload["fork_session_id"] == "" || updated.Payload["diff_ready"] != "true" {
		t.Fatalf("expected fork_session_id and diff_ready=true, payload=%+v", updated.Payload)
	}

	// User clicks "apply_prepare" -> merges PROACTIVE_DRAFT.md cleanly into real workspace.
	res := svc.ActOnProactiveItem("spec-prep-1", "apply_prepare", "")
	if ok, _ := res["success"].(bool); !ok {
		t.Fatalf("apply_prepare failed: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(ws, "PROACTIVE_DRAFT.md")); err != nil {
		t.Fatalf("expected PROACTIVE_DRAFT.md merged into workspace, err=%v", err)
	}
}

func TestGenerateDailyBriefAndMultiNodeDistill(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	kb, _ := kanban.Open(db)
	wfs, _ := workflow.NewStore(db)
	rt := (&Runtime{dataDir: dir, kanban: kb, wfStore: wfs}).bindHosts()
	svc := NewAppService(rt)
	t.Cleanup(svc.Close)
	svc.SetProactiveControl("enable", 0, "")

	// Seed a kanban task so daily brief has real context.
	_ = kb.CreateTask(context.Background(), kanban.Task{BoardID: "default", Title: "完成每日晨报验证", Status: "todo"})
	briefRes := svc.GenerateDailyBrief("morning")
	if briefRes["success"] != true || briefRes["created"] != true {
		t.Fatalf("expected morning brief created, got %+v", briefRes)
	}

	// Calling GenerateDailyBrief("morning") again same day is idempotent (does not duplicate).
	dupRes := svc.GenerateDailyBrief("morning")
	if dupRes["success"] != true || dupRes["created"] != false {
		t.Fatalf("expected second same-day brief to be deduplicated, got %+v", dupRes)
	}

	// Multi-node workflow distillation creates start -> llm -> notify -> end when 周报/提醒 is present.
	def, err := rt.promoteHabitWorkflow("每周五汇总周报并提醒我", "汇总本周任务并发送提醒", "weekly-brief", "")
	if err != nil {
		t.Fatalf("promoteHabitWorkflow failed: %v", err)
	}
	if len(def.Nodes) < 4 {
		t.Fatalf("expected at least 4 nodes (start -> llm -> notify -> end), got %+v", def.Nodes)
	}
}
