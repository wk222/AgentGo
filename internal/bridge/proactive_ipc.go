package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"agentgo/internal/agentpack"
	"agentgo/internal/im"
	"agentgo/internal/proactive"
	"agentgo/internal/processutil"
	"agentgo/internal/trigger"
)

// ProactiveScan runs one scan now: the deterministic pass always, the model
// pass only when its switch is on and its hourly budget allows. It is the
// manual form of what a turn end triggers in the background, and like it is
// idempotent — scanning twice records nothing twice.
func (s *AppService) ProactiveScan() (string, error) {
	if s == nil || s.rt == nil {
		return "", nil
	}
	if s.rt.proactiveFor() == nil {
		return "未开启，没有扫描。设 AGENTGO_PROACTIVE=1。", nil
	}
	res := s.rt.proactiveScan(nil)
	var b strings.Builder
	fmt.Fprintf(&b, "扫描：确定性候选新增 %d 个", len(res.Patterns))
	switch {
	case res.Error != "":
		fmt.Fprintf(&b, "；模型调用失败（%s），一小时内不会重试", res.Error)
	case res.ModelRan:
		fmt.Fprintf(&b, "；模型提出 %d 个、保留 %d 个（无证据丢弃 %d，重复丢弃 %d），新记录 %d 个",
			res.Gen.Proposed, res.Gen.Kept, res.Gen.DroppedNoEvidence, res.Gen.DroppedRepeat, len(res.Model))
	case res.Skipped != "":
		fmt.Fprintf(&b, "；模型未调用：%s", res.Skipped)
	}
	return b.String(), nil
}

// ProactiveReport renders the proactive shadow report for the CLI backend.
func (s *AppService) ProactiveReport(format string, days int) (string, error) {
	if s == nil || s.rt == nil {
		return "", nil
	}
	if format == "json" {
		b, err := s.rt.ProactiveReportJSON(days)
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	return s.rt.ProactiveReportText(days)
}

// GetProactiveSettings returns proactive settings, notify preferences, watch counts and IM state.
func (s *AppService) GetProactiveSettings() map[string]any {
	rt := s.rt
	settings := rt.ProactiveSettings()
	prefs := rt.notifyPrefsStore().Get()

	var imRunning []string
	var imLastSession string
	if mgr := im.Default(); mgr != nil {
		imRunning = mgr.RunningIDs()
		imLastSession = mgr.LastActiveSession()
	}

	watchesCount, triggersCount, cronsCount, loopsCount := rt.activeWatchCounts()
	return map[string]any{
		"success":          true,
		"settings":         settings,
		"notify_prefs":     prefs,
		"im_running":       imRunning,
		"im_last_session":  imLastSession,
		"active_watches":   watchesCount,
		"armed_triggers":   triggersCount,
		"enabled_crons":    cronsCount,
		"open_loops_count": loopsCount,
	}
}

// saveProactiveReq 是 SaveProactiveSettings 的载荷：主动设置 + 通知偏好的三个可选字段。
// 具名是为了让 IPC 契约清单能导出它的字段名（见 ipc_jsonparams_test.go），前端载荷拼错 key 才查得出来。
type saveProactiveReq struct {
	ProactiveSettings
	QuietStart *string `json:"quiet_start"`
	QuietEnd   *string `json:"quiet_end"`
	Note       *string `json:"note"`
}

// SaveProactiveSettings saves both ProactiveSettings and NotifyPreferences from a JSON payload.
func (s *AppService) SaveProactiveSettings(payloadJSON string) map[string]any {
	var body saveProactiveReq
	if err := json.Unmarshal([]byte(payloadJSON), &body); err != nil {
		return map[string]any{"success": false, "error": "配置格式有误: " + err.Error()}
	}
	saved, err := s.rt.SaveProactiveSettings(body.ProactiveSettings)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	prefs := s.rt.notifyPrefsStore().Get()
	if body.QuietStart != nil || body.QuietEnd != nil || body.Note != nil {
		if body.QuietStart != nil {
			prefs.QuietStart = strings.TrimSpace(*body.QuietStart)
		}
		if body.QuietEnd != nil {
			prefs.QuietEnd = strings.TrimSpace(*body.QuietEnd)
		}
		if body.Note != nil {
			prefs.Note = strings.TrimSpace(*body.Note)
		}
		updatedPrefs, perr := s.rt.notifyPrefsStore().Set(prefs)
		if perr != nil {
			return map[string]any{"success": false, "error": perr.Error()}
		}
		prefs = updatedPrefs
	}
	return map[string]any{
		"success":      true,
		"settings":     saved,
		"notify_prefs": prefs,
	}
}

// ListProactiveInbox returns inbox cards, unread count, metrics and mute rules.
func (s *AppService) ListProactiveInbox(limit int, includeHandled bool) map[string]any {
	if limit <= 0 {
		limit = 50
	}
	rt := s.rt
	store := proactive.NewStore(rt.dataDir)
	mute := proactive.NewMuteStore(rt.dataDir)
	if p := rt.proactiveFor(); p != nil {
		store = p.store
		mute = p.mute
	}
	items, err := store.ListInbox(limit, includeHandled)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	if items == nil {
		items = []proactive.Delivery{}
	}
	unreadItems, _ := store.ListInbox(500, false)
	all, _ := store.All()
	metrics := proactive.ComputeMetrics(all)
	settings := rt.ProactiveSettings()
	watchesCount, triggersCount, cronsCount, loopsCount := rt.activeWatchCounts()
	muted := mute.List()
	if muted == nil {
		muted = []proactive.MuteRule{}
	}

	return map[string]any{
		"success":                 true,
		"items":                   items,
		"unread":                  len(unreadItems),
		"metrics":                 metrics,
		"muted":                   muted,
		"enabled":                 settings.Enabled,
		"paused":                  settings.IsPaused(time.Now()),
		"paused_manual":           settings.Paused,
		"paused_until":            settings.PausedUntil,
		"max_stage":               settings.MaxStage,
		"prepare_enabled":         settings.PrepareEnabled,
		"autonomous_enabled":      settings.AutonomousEnabled,
		"screen_observer_enabled": settings.ScreenObserverEnabled,
		"im_relay_enabled":        settings.IMRelayEnabled,
		"tray_resident":           settings.TrayResident,
		"observer_running":        rt.ObserverRunning(),
		"active_watches":          watchesCount,
		"armed_triggers":          triggersCount,
		"enabled_crons":           cronsCount,
		"open_loops_count":        loopsCount,
	}
}

// SetProactiveControl applies one-click enable, disable, timed/manual pause, resume, preset or quick toggle actions.
func (s *AppService) SetProactiveControl(action string, minutes int, preset string) map[string]any {
	saved, err := s.rt.SetProactiveControl(action, minutes, preset)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	return map[string]any{
		"success":          true,
		"settings":         saved,
		"paused":           saved.IsPaused(time.Now()),
		"paused_until":     saved.PausedUntil,
		"observer_running": s.rt.ObserverRunning(),
	}
}

// ActOnProactiveItem applies accepted/ignored/rejected/mute decisions on an Inbox item.
func (s *AppService) ActOnProactiveItem(id, action, note string) map[string]any {
	d, extra, err := s.rt.applyProactiveItem(context.Background(), id, action, note)
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	res := map[string]any{
		"success": true,
		"item":    d,
	}
	for k, v := range extra {
		res[k] = v
	}
	return res
}

// UnmuteProactivePattern removes a mute rule so future patterns of that kind may surface again.
func (s *AppService) UnmuteProactivePattern(key string) map[string]any {
	mute := proactive.NewMuteStore(s.rt.dataDir)
	if p := s.rt.proactiveFor(); p != nil {
		mute = p.mute
	}
	if err := mute.Unmute(key); err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	s.rt.notifyProactiveUpdated()
	return map[string]any{"success": true, "muted": mute.List()}
}

// TriggerProactiveScan runs pattern + optional model + workspace git check immediately.
func (s *AppService) TriggerProactiveScan() map[string]any {
	rt := s.rt
	settings := rt.ProactiveSettings()
	if !settings.Enabled {
		settings.Enabled = true
		if settings.MaxStage == "" || settings.MaxStage == string(proactive.StageRecord) {
			settings.MaxStage = string(proactive.StageInbox)
		}
		_, _ = rt.SaveProactiveSettings(settings)
	}
	if settings.WorkspaceSignals {
		rt.scanWorkspaceGitSignal()
		if branch, dirty, ok := rt.readWorkspaceGitSnapshot(); ok {
			diff := rt.world().ApplyWorkspace(branch, dirty, storeNow())
			if settings.StateDiscoveryEnabled {
				diff.Significant = true
				rt.runStateDiscoveryPass(diff)
			}
		}
	}
	scan := rt.proactiveScan(nil)
	rt.notifyProactiveUpdated()
	inbox := s.ListProactiveInbox(50, false)
	return map[string]any{
		"success":     true,
		"scan":        scan,
		"unread":      inbox["unread"],
		"new_pattern": len(scan.Patterns),
		"new_model":   len(scan.Model),
	}
}

// GetProactiveWorldState returns live WorldState, decayed UserModel propositions, observer status and daily autonomous count.
func (s *AppService) GetProactiveWorldState() map[string]any {
	rt := s.rt
	now := storeNow()
	settings := rt.ProactiveSettings()
	return map[string]any{
		"success":          true,
		"world":            rt.world().State(),
		"user_model":       rt.userModelStore().Load(now),
		"observer_running": rt.ObserverRunning(),
		"autonomous_today": rt.autonomousUsageToday(now),
		"autonomous_limit": settings.MaxAutonomousPerDay,
	}
}

// ManageUserProposition confirms (pins) or deletes an inferred user proposition.
func (s *AppService) ManageUserProposition(id, action string) map[string]any {
	um := s.rt.userModelStore()
	now := storeNow()
	var (
		model proactive.UserModel
		err   error
	)
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "confirm":
		model, err = um.Confirm(id, now)
	case "delete":
		model, err = um.Delete(id)
	default:
		return map[string]any{"success": false, "error": "不支持的操作"}
	}
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}
	s.rt.notifyProactiveUpdated()
	return map[string]any{"success": true, "user_model": model}
}

// GetProactiveReport returns telemetry/calibration summary for the settings & inbox UI.
func (s *AppService) GetProactiveReport(days int) ProactiveReport {
	return s.rt.ProactiveReportFor(days)
}

// ListActiveWatches lists all currently armed triggers, enabled crons and open loops from GOAL.md.
func (s *AppService) ListActiveWatches() map[string]any {
	rt := s.rt
	armed := []trigger.Trigger{}
	if rt.triggers != nil {
		if all, err := rt.triggers.List(); err == nil {
			for _, t := range all {
				if t.Status == trigger.StatusArmed {
					armed = append(armed, t)
				}
			}
		}
	}
	crons := []map[string]any{}
	if rt.sched != nil {
		if jobs, err := rt.sched.List(); err == nil {
			for _, j := range jobs {
				if j.Enabled {
					crons = append(crons, map[string]any{
						"id":          j.ID,
						"title":       j.Title,
						"spec":        j.Spec,
						"next_run_at": j.NextRunAt,
					})
				}
			}
		}
	}
	loops := []string{}
	if r := rt.AgentRunner(); r != nil && r.Heartbeat() != nil {
		loops = proactive.ParseGoalBullets(r.Heartbeat().ReadGoal())
	}
	if loops == nil {
		loops = []string{}
	}
	return map[string]any{
		"success":    true,
		"triggers":   armed,
		"crons":      crons,
		"open_loops": loops,
		"total":      len(armed) + len(crons) + len(loops),
	}
}

// PingDesktopActivity marks the user as actively present at the desktop UI.
func (s *AppService) PingDesktopActivity() map[string]any {
	s.rt.RecordDesktopActivity()
	return map[string]any{"success": true, "at": s.rt.lastDesktopActivity.Load()}
}

func (rt *Runtime) activeWatchCounts() (total, triggers, crons, loops int) {
	if rt == nil {
		return 0, 0, 0, 0
	}
	if rt.triggers != nil {
		if all, err := rt.triggers.List(); err == nil {
			for _, t := range all {
				if t.Status == trigger.StatusArmed {
					triggers++
				}
			}
		}
	}
	if rt.sched != nil {
		if jobs, err := rt.sched.List(); err == nil {
			for _, j := range jobs {
				if j.Enabled {
					crons++
				}
			}
		}
	}
	if r := rt.AgentRunner(); r != nil && r.Heartbeat() != nil {
		loops = len(proactive.ParseGoalBullets(r.Heartbeat().ReadGoal()))
	}
	return triggers + crons + loops, triggers, crons, loops
}

// scanWorkspaceGitSignal checks for uncommitted changes when scanning workspace health.
func (rt *Runtime) scanWorkspaceGitSignal() {
	ws := strings.TrimSpace(rt.WorkspaceRoot())
	if ws == "" {
		return
	}
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = ws
	processutil.HideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	count := 0
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			count++
		}
	}
	if count >= 5 {
		rt.ObserveWorkspaceSignal("", "git-dirty", "git_dirty",
			"工作区存在未提交修改", map[string]string{"files": itoa(count), "workspace": ws})
	}
}

// collectEvolvedAssets gathers habit-promoted workflow IDs and micro-app names.
func (rt *Runtime) collectEvolvedAssets() (workflowIDs []string, appNames []string) {
	if rt == nil {
		return nil, nil
	}
	if rt.wfStore != nil {
		if list, err := rt.wfStore.List(); err == nil {
			for _, wf := range list {
				src, _ := wf.Meta["source"].(string)
				if src == "habit_promote" || strings.HasPrefix(wf.ID, "wf-habit-") {
					workflowIDs = append(workflowIDs, wf.ID)
				}
			}
		}
	}
	if rt.appStore != nil {
		if appsList, err := rt.appStore.List(context.Background(), 50); err == nil {
			for _, a := range appsList {
				if strings.HasPrefix(a.Name, "habit-") || strings.HasPrefix(a.WorkflowID, "wf-habit-") {
					appNames = append(appNames, a.Name)
				}
			}
		}
	}
	return workflowIDs, appNames
}

// GetProactiveSystemOverview returns live telemetry across all 5 Proactive OS layers:
// Sensors, State/Memory, Value Gate, Actuators, and Evolution.
func (s *AppService) GetProactiveSystemOverview() map[string]any {
	rt := s.rt
	now := storeNow()
	settings := rt.ProactiveSettings()
	world := rt.world().State()
	um := rt.userModelStore().Load(now)
	_, inQuiet := rt.notifyPrefsStore().Get().QuietUntil(now)
	_, triggersCount, cronsCount, loopsCount := rt.activeWatchCounts()

	var imRunningCount int
	if mgr := im.Default(); mgr != nil {
		imRunningCount = len(mgr.RunningIDs())
	}

	var kanbanTodo, kanbanDone int
	if rt.kanban != nil {
		ctx := context.Background()
		if boards, err := rt.kanban.ListBoards(ctx); err == nil {
			for _, b := range boards {
				if tasks, err := rt.kanban.ListTasks(ctx, b.ID); err == nil {
					for _, t := range tasks {
						if strings.EqualFold(t.Status, "done") {
							kanbanDone++
						} else {
							kanbanTodo++
						}
					}
				}
			}
		}
	}

	var workflowsCount, appsCount, durableActive int
	if rt.wfStore != nil {
		if wfs, err := rt.wfStore.List(); err == nil {
			workflowsCount = len(wfs)
		}
	}
	if rt.appStore != nil {
		if al, err := rt.appStore.List(context.Background(), 50); err == nil {
			appsCount = len(al)
		}
	}
	if rt.adminRunner != nil {
		if dts, err := rt.adminRunner.Store().ListAllTasks(context.Background(), 50, 0); err == nil {
			for _, dt := range dts {
				st := strings.ToLower(string(dt.Status))
				if st == "pending" || st == "running" || st == "paused" {
					durableActive++
				}
			}
		}
	}
	expertsCount := len(rt.expertLibrary().Experts)

	var pendingInbox, acceptedCount int
	var acceptanceRate float64
	if store := rt.proactiveStore(); store != nil {
		if all, err := store.All(); err == nil {
			m := proactive.ComputeMetrics(all)
			acceptedCount = m.Accepted
			acceptanceRate = m.AcceptanceRate
		}
		if unread, err := store.ListInbox(200, false); err == nil {
			pendingInbox = len(unread)
		}
	}
	habitWfIDs, habitAppNames := rt.collectEvolvedAssets()
	if habitWfIDs == nil {
		habitWfIDs = []string{}
	}
	if habitAppNames == nil {
		habitAppNames = []string{}
	}

	return map[string]any{
		"success": true,
		"sensors": map[string]any{
			"observer_running":    rt.ObserverRunning(),
			"screen_observer":     settings.ScreenObserverEnabled,
			"workspace_signals":   settings.WorkspaceSignals,
			"im_running_count":    imRunningCount,
			"browser_url":         world.BrowserURL,
			"timeline_count":      len(world.Timeline),
			"recent_errors_count": len(world.RecentErrors),
		},
		"state": map[string]any{
			"world_updated_at":   world.UpdatedAt,
			"propositions_count": len(um.Propositions),
			"open_loops_count":   loopsCount,
			"kanban_todo_count":  kanbanTodo,
			"kanban_done_count":  kanbanDone,
		},
		"gate": map[string]any{
			"enabled":             settings.Enabled,
			"paused":              settings.IsPaused(now),
			"max_stage":           settings.MaxStage,
			"in_quiet_hours":      inQuiet,
			"autonomous_today":    rt.autonomousUsageToday(now),
			"autonomous_limit":    settings.MaxAutonomousPerDay,
			"pending_inbox_count": pendingInbox,
		},
		"actuators": map[string]any{
			"workflows_count":      workflowsCount,
			"crons_count":          cronsCount,
			"triggers_count":       triggersCount,
			"experts_count":        expertsCount,
			"apps_count":           appsCount,
			"durable_tasks_active": durableActive,
		},
		"evolution": map[string]any{
			"habit_workflows_count": len(habitWfIDs),
			"habit_apps_count":      len(habitAppNames),
			"accepted_count":        acceptedCount,
			"acceptance_rate":       acceptanceRate,
			"habit_workflow_ids":    habitWfIDs,
			"habit_app_names":       habitAppNames,
		},
	}
}

// ExportEvolvedAgentPack exports all habit-promoted workflows and micro-apps as a single .agentpack archive.
func (s *AppService) ExportEvolvedAgentPack(title string) map[string]any {
	rt := s.rt
	wfIDs, appNames := rt.collectEvolvedAssets()
	if len(wfIDs) == 0 && len(appNames) == 0 {
		return map[string]any{
			"success": false,
			"error":   "还没有沉淀出习惯工作流或微应用，采纳高频建议固化后再导出",
		}
	}
	if rt.agentPack == nil {
		return map[string]any{"success": false, "error": "agentpack unavailable"}
	}
	if strings.TrimSpace(title) == "" {
		title = "主动智能体沉淀能力包"
	}
	exportDir := filepath.Join(rt.dataDir, "exports")
	_ = os.MkdirAll(exportDir, 0o755)
	outPath := filepath.Join(exportDir, fmt.Sprintf("evolved-%d.agentpack", time.Now().Unix()))
	path, man, err := rt.agentPack.Export(context.Background(), agentpack.ExportRequest{
		Title:               title,
		Workflows:           wfIDs,
		InnerApps:           appNames,
		IncludeDependencies: true,
		OutPath:             outPath,
	})
	if err != nil {
		return map[string]any{"success": false, "error": err.Error()}
	}

	extPackDir := ""
	dto := map[string]any{
		"id":           fmt.Sprintf("proactive-evolved-%d", time.Now().Unix()),
		"name":         title,
		"version":      "1.0.0",
		"description":  "由主动智能体从高频习惯自动沉淀并经 evolution.Guard 泄漏检查的标准扩展包",
		"author":       "AgentGo Proactive Engine",
		"category":     "automation",
		"workflow_ids": wfIDs,
		"app_names":    appNames,
	}
	if rawDTO, mErr := json.Marshal(dto); mErr == nil {
		if extRes := s.ExportExtensionPack(string(rawDTO)); extRes["success"] == true {
			if d, ok := extRes["dir"].(string); ok {
				extPackDir = d
			}
		}
	}

	out := map[string]any{
		"success":        true,
		"path":           path,
		"workflow_count": len(wfIDs),
		"app_count":      len(appNames),
		"items":          man.Items,
	}
	if extPackDir != "" {
		out["extpack_path"] = extPackDir
	}
	return out
}

// GenerateDailyBrief creates a Morning Brief or EOD Wrap-up delivery immediately on request.
func (s *AppService) GenerateDailyBrief(kind string) map[string]any {
	rt := s.rt
	k := strings.TrimSpace(kind)
	if k == "" {
		now := storeNow()
		if now.Hour() < 14 {
			k = "morning"
		} else {
			k = "eod"
		}
	}
	rec, ok := rt.synthesizeAndRecordDailyBrief(k, storeNow())
	if !ok {
		return map[string]any{
			"success": true,
			"created": false,
			"reason":  "今日该时段简报已生成，或当前暂无足够待办/工作区摘要信息",
		}
	}
	return map[string]any{
		"success": true,
		"created": true,
		"item":    rec,
	}
}
