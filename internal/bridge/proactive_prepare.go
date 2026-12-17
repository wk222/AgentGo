package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentgo/internal/agent"
	"agentgo/internal/apps"
	"agentgo/internal/proactive"
	"agentgo/internal/scheduler"
	"agentgo/internal/sessions"
	"agentgo/internal/workflow"
	"agentgo/internal/workspace"

	"github.com/google/uuid"
)

const (
	proactiveRulesStart = "<!-- agentgo:proactive-rules:start -->"
	proactiveRulesEnd   = "<!-- agentgo:proactive-rules:end -->"
)

func (h *proactiveHost) rulesTargetPath() string {
	if h == nil {
		return ""
	}
	if ws := strings.TrimSpace(h.dep().WorkspaceRoot()); ws != "" {
		return filepath.Join(ws, "RULES.md")
	}
	if strings.TrimSpace(h.dep().DataDir()) != "" {
		return filepath.Join(h.dep().DataDir(), "RULES.md")
	}
	return ""
}

func (h *proactiveHost) proactiveForkRegistry() *workspace.ForkRegistry {
	if h == nil || strings.TrimSpace(h.dep().DataDir()) == "" {
		return nil
	}
	ws := strings.TrimSpace(h.dep().WorkspaceRoot())
	if ws == "" {
		return nil
	}
	h.proactiveForksOnce.Do(func() {
		h.proactiveForks = workspace.NewForkRegistry(ws, filepath.Join(h.dep().DataDir(), "proactive-forks"))
	})
	return h.proactiveForks
}

// prepareDelivery executes safe, reversible sandbox preparation for StagePrepare items
// without mutating the user's active workspace until explicitly accepted.
func (h *proactiveHost) prepareDelivery(d proactive.Delivery) {
	if h == nil {
		return
	}
	p := h.proactiveFor()
	if p == nil || p.store == nil {
		return
	}
	if d.Payload == nil {
		d.Payload = map[string]string{}
	}

	changed := false
	isForkPrep := d.Category == "prepare_fork" ||
		strings.EqualFold(strings.TrimSpace(d.Payload["action_binding"]), "spawn_expert") ||
		(d.Stage == proactive.StagePrepare && (d.Category == "error_help" || d.Category == "workspace_check"))
	switch {
	case d.Category == "rule_patch":
		target := strings.TrimSpace(d.Payload["target_path"])
		if target == "" {
			target = h.rulesTargetPath()
			d.Payload["target_path"] = target
		}
		ruleLine := strings.TrimSpace(d.Payload["rule_line"])
		if ruleLine != "" {
			existing := ""
			if b, err := os.ReadFile(target); err == nil {
				existing = string(b)
			}
			preview := buildRulesPatch(existing, ruleLine)
			d.Payload["draft_text"] = fmt.Sprintf("目标文件：%s\n\n新增约定：\n%s\n\n预览区块：\n%s", target, ruleLine, preview)
			changed = true
		}

	case isForkPrep:
		if reg := h.proactiveForkRegistry(); reg != nil {
			forkID := "proactive-" + d.ID
			fork, err := reg.ForkFor(forkID)
			if err == nil && fork != nil {
				d.Payload["fork_session_id"] = forkID
				d.Payload["fork_dir"] = fork.Dir
				h.runSpeculativeForkWork(fork.Dir, &d)
				if diff, err := fork.Diff(); err == nil {
					var lines []string
					for _, c := range diff {
						if c.Kind == workspace.COWBaseMoved {
							continue
						}
						lines = append(lines, fmt.Sprintf("%s: %s", c.Kind, c.Path))
					}
					if len(lines) > 0 {
						d.Payload["diff_summary"] = strings.Join(lines, "\n")
						d.Payload["diff_ready"] = "true"
					}
				}
				if strings.TrimSpace(d.Payload["draft_text"]) == "" {
					d.Payload["draft_text"] = fmt.Sprintf("已在隔离沙盒准备好改动草稿：\n%s", fork.Dir)
				}
				changed = true
			}
		}
	}

	if changed {
		_ = p.store.Update(d)
		h.notifyProactiveUpdated()
	}
}

// applyProactiveItem executes the user's decision on an Inbox item and records the verdict.
func (h *proactiveHost) applyProactiveItem(ctx context.Context, id, action, note string) (proactive.Delivery, map[string]any, error) {
	if h == nil {
		return proactive.Delivery{}, nil, fmt.Errorf("runtime unavailable")
	}
	store := proactive.NewStore(h.dep().DataDir())
	mute := proactive.NewMuteStore(h.dep().DataDir())
	if p := h.proactiveFor(); p != nil {
		store = p.store
		mute = p.mute
	}

	d, ok, err := store.Get(id)
	if err != nil {
		return proactive.Delivery{}, nil, err
	}
	if !ok {
		return proactive.Delivery{}, nil, fmt.Errorf("未找到主动建议 %q", id)
	}

	extra := map[string]any{"action": action}
	act := strings.ToLower(strings.TrimSpace(action))
	switch act {
	case "accept", "apply_prepare", "run_task", "run_workflow", "spawn_expert", "open_app", "promote_workflow", "promote_cron", "promote_app", "start_durable_task":
		switch d.Category {
		case "rule_patch":
			ruleLine := strings.TrimSpace(d.Payload["rule_line"])
			target := strings.TrimSpace(d.Payload["target_path"])
			if target == "" {
				target = h.rulesTargetPath()
			}
			if ruleLine != "" && target != "" {
				if err := appendRulePatchFile(target, ruleLine); err != nil {
					return d, nil, err
				}
				extra["applied_file"] = target
			}
		case "prepare_fork":
			if forkID := strings.TrimSpace(d.Payload["fork_session_id"]); forkID != "" {
				if reg := h.proactiveForkRegistry(); reg != nil {
					if fork := reg.Peek(forkID); fork != nil {
						res, err := fork.Merge()
						if err != nil {
							return d, nil, err
						}
						if len(res.Conflicts) == 0 {
							_ = fork.Remove()
							reg.Forget(forkID)
						}
						extra["applied_count"] = len(res.Applied)
						extra["conflict_count"] = len(res.Conflicts)
					}
				}
			}
		case "open_loop":
			if h.dep().Kanban() != nil {
				if taskID, err := h.dep().createKanbanFollowup(ctx, d.Task); err == nil && taskID != "" {
					if d.Payload == nil {
						d.Payload = map[string]string{}
					}
					d.Payload["kanban_task_id"] = taskID
					_ = store.Update(d)
					extra["kanban_task_id"] = taskID
				}
				extra["kanban_created"] = true
			}
		}

		// Merge speculative fork edits whenever apply_prepare is invoked (for prepare_fork, error_help, workspace_check, etc.).
		if (act == "apply_prepare" || d.Category == "prepare_fork") && d.Category != "prepare_fork" {
			if forkID := strings.TrimSpace(d.Payload["fork_session_id"]); forkID != "" {
				if reg := h.proactiveForkRegistry(); reg != nil {
					if fork := reg.Peek(forkID); fork != nil {
						res, err := fork.Merge()
						if err != nil {
							return d, nil, err
						}
						if len(res.Conflicts) == 0 {
							_ = fork.Remove()
							reg.Forget(forkID)
						}
						extra["applied_count"] = len(res.Applied)
						extra["conflict_count"] = len(res.Conflicts)
					}
				}
			}
		}

		binding := strings.ToLower(strings.TrimSpace(d.Payload["action_binding"]))
		target := strings.TrimSpace(d.Payload["action_target"])
		actionInput := nonEmptyStr(strings.TrimSpace(d.Payload["action_input"]), strings.TrimSpace(d.Payload["execution_prompt"]))
		handledBinding := false

		switch {
		case act == "promote_cron":
			def, job, err := h.promoteHabitCron(d.Task, actionInput, target, d.SessionID)
			if err != nil {
				return d, nil, err
			}
			extra["workflow_id"] = def.ID
			extra["workflow_name"] = def.Name
			extra["job_id"] = job.ID
			extra["job_spec"] = job.Spec
			handledBinding = true

		case act == "promote_app":
			def, appName, err := h.promoteHabitApp(ctx, d.Task, actionInput, target, d.SessionID)
			if err != nil {
				return d, nil, err
			}
			extra["workflow_id"] = def.ID
			extra["workflow_name"] = def.Name
			extra["app_name"] = appName
			extra["open_app"] = appName
			handledBinding = true

		case act == "promote_workflow" || ((act == "accept" || act == "run_task") && d.Category == "habit_promote"):
			def, err := h.promoteHabitWorkflow(d.Task, actionInput, target, d.SessionID)
			if err != nil {
				return d, nil, err
			}
			extra["workflow_id"] = def.ID
			extra["workflow_name"] = def.Name
			handledBinding = true

		case act == "start_durable_task" || (act == "run_task" && binding == "start_durable_task"):
			dt, err := h.dep().CreateAdminDurableTask(ctx, nonEmptyStr(actionInput, d.Task))
			if err != nil {
				return d, nil, err
			}
			extra["admin_task_id"] = dt.ID
			extra["admin_task_status"] = string(dt.Status)
			handledBinding = true

		case act == "run_workflow" || (act == "run_task" && binding == "run_workflow"):
			if target == "" || h.dep().WorkflowExec() == nil {
				return d, nil, fmt.Errorf("未配置可执行的工作流 %q", target)
			}
			wctx, wcancel := context.WithTimeout(ctx, 45*time.Second)
			out, err := h.dep().WorkflowExec()(wctx, target, actionInput)
			wcancel()
			if err != nil {
				return d, nil, err
			}
			extra["workflow_id"] = target
			extra["workflow_output"] = truncateRunes(strings.TrimSpace(out), 400)
			handledBinding = true

		case act == "spawn_expert" || (act == "run_task" && binding == "spawn_expert"):
			ex, err := h.dep().expertLibrary().Find(target)
			if err != nil {
				return d, nil, err
			}
			st, err := h.dep().sessionStore()
			if err != nil {
				return d, nil, err
			}
			title := sessions.CleanTitle(d.Task)
			if title == "" {
				title = ex.Name
			}
			sess, err := st.Create(ctx, title)
			if err != nil {
				return d, nil, err
			}
			if err := st.SetExpert(ctx, sess.ID, ex.ID); err != nil {
				return d, nil, err
			}
			extra["session_id"] = sess.ID
			extra["expert_id"] = ex.ID
			forkDir := strings.TrimSpace(d.Payload["fork_dir"])
			if forkDir != "" {
				extra["fork_dir"] = forkDir
			}
			promptToRun := actionInput
			if forkDir != "" && promptToRun != "" {
				promptToRun += "\n\n[隔离沙盒目录] " + forkDir
			}
			if promptToRun != "" && h.dep().TaskHub() != nil && strings.TrimSpace(h.dep().LLMConfig().APIKey) != "" {
				if t, err := h.dep().TaskHub().Start("wake", sess.ID, promptToRun); err == nil {
					extra["task_id"] = t.ID
				}
			}
			handledBinding = true

		case act == "open_app" || (act == "run_task" && binding == "open_app"):
			if target == "" {
				return d, nil, fmt.Errorf("未指定微应用目标")
			}
			extra["open_app"] = target
			handledBinding = true
		}

		if act == "run_task" && !handledBinding {
			prompt := actionInput
			if prompt == "" {
				prompt = d.Task
			}
			extra["execution_prompt"] = prompt
			if h.dep().TaskHub() != nil && strings.TrimSpace(h.dep().LLMConfig().APIKey) != "" {
				if t, err := h.dep().TaskHub().Start("wake", d.SessionID, prompt); err == nil {
					extra["task_id"] = t.ID
				}
			}
		}
		updated, found, err := store.SetVerdict(id, "accepted", note)
		if err != nil || !found {
			return d, nil, err
		}
		d = updated
		h.applyUserModelVerdictFeedback(d, true)
		if d.Category != "habit_promote" {
			h.checkHabitPromotions(storeNow())
		}

	case "ignore", "discard_prepare":
		h.cleanupPreparedFork(d)
		updated, found, err := store.SetVerdict(id, "ignored", note)
		if err != nil || !found {
			return d, nil, err
		}
		d = updated

	case "reject", "mute", "undo_autonomous":
		h.cleanupPreparedFork(d)
		if act == "undo_autonomous" && d.Category == "rule_patch" {
			target := strings.TrimSpace(d.Payload["target_path"])
			if target == "" {
				target = h.rulesTargetPath()
			}
			if ruleLine := strings.TrimSpace(d.Payload["rule_line"]); ruleLine != "" && target != "" {
				_ = removeRulePatchFile(target, ruleLine)
			}
			extra["undone"] = true
		}
		updated, found, err := store.SetVerdict(id, "rejected", note)
		if err != nil || !found {
			return d, nil, err
		}
		d = updated
		h.applyUserModelVerdictFeedback(d, false)
		if act == "mute" && mute != nil {
			key := strings.TrimSpace(d.Key)
			if key == "" {
				key = d.ID
			}
			_ = mute.Mute(key, d.Task)
			extra["muted_key"] = key
		}
		if note = strings.TrimSpace(note); note != "" {
			prefs := h.dep().notifyPrefsStore().Get()
			if prefs.Note == "" {
				prefs.Note = note
			} else if !strings.Contains(prefs.Note, note) {
				prefs.Note = prefs.Note + "；" + note
			}
			_, _ = h.dep().notifyPrefsStore().Set(prefs)
		}

	default:
		return d, nil, fmt.Errorf("不支持的操作 %q", action)
	}

	if p := h.proactiveFor(); p != nil {
		p.recalibrate(storeNow())
	}
	h.notifyProactiveUpdated()
	return d, extra, nil
}

func (h *proactiveHost) cleanupPreparedFork(d proactive.Delivery) {
	forkID := strings.TrimSpace(d.Payload["fork_session_id"])
	if forkID == "" {
		return
	}
	if reg := h.proactiveForkRegistry(); reg != nil {
		if fork := reg.Peek(forkID); fork != nil {
			_ = fork.Remove()
			reg.Forget(forkID)
		}
	}
}

func appendRulePatchFile(path, ruleLine string) error {
	existing := ""
	if b, err := os.ReadFile(path); err == nil {
		existing = string(b)
	}
	next := buildRulesPatch(existing, ruleLine)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(next), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func buildRulesPatch(existing, ruleLine string) string {
	existing = strings.ReplaceAll(existing, "\r\n", "\n")
	ruleLine = strings.TrimSpace(ruleLine)
	if !strings.HasPrefix(ruleLine, "- ") {
		ruleLine = "- " + ruleLine
	}
	startIdx := strings.Index(existing, proactiveRulesStart)
	endIdx := strings.Index(existing, proactiveRulesEnd)
	if startIdx >= 0 && endIdx > startIdx {
		before := strings.TrimSpace(existing[:startIdx])
		block := existing[startIdx+len(proactiveRulesStart) : endIdx]
		after := strings.TrimSpace(existing[endIdx+len(proactiveRulesEnd):])
		var lines []string
		has := false
		for _, raw := range strings.Split(block, "\n") {
			t := strings.TrimSpace(raw)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			if t == ruleLine {
				has = true
			}
			lines = append(lines, t)
		}
		if !has {
			lines = append(lines, ruleLine)
		}
		var b strings.Builder
		b.WriteString(proactiveRulesStart + "\n## 自动沉淀约定\n")
		for _, l := range lines {
			b.WriteString(l + "\n")
		}
		b.WriteString(proactiveRulesEnd)
		parts := []string{}
		for _, p := range []string{before, b.String(), after} {
			if strings.TrimSpace(p) != "" {
				parts = append(parts, p)
			}
		}
		return strings.Join(parts, "\n\n") + "\n"
	}

	var b strings.Builder
	if strings.TrimSpace(existing) != "" {
		b.WriteString(strings.TrimRight(existing, "\n"))
		b.WriteString("\n\n")
	}
	b.WriteString(proactiveRulesStart + "\n## 自动沉淀约定\n" + ruleLine + "\n" + proactiveRulesEnd + "\n")
	return b.String()
}

func removeRulePatchFile(path, ruleLine string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	norm := strings.TrimSpace(ruleLine)
	if !strings.HasPrefix(norm, "- ") {
		norm = "- " + norm
	}
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	for _, l := range lines {
		if strings.TrimSpace(l) == norm {
			continue
		}
		kept = append(kept, l)
	}
	return os.WriteFile(path, []byte(strings.Join(kept, "\n")), 0o644)
}

func (h *proactiveHost) applyUserModelVerdictFeedback(d proactive.Delivery, positive bool) {
	if h == nil || h.dep().DataDir() == "" || d.Payload == nil {
		return
	}
	raw := strings.TrimSpace(d.Payload["prop_ids"])
	if raw == "" {
		return
	}
	var ids []string
	for _, part := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(part); t != "" {
			ids = append(ids, t)
		}
	}
	if len(ids) > 0 {
		_, _ = h.userModelStore().ApplyFeedback(ids, positive, storeNow())
	}
}

// checkHabitPromotions surfaces workflow promotion proposals when repeated suggestions are accepted.
func (h *proactiveHost) checkHabitPromotions(now time.Time) int {
	if h == nil || strings.TrimSpace(h.dep().DataDir()) == "" {
		return 0
	}
	st := h.ProactiveSettings()
	if !st.Enabled || st.IsPaused(now) {
		return 0
	}
	store := h.proactiveStore()
	if store == nil {
		return 0
	}
	all, err := store.All()
	if err != nil || len(all) < 3 {
		return 0
	}
	var wfNames []string
	if h.dep().WorkflowStore() != nil {
		if wfs, err := h.dep().WorkflowStore().List(); err == nil {
			for _, wf := range wfs {
				wfNames = append(wfNames, wf.Name)
			}
		}
	}
	cands := proactive.DetectHabitPromotions(all, wfNames, 3, now)
	if len(cands) == 0 {
		return 0
	}
	mute := h.proactiveMuteStore()
	added := 0
	for _, c := range cands {
		id := discoveredTaskID(c)
		if mute != nil && (mute.IsMuted(id) || (c.Key != "" && mute.IsMuted(c.Key))) {
			continue
		}
		rec := proactive.Delivery{
			ID:       id,
			At:       now.Unix(),
			Stage:    proactive.StageInbox,
			Action:   string(proactive.ActionDeliver),
			Source:   "habit",
			Category: "habit_promote",
			Key:      c.Key,
			Task:     c.Task,
			Evidence: c.Evidence,
			Payload: map[string]string{
				"action_binding":   "habit_promote",
				"action_target":    c.ActionTarget,
				"action_input":     c.ActionInput,
				"execution_prompt": c.ExecutionPrompt,
				"draft_text":       "沉淀自高频采纳习惯，一键保存为可重复调用的 3 节点工作流：\n\n" + c.ActionInput,
			},
			Can:     c.Can,
			Want:    c.Want,
			Utility: 600,
			Reason:  "连续采纳同一类主动建议，可一键固化为自动化工作流",
		}
		if wrote, err := store.RecordOnce(rec); err == nil && wrote {
			added++
		}
	}
	if added > 0 {
		h.notifyProactiveUpdated()
	}
	return added
}

func (h *proactiveHost) runSpeculativeForkWork(forkDir string, d *proactive.Delivery) {
	if d.Payload == nil {
		d.Payload = map[string]string{}
	}
	if ruleLine := strings.TrimSpace(d.Payload["rule_line"]); ruleLine != "" {
		targetForkFile := filepath.Join(forkDir, "RULES.md")
		existing := ""
		if b, err := os.ReadFile(targetForkFile); err == nil {
			existing = string(b)
		}
		next := buildRulesPatch(existing, ruleLine)
		_ = os.WriteFile(targetForkFile, []byte(next), 0o644)
		return
	}

	gitStatus := ""
	gitStat := ""
	if out, err := workspace.RunGit(forkDir, "status", "--short"); err == nil {
		gitStatus = strings.TrimSpace(out)
	}
	if out, err := workspace.RunGit(forkDir, "diff", "--stat"); err == nil {
		gitStat = strings.TrimSpace(out)
	}

	patched := 0
	llmSummary := ""
	cfg := h.dep().LLMConfig()
	if h.ProactiveSettings().LLMEnabled && strings.TrimSpace(cfg.APIKey) != "" {
		sys := "你是后台隔离沙盒的预演工程师。请针对目标给出简明分析，并在确有必要且安全时提出最多3个相对路径文本补丁（严禁修改.git目录）。只输出 JSON：{\"summary\":\"...\",\"patches\":[{\"path\":\"relative/path\",\"content\":\"...\"}]}"
		user := fmt.Sprintf("目标：%s\n执行线索：%s\n工作区现状：\n%s\n%s",
			d.Task, d.Payload["execution_prompt"], gitStatus, gitStat)
		lctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		raw, err := ChatOnce(lctx, cfg, sys, user)
		cancel()
		if err == nil {
			raw = strings.TrimSpace(raw)
			if i, j := strings.Index(raw, "{"), strings.LastIndex(raw, "}"); i >= 0 && j > i {
				var parsed struct {
					Summary string `json:"summary"`
					Patches []struct {
						Path    string `json:"path"`
						Content string `json:"content"`
					} `json:"patches"`
				}
				if json.Unmarshal([]byte(raw[i:j+1]), &parsed) == nil {
					llmSummary = strings.TrimSpace(parsed.Summary)
					for _, p := range parsed.Patches {
						if patched >= 3 || len(p.Content) > 64*1024 {
							continue
						}
						cleanRel := filepath.Clean(strings.TrimSpace(p.Path))
						if cleanRel == "" || cleanRel == "." || filepath.IsAbs(cleanRel) ||
							strings.HasPrefix(cleanRel, "..") || strings.Contains(strings.ToLower(cleanRel), ".git") {
							continue
						}
						dest := filepath.Join(forkDir, cleanRel)
						if err := os.MkdirAll(filepath.Dir(dest), 0o755); err == nil {
							if os.WriteFile(dest, []byte(p.Content), 0o644) == nil {
								patched++
							}
						}
					}
				}
			}
		}
	}

	if patched == 0 {
		var draft strings.Builder
		draft.WriteString("# 主动搭档预备草稿\n\n")
		draft.WriteString("## 建议事项\n" + d.Task + "\n\n")
		if llmSummary != "" {
			draft.WriteString("## 分析结论\n" + llmSummary + "\n\n")
		}
		if prompt := strings.TrimSpace(d.Payload["execution_prompt"]); prompt != "" {
			draft.WriteString("## 建议行动\n" + prompt + "\n\n")
		}
		if gitStatus != "" {
			draft.WriteString("## 工作区快照\n```\n" + gitStatus + "\n```\n")
		}
		_ = os.WriteFile(filepath.Join(forkDir, "PROACTIVE_DRAFT.md"), []byte(draft.String()), 0o644)
	}

	var msg strings.Builder
	if llmSummary != "" {
		msg.WriteString(llmSummary)
	} else {
		msg.WriteString("已在隔离沙盒预备可执行草稿，审阅后可一键合入工作区。")
	}
	if gitStatus != "" {
		msg.WriteString("\n\n[工作区变更]\n" + gitStatus)
	}
	d.Payload["draft_text"] = msg.String()
}

func (h *proactiveHost) collectObservedCalls(sessionID string) []proactive.ObservedToolCall {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		if sids := agent.CallTraceSessions(); len(sids) > 0 {
			sid = sids[len(sids)-1]
		}
	}
	if sid == "" {
		return nil
	}
	events := agent.CallTraceFor(sid, agent.CallTraceFilter{})
	if len(events) == 0 {
		return nil
	}
	out := make([]proactive.ObservedToolCall, 0, len(events))
	for _, ev := range events {
		if ev.Stage != agent.TraceStageModelArgs || strings.TrimSpace(ev.Tool) == "" {
			continue
		}
		argsJSON := "{}"
		if raw, ok := ev.Data["args"]; ok && raw != nil {
			switch v := raw.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					argsJSON = v
				}
			default:
				if b, err := json.Marshal(v); err == nil {
					argsJSON = string(b)
				}
			}
		}
		out = append(out, proactive.ObservedToolCall{Name: ev.Tool, ArgsJSON: argsJSON})
	}
	return out
}

func (h *proactiveHost) promoteHabitWorkflow(taskTitle, prompt, targetKey, sessionID string) (workflow.Definition, error) {
	if h == nil || h.dep().WorkflowStore() == nil {
		return workflow.Definition{}, fmt.Errorf("workflow store unavailable")
	}
	name := strings.TrimSpace(targetKey)
	if i := strings.Index(name, "|"); i >= 0 && i+1 < len(name) {
		name = strings.TrimSpace(name[i+1:])
	}
	if name == "" {
		name = strings.TrimSpace(taskTitle)
	}
	name = truncateRunes(name, 36)
	if name == "" {
		name = "习惯自动化工作流"
	}
	execPrompt := nonEmptyStr(strings.TrimSpace(prompt), strings.TrimSpace(taskTitle))
	steps := proactive.DistillWorkflowSteps(taskTitle, execPrompt, h.collectObservedCalls(sessionID))

	nodes := []workflow.Node{{ID: "start", Type: "start", Title: "开始"}}
	edges := make([]workflow.Edge, 0, len(steps)+1)
	prev := "start"
	for i, st := range steps {
		nid := fmt.Sprintf("step_%d_%s", i+1, st.Type)
		nodes = append(nodes, workflow.Node{
			ID:       nid,
			Type:     st.Type,
			Title:    st.Title,
			ToolName: st.ToolName,
			ArgsJSON: st.ArgsJSON,
			Prompt:   st.Prompt,
		})
		edges = append(edges, workflow.Edge{From: prev, To: nid})
		prev = nid
	}
	nodes = append(nodes, workflow.Node{ID: "end", Type: "end", Title: "输出"})
	edges = append(edges, workflow.Edge{From: prev, To: "end"})

	def := workflow.Definition{
		ID:          "wf-habit-" + uuid.New().String()[:8],
		Name:        name,
		Description: fmt.Sprintf("由主动智能体习惯蒸馏生成的多步工作流（%d 个执行节点）", len(steps)),
		CreatedAt:   storeNow().Unix(),
		Meta: map[string]any{
			"source":    "habit_promote",
			"distilled": len(steps),
		},
		Nodes: nodes,
		Edges: edges,
	}
	if err := h.dep().WorkflowStore().Save(def); err != nil {
		return workflow.Definition{}, err
	}
	_ = h.dep().SyncWorkflowTools()
	return def, nil
}

func inferHabitCronSpec(taskTitle, prompt string) string {
	hay := strings.ToLower(taskTitle + " " + prompt)
	switch {
	case strings.Contains(hay, "每周五") || strings.Contains(hay, "周五") || strings.Contains(hay, "周报"):
		return "0 17 * * 5"
	case strings.Contains(hay, "每周一") || strings.Contains(hay, "周一"):
		return "0 9 * * 1"
	case strings.Contains(hay, "每周"):
		return "0 17 * * 5"
	case strings.Contains(hay, "每小时"):
		return "0 * * * *"
	case strings.Contains(hay, "每日") || strings.Contains(hay, "每天") || strings.Contains(hay, "日报") || strings.Contains(hay, "晨报"):
		return "0 18 * * 1-5"
	default:
		return "0 9 * * 1-5"
	}
}

func slugifyHabitAppName(targetKey, fallback string) string {
	raw := strings.ToLower(strings.TrimSpace(targetKey))
	if i := strings.Index(raw, "|"); i >= 0 && i+1 < len(raw) {
		raw = strings.TrimSpace(raw[i+1:])
	}
	var b strings.Builder
	prevDash := false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteByte(ch)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 24 {
		slug = strings.Trim(slug[:24], "-")
	}
	if len(slug) < 3 {
		seed := strings.TrimSpace(fallback)
		if seed == "" {
			seed = uuid.New().String()[:6]
		}
		if len(seed) > 8 {
			seed = seed[:8]
		}
		slug = "app-" + seed
	}
	if !strings.HasPrefix(slug, "habit-") {
		slug = "habit-" + slug
	}
	if len(slug) > 32 {
		slug = strings.Trim(slug[:32], "-")
	}
	return slug
}

func (h *proactiveHost) promoteHabitCron(taskTitle, prompt, targetKey, sessionID string) (workflow.Definition, scheduler.Job, error) {
	def, err := h.promoteHabitWorkflow(taskTitle, prompt, targetKey, sessionID)
	if err != nil {
		return workflow.Definition{}, scheduler.Job{}, err
	}
	if h.dep().Scheduler() == nil {
		return def, scheduler.Job{}, fmt.Errorf("scheduler unavailable")
	}
	spec := inferHabitCronSpec(taskTitle, prompt)
	jobPrompt := fmt.Sprintf("请执行已固化的工作流「%s」(ID: %s)。\n\n目标要求：\n%s", def.Name, def.ID, nonEmptyStr(strings.TrimSpace(prompt), def.Name))
	job, err := h.dep().Scheduler().Create(def.Name, spec, jobPrompt, "")
	if err != nil {
		return def, scheduler.Job{}, err
	}
	return def, job, nil
}

func (h *proactiveHost) promoteHabitApp(ctx context.Context, taskTitle, prompt, targetKey, sessionID string) (workflow.Definition, string, error) {
	def, err := h.promoteHabitWorkflow(taskTitle, prompt, targetKey, sessionID)
	if err != nil {
		return workflow.Definition{}, "", err
	}
	d := h.dep().desktopApps()
	if d == nil {
		return def, "", fmt.Errorf("apps not configured")
	}
	slug := slugifyHabitAppName(targetKey, strings.TrimPrefix(def.ID, "wf-habit-"))
	res := d.Scaffold(ctx, apps.ScaffoldOptions{
		Name:         slug,
		DisplayName:  def.Name,
		Description:  "由主动搭档习惯沉淀生成的微应用",
		Mode:         "workflow",
		WorkflowID:   def.ID,
		SystemPrompt: nonEmptyStr(strings.TrimSpace(prompt), def.Name),
		Overwrite:    true,
	})
	if !res.Success {
		return def, "", fmt.Errorf("生成微应用失败: %s", res.Error)
	}
	if strings.TrimSpace(res.AppName) != "" {
		slug = strings.TrimSpace(res.AppName)
	}
	return def, slug, nil
}
