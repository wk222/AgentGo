package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"time"

	"agentgo/internal/externalcontent"
	"agentgo/internal/extpack"
	"agentgo/internal/memory"
	"agentgo/internal/proactive"
	"agentgo/internal/workspace"
)

const (
	discoveryLLMNormalCooldown = 15 * time.Minute
	discoveryLLMErrorCooldown  = 3 * time.Minute
)

// runStateDiscoveryPass implements the state-driven proactive core loop:
// WorldState + StateDiff -> Dynamic UserModel -> Task Discovery -> Value Model (Timing & Expiry)
// -> 3-way branch: Silence / Recommend / Autonomous Execution.
func (h *proactiveHost) runStateDiscoveryPass(diff proactive.StateDiff) []proactive.Delivery {
	if h == nil || strings.TrimSpace(h.dep().DataDir()) == "" {
		return nil
	}
	settings := h.ProactiveSettings()
	if !settings.Enabled || settings.IsPaused(time.Now()) || !settings.StateDiscoveryEnabled {
		return nil
	}

	now := time.Now()
	we := h.world()
	um := h.userModelStore()
	world := we.State()
	userModel, _ := um.InferFromWorld(world, diff, now)
	catalog := h.buildCapabilityCatalog()

	tasks := proactive.AttachCatalogBindings(
		proactive.DiscoverDeterministic(world, diff, userModel, now),
		catalog,
	)
	if extTasks := proactive.MatchExtensionRules(world, diff, h.dep().ExtensionProactiveRules(), now); len(extTasks) > 0 {
		tasks = append(tasks, proactive.AttachCatalogBindings(extTasks, catalog)...)
	}

	// Optional LLM-based state discovery when enabled, key configured, and outside cooldown.
	if settings.LLMEnabled && (diff.Significant || diff.ErrorAppeared != "") {
		cfg := h.dep().LLMConfig()
		if strings.TrimSpace(cfg.APIKey) != "" {
			st := h.loadProactiveState()
			gap := now.Sub(time.Unix(st.DiscoveryLLMLastAt, 0))
			cooldown := discoveryLLMNormalCooldown
			if diff.ErrorAppeared != "" {
				cooldown = discoveryLLMErrorCooldown
			}
			if st.DiscoveryLLMLastAt == 0 || gap >= cooldown {
				var existing []string
				store := h.proactiveStore()
				if ds, err := store.All(); err == nil {
					for i := len(ds) - 1; i >= 0 && len(existing) < 12; i-- {
						existing = append(existing, ds[i].Task)
					}
				}
				var memSnippets []string
				if h.dep().Memory() != nil {
					q := strings.TrimSpace(world.ActiveApp + " " + world.ActiveWindow + " " + world.WorkspaceBranch)
					if q != "" {
						mctx, mcancel := context.WithTimeout(context.Background(), 4*time.Second)
						if recs, err := h.dep().Memory().Recall(mctx, q, memory.RecallOptions{Limit: 6}); err == nil {
							for _, r := range recs {
								if safe := externalcontent.Sanitize(r.Content, 1200); safe != "" {
									memSnippets = append(memSnippets, safe)
								}
							}
						}
						mcancel()
					}
				}
				lctx, lcancel := context.WithTimeout(context.Background(), 45*time.Second)
				llmTasks, propUpdates, err := proactive.DiscoverWithCatalog(
					lctx,
					func(ctx context.Context, system, user string) (string, error) {
						return ChatOnce(ctx, cfg, system, user)
					},
					externalcontent.Sanitize(we.Summary(now), 2400),
					diff,
					um.Summary(12, now),
					memSnippets,
					existing,
					catalog,
					now,
				)
				lcancel()
				st.DiscoveryLLMLastAt = now.Unix()
				h.saveProactiveState(st)
				if err == nil {
					if len(propUpdates) > 0 {
						userModel, _ = um.Upsert(propUpdates, now)
					}
					tasks = append(tasks, llmTasks...)
				} else {
					log.Printf("[proactive-discovery] LLM discovery failed: %v", err)
				}
			}
		}
	}

	if diff.ReturnedFromIdle {
		h.synthesizeAndRecordDailyBrief("", now)
	}

	if len(tasks) == 0 {
		return nil
	}

	return h.evaluateAndDispatchDiscovered(tasks, world, diff, settings, now)
}

func (h *proactiveHost) proactiveStore() *proactive.Store {
	if p := h.proactiveFor(); p != nil && p.store != nil {
		return p.store
	}
	return proactive.NewStore(h.dep().DataDir())
}

func (h *proactiveHost) proactiveMuteStore() *proactive.MuteStore {
	if p := h.proactiveFor(); p != nil && p.mute != nil {
		return p.mute
	}
	return proactive.NewMuteStore(h.dep().DataDir())
}

func (h *proactiveHost) evaluateAndDispatchDiscovered(
	tasks []proactive.DiscoveredTask,
	world proactive.WorldState,
	diff proactive.StateDiff,
	settings ProactiveSettings,
	now time.Time,
) []proactive.Delivery {
	store := h.proactiveStore()
	mute := h.proactiveMuteStore()
	_, inQuiet := h.dep().notifyPrefsStore().Get().QuietUntil(now)
	timing := proactive.TimingContext{
		OSIdleSecs:      world.OSIdleSecs,
		InFullscreen:    world.IsFullscreen,
		JustSwitchedApp: diff.JustSwitchedApp,
		InQuietHours:    inQuiet,
	}

	var cfg proactive.JudgeConfig
	var cal proactive.Calibrations
	if p := h.proactiveFor(); p != nil {
		cfg = p.cfg
		p.mu.Lock()
		cal = p.cal
		p.mu.Unlock()
	} else {
		cfg = proactive.DefaultJudgeConfig()
	}

	maxStage := proactive.ParseStage(settings.MaxStage)
	var written []proactive.Delivery

	for _, task := range tasks {
		id := discoveredTaskID(task)
		if mute != nil && (mute.IsMuted(id) || (task.Key != "" && mute.IsMuted(task.Key))) {
			continue
		}

		// Apply calibration to Can/Want before Value Model decision.
		origCan, origWant := task.Can, task.Want
		task.Can = cal.Can.Adjust(origCan)
		task.Want = cal.Want.Adjust(origWant)

		dec := proactive.EvaluateIntervention(task, timing, cfg, settings.AutonomousEnabled, now)

		payload := map[string]string{
			"source_state": task.SourceState,
			"timing_note":  dec.TimingNote,
		}
		if task.ExecutionPrompt != "" {
			payload["execution_prompt"] = task.ExecutionPrompt
		}
		if task.ExpiresAt > 0 {
			payload["expires_at"] = fmt.Sprintf("%d", task.ExpiresAt)
		}
		if len(task.TargetPropIDs) > 0 {
			payload["prop_ids"] = strings.Join(task.TargetPropIDs, ",")
		}
		if task.SessionID != "" {
			payload["session_id"] = task.SessionID
		}
		if task.ActionBinding != "" {
			payload["action_binding"] = task.ActionBinding
		}
		if task.ActionTarget != "" {
			payload["action_target"] = task.ActionTarget
		}
		if task.ActionInput != "" {
			payload["action_input"] = task.ActionInput
		}

		switch dec.Branch {
		case proactive.BranchSilence:
			rec := proactive.Delivery{
				ID:        id,
				At:        now.Unix(),
				SessionID: task.SessionID,
				Stage:     proactive.StageRecord,
				Action:    string(dec.Action),
				Source:    "state",
				Category:  nonEmptyStr(task.Category, "state_task"),
				Key:       task.Key,
				Task:      task.Task,
				Evidence:  task.Evidence,
				Payload:   payload,
				Can:       origCan,
				Want:      origWant,
				CanUsed:   task.Can,
				WantUsed:  task.Want,
				Utility:   dec.Utility,
				Reason:    dec.Reason,
			}
			if wrote, err := store.RecordOnce(rec); err == nil && wrote {
				written = append(written, rec)
			}

		case proactive.BranchAutonomous:
			if !h.reserveAutonomousSlot(settings.MaxAutonomousPerDay, now) {
				// Over daily cap: downgrade gracefully to Inbox recommendation instead of executing.
				dec.Branch = proactive.BranchRecommend
			} else {
				resSummary, didRun := h.executeAutonomousTask(task)
				if didRun {
					payload["undo_supported"] = "true"
					payload["result_summary"] = resSummary
					payload["draft_text"] = resSummary
					rec := proactive.Delivery{
						ID:        id,
						At:        now.Unix(),
						SessionID: task.SessionID,
						Stage:     proactive.StageInbox,
						Action:    string(proactive.ActionAct),
						Source:    "state",
						Category:  "autonomous_done",
						Key:       task.Key,
						Task:      "【已自主完成】" + task.Task,
						Evidence:  task.Evidence,
						Payload:   payload,
						Can:       origCan,
						Want:      origWant,
						CanUsed:   task.Can,
						WantUsed:  task.Want,
						Utility:   dec.Utility,
						Reason:    dec.Reason,
					}
					if wrote, err := store.RecordOnce(rec); err == nil && wrote {
						written = append(written, rec)
						h.notifyProactiveUpdated()
					}
					continue
				}
			}
			fallthrough

		case proactive.BranchRecommend:
			stage := proactive.ResolveStage(dec.Decision, maxStage, task.Reversible, task.Can)
			if task.ExecutionPrompt != "" && payload["draft_text"] == "" {
				payload["draft_text"] = "建议执行指令：\n" + task.ExecutionPrompt
			}
			rec := proactive.Delivery{
				ID:        id,
				At:        now.Unix(),
				SessionID: task.SessionID,
				Stage:     stage,
				Action:    string(dec.Action),
				Source:    "state",
				Category:  nonEmptyStr(task.Category, "state_task"),
				Key:       task.Key,
				Task:      task.Task,
				Evidence:  task.Evidence,
				Payload:   payload,
				Can:       origCan,
				Want:      origWant,
				CanUsed:   task.Can,
				WantUsed:  task.Want,
				Utility:   dec.Utility,
				Reason:    dec.Reason,
			}
			if wrote, err := store.RecordOnce(rec); err == nil && wrote {
				if stage == proactive.StagePrepare && settings.PrepareEnabled {
					copied := rec
					go h.prepareDelivery(copied)
				} else if stage == proactive.StageNotify {
					h.dep().maybeShowAmbientToast(rec.ID, world, inQuiet)
					h.notifyProactiveUpdated()
				} else if stage != proactive.StageRecord {
					h.notifyProactiveUpdated()
				}
				written = append(written, rec)
			}
		}
	}
	return written
}

func discoveredTaskID(t proactive.DiscoveredTask) string {
	key := strings.TrimSpace(t.Key)
	if key == "" {
		key = t.Task
	}
	sum := sha256.Sum256([]byte("disc|" + strings.ToLower(strings.Join(strings.Fields(key), " "))))
	return "disc-" + hex.EncodeToString(sum[:])[:12]
}

func (h *proactiveHost) reserveAutonomousSlot(limit int, now time.Time) bool {
	if limit <= 0 {
		limit = 5
	}
	today := now.Format("2006-01-02")
	st := h.loadProactiveState()
	if st.AutonomousDate != today {
		st.AutonomousDate = today
		st.AutonomousCount = 0
	}
	if st.AutonomousCount >= limit {
		return false
	}
	st.AutonomousCount++
	h.saveProactiveState(st)
	return true
}

func (h *proactiveHost) autonomousUsageToday(now time.Time) int {
	st := h.loadProactiveState()
	if st.AutonomousDate != now.Format("2006-01-02") {
		return 0
	}
	return st.AutonomousCount
}

// executeAutonomousTask executes verified reversible low-risk background tasks safely.
func (h *proactiveHost) executeAutonomousTask(task proactive.DiscoveredTask) (string, bool) {
	if task.Category == "workspace_check" {
		ws := strings.TrimSpace(h.dep().WorkspaceRoot())
		if ws == "" {
			return "", false
		}
		out, err := workspace.RunGit(ws, "status", "--short")
		if err != nil {
			return "", false
		}
		statOut, _ := workspace.RunGit(ws, "diff", "--stat")

		summary := "已自动完成只读工作区变更核对：\n\n[git status --short]\n" + strings.TrimSpace(out)
		if strings.TrimSpace(statOut) != "" {
			summary += "\n\n[git diff --stat]\n" + strings.TrimSpace(statOut)
		}
		return summary, true
	}

	// For LLM-proposed autonomous tasks bound to an existing workflow, run it directly with bounded timeout.
	if task.ActionBinding == "run_workflow" && strings.TrimSpace(task.ActionTarget) != "" && h.dep().WorkflowExec() != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		out, err := h.dep().WorkflowExec()(ctx, strings.TrimSpace(task.ActionTarget), nonEmptyStr(task.ActionInput, task.ExecutionPrompt))
		cancel()
		if err == nil {
			summary := fmt.Sprintf("已自动运行工作流 %s：", strings.TrimSpace(task.ActionTarget))
			if strings.TrimSpace(out) != "" {
				summary += "\n\n" + truncateRunes(strings.TrimSpace(out), 400)
			}
			return summary, true
		}
	}

	// For other LLM-proposed autonomous tasks with explicit prompt, delegate bounded read-only turn to taskHub.
	if strings.TrimSpace(task.ExecutionPrompt) != "" && h.dep().TaskHub() != nil && strings.TrimSpace(h.dep().LLMConfig().APIKey) != "" {
		t, err := h.dep().TaskHub().Start("wake", task.SessionID, "[自主发现只读任务] "+task.ExecutionPrompt)
		if err == nil {
			return fmt.Sprintf("已自动派发后台任务 %s 执行只读调研与整理，完成后将自动归档结果。", t.ID), true
		}
	}
	return "", false
}

// buildCapabilityCatalog summarizes registered Workflows, Experts, and enabled Micro-Apps for discovery.
func (h *proactiveHost) buildCapabilityCatalog() proactive.CapabilityCatalog {
	var cat proactive.CapabilityCatalog
	if h == nil {
		return cat
	}
	if h.dep().WorkflowStore() != nil {
		if wfs, err := h.dep().WorkflowStore().List(); err == nil {
			for i, wf := range wfs {
				if i >= 12 {
					break
				}
				cat.Workflows = append(cat.Workflows, proactive.CapabilityItem{
					ID:          wf.ID,
					Name:        nonEmptyStr(wf.Name, wf.ID),
					Description: wf.Description,
				})
			}
		}
	}
	exLib := h.dep().expertLibrary()
	for i, ex := range exLib.Experts {
		if i >= 12 {
			break
		}
		cat.Experts = append(cat.Experts, proactive.CapabilityItem{
			ID:          ex.ID,
			Name:        nonEmptyStr(ex.Name, ex.ID),
			Description: ex.Summary,
		})
	}
	if h.dep().AppStore() != nil {
		if list, err := h.dep().AppStore().List(context.Background(), 20); err == nil {
			for _, a := range list {
				if !a.Enabled {
					continue
				}
				name := a.Name
				if a.Metadata != nil && strings.TrimSpace(a.Metadata["display_name"]) != "" {
					name = strings.TrimSpace(a.Metadata["display_name"])
				}
				cat.Apps = append(cat.Apps, proactive.CapabilityItem{
					ID:          a.Name,
					Name:        name,
					Description: a.Description,
				})
				if len(cat.Apps) >= 12 {
					break
				}
			}
		}
	}
	if h.dep().DataDir() != "" {
		if packs, err := extpack.NewStore(h.dep().DataDir()).List(); err == nil {
			for _, p := range packs {
				if !p.Enabled {
					continue
				}
				cat.Extensions = append(cat.Extensions, proactive.CapabilityItem{
					ID:          p.ID,
					Name:        nonEmptyStr(p.Name, p.ID),
					Description: p.Description,
				})
				if len(cat.Extensions) >= 12 {
					break
				}
			}
		}
	}
	return cat
}

// syncMemoryToUserModel mirrors newly distilled semantic/reflection memories into UserModelStore.
func (h *proactiveHost) syncMemoryToUserModel(ctx context.Context, scope string) int {
	if h == nil || h.dep().Memory() == nil || strings.TrimSpace(h.dep().DataDir()) == "" {
		return 0
	}
	st := h.ProactiveSettings()
	if !st.Enabled || st.IsPaused(storeNow()) {
		return 0
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	recs, err := h.dep().Memory().Recall(rctx, "偏好 习惯 目标 项目 进展", memory.RecallOptions{
		Scope: scope,
		Limit: 8,
	})
	if err != nil || len(recs) == 0 {
		return 0
	}

	props := make([]proactive.UserProposition, 0, len(recs))
	for _, r := range recs {
		stmt := strings.TrimSpace(r.Content)
		if stmt == "" {
			continue
		}
		cat := "preference"
		switch {
		case strings.Contains(stmt, "目标") || strings.Contains(stmt, "计划") || strings.Contains(stmt, "准备"):
			cat = "goal"
		case strings.Contains(stmt, "进展") || strings.Contains(stmt, "正在") || strings.Contains(stmt, "完成"):
			cat = "progress"
		case strings.Contains(stmt, "习惯") || strings.Contains(stmt, "总是") || strings.Contains(stmt, "经常"):
			cat = "habit"
		}
		props = append(props, proactive.UserProposition{
			Category:   cat,
			Statement:  truncateRunes(strings.Join(strings.Fields(stmt), " "), 120),
			Confidence: 0.72,
			Evidence:   []string{"memory:distill:" + nonEmptyStr(scope, "default")},
		})
	}
	if len(props) == 0 {
		return 0
	}
	_, _ = h.userModelStore().Upsert(props, storeNow())
	return len(props)
}

func (h *proactiveHost) synthesizeAndRecordDailyBrief(kind string, now time.Time) (proactive.Delivery, bool) {
	if h == nil || strings.TrimSpace(h.dep().DataDir()) == "" {
		return proactive.Delivery{}, false
	}
	world := h.world().State()
	um := h.userModelStore().Load(now)

	var openLoops []string
	if r := h.dep().AgentRunner(); r != nil && r.Heartbeat() != nil {
		openLoops = proactive.ParseGoalBullets(r.Heartbeat().ReadGoal())
	}

	var kanbanTodo []string
	if h.dep().Kanban() != nil {
		ctx := context.Background()
		if boards, err := h.dep().Kanban().ListBoards(ctx); err == nil {
			for _, b := range boards {
				if tasks, err := h.dep().Kanban().ListTasks(ctx, b.ID); err == nil {
					for _, t := range tasks {
						if !strings.EqualFold(t.Status, "done") {
							kanbanTodo = append(kanbanTodo, t.Title)
						}
					}
				}
			}
		}
	}

	var recentCrons []string
	store := h.proactiveStore()
	if store != nil {
		if list, err := store.ListInbox(20, true); err == nil {
			for _, it := range list {
				if it.Source == "cron" && strings.TrimSpace(it.Task) != "" {
					recentCrons = append(recentCrons, it.Task)
					if len(recentCrons) >= 3 {
						break
					}
				}
			}
		}
	}

	task, ok := proactive.SynthesizeDailyBrief(kind, world, um, openLoops, kanbanTodo, recentCrons, now)
	if !ok {
		return proactive.Delivery{}, false
	}

	id := discoveredTaskID(task)
	if mute := h.proactiveMuteStore(); mute != nil && (mute.IsMuted(id) || mute.IsMuted(task.Key)) {
		return proactive.Delivery{}, false
	}
	rec := proactive.Delivery{
		ID:       id,
		At:       now.Unix(),
		Stage:    proactive.StageInbox,
		Action:   string(proactive.ActionDeliver),
		Source:   "brief",
		Category: "daily_brief",
		Key:      task.Key,
		Task:     task.Task,
		Evidence: task.Evidence,
		Payload: map[string]string{
			"draft_text":       task.ExecutionPrompt,
			"execution_prompt": task.ExecutionPrompt,
			"source_state":     task.SourceState,
		},
		Can:     task.Can,
		Want:    task.Want,
		Utility: 300,
		Reason:  "每日上下午自动聚合上下文简报",
	}
	if store != nil {
		if wrote, err := store.RecordOnce(rec); err == nil && wrote {
			h.notifyProactiveUpdated()
			return rec, true
		}
	}
	return rec, false
}
