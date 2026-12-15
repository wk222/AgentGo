package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"time"

	"agentgo/internal/im"
	"agentgo/internal/kanban"
	"agentgo/internal/proactive"

	"github.com/google/uuid"
)

// AttentionEvent normalizes user-facing outputs from cron, trigger, heartbeat,
// background tasks and pending approvals through one attention router.
type AttentionEvent struct {
	ID         string
	Source     string // "cron" | "trigger" | "heartbeat" | "workspace" | "approval" | "open_loop"
	Category   string // "task_result" | "digest" | "open_loop" | "approval_policy" | "rule_patch"
	Key        string
	Title      string
	Body       string
	SessionID  string
	TaskID     string
	Priority   string // "low" | "normal" | "high"
	ApprovalID string
	ToolName   string
	Arguments  string
	Evidence   []string
	Payload    map[string]string
	Want       float64
	Can        float64
}

func storeNow() time.Time { return time.Now() }

// RecordDesktopActivity stamps the last interactive user event in the desktop UI.
func (rt *Runtime) RecordDesktopActivity() {
	if rt == nil {
		return
	}
	rt.lastDesktopActivity.Store(time.Now().Unix())
}

// IsDesktopAway reports whether the user has been inactive on desktop for >= AwayMinutes.
// If no desktop activity was ever recorded (e.g., headless serve/IM-only run), it is treated as away.
func (rt *Runtime) IsDesktopAway(now time.Time) bool {
	if rt == nil {
		return false
	}
	last := rt.lastDesktopActivity.Load()
	if last == 0 {
		return true
	}
	awayMin := rt.ProactiveSettings().AwayMinutes
	if awayMin <= 0 {
		awayMin = 10
	}
	return now.Unix()-last >= int64(awayMin*60)
}

// RouteAttention records non-intrusive results to the unified Proactive Inbox and,
// when the user is away and outside quiet hours, relays high-priority notices or
// interactive approval prompts to the active IM session.
func (rt *Runtime) RouteAttention(ev AttentionEvent) {
	if rt == nil {
		return
	}
	now := time.Now()
	settings := rt.ProactiveSettings()
	paused := settings.IsPaused(now)
	shouldInbox := (settings.Enabled && !paused) || ev.Source == "cron" || ev.Source == "trigger" || ev.Source == "heartbeat" || ev.Source == "workflow" || ev.Source == "durable" || ev.Source == "brief"
	_, inQuiet := rt.notifyPrefsStore().Get().QuietUntil(now)

	if shouldInbox && strings.TrimSpace(rt.dataDir) != "" && strings.TrimSpace(ev.Title) != "" {
		store := proactive.NewStore(rt.dataDir)
		mute := proactive.NewMuteStore(rt.dataDir)
		if p := rt.proactiveFor(); p != nil {
			store = p.store
			mute = p.mute
		}
		key := strings.TrimSpace(ev.Key)
		if key == "" {
			key = ev.Source + "|" + strings.TrimSpace(ev.Title)
		}
		id := strings.TrimSpace(ev.ID)
		if id == "" {
			sum := sha256.Sum256([]byte(ev.Source + "|" + ev.TaskID + "|" + ev.ApprovalID + "|" + ev.Title))
			id = "attn-" + hex.EncodeToString(sum[:])[:12]
		}
		if mute == nil || (!mute.IsMuted(id) && !mute.IsMuted(key)) {
			stage := proactive.StageInbox
			if settings.Enabled && settings.MaxStage == string(proactive.StageDigest) && ev.Priority != "high" {
				stage = proactive.StageDigest
			}
			if inQuiet && strings.ToLower(strings.TrimSpace(ev.Priority)) != "high" {
				stage = proactive.StageDigest
			}
			can := ev.Can
			if can == 0 {
				can = 0.95
			}
			want := ev.Want
			if want == 0 {
				want = 0.8
			}
			payload := make(map[string]string, len(ev.Payload)+5)
			for k, v := range ev.Payload {
				payload[k] = v
			}
			if inQuiet && strings.ToLower(strings.TrimSpace(ev.Priority)) != "high" && payload["timing_note"] == "" {
				payload["timing_note"] = "quiet_hours:digest"
			}
			if ev.Body != "" && payload["draft_text"] == "" {
				payload["draft_text"] = ev.Body
			}
			if ev.SessionID != "" && payload["session_id"] == "" {
				payload["session_id"] = ev.SessionID
			}
			if ev.TaskID != "" && payload["task_id"] == "" {
				payload["task_id"] = ev.TaskID
			}
			if ev.ApprovalID != "" && payload["approval_id"] == "" {
				payload["approval_id"] = ev.ApprovalID
			}
			evRefs := ev.Evidence
			if len(evRefs) == 0 && ev.SessionID != "" {
				evRefs = []string{"session:" + ev.SessionID}
			}
			rec := proactive.Delivery{
				ID:        id,
				At:        now.Unix(),
				SessionID: ev.SessionID,
				Stage:     stage,
				Action:    string(proactive.ActionDeliver),
				Source:    ev.Source,
				Category:  nonEmptyStr(ev.Category, "task_result"),
				Key:       key,
				Task:      ev.Title,
				Evidence:  evRefs,
				Payload:   payload,
				Can:       can,
				Want:      want,
				Utility:   120,
				Reason:    "统一注意力路由归档",
			}
			if wrote, err := store.RecordOnce(rec); err == nil && wrote {
				rt.notifyProactiveUpdated()
			}
		}
	}

	// Away IM relay: only when enabled, not paused, desktop is away, not in quiet hours, and priority is high.
	if paused || !settings.IMRelayEnabled || strings.ToLower(strings.TrimSpace(ev.Priority)) != "high" {
		return
	}
	if _, held := rt.notifyPrefsStore().Get().QuietUntil(now); held {
		return
	}
	if !rt.IsDesktopAway(now) {
		return
	}
	// Avoid duplicating a session that already originated from IM itself.
	if _, _, isIM := im.ParseSessionID(ev.SessionID); isIM {
		return
	}

	mgr := im.Default()
	if mgr == nil {
		return
	}
	target := strings.TrimSpace(settings.IMTargetSession)
	if target == "" {
		target = mgr.LastActiveSession()
	}
	if target == "" {
		return
	}

	go func() {
		if strings.TrimSpace(ev.ApprovalID) != "" {
			if err := mgr.RegisterRemoteApproval(target, ev.ApprovalID, ev.ToolName, ev.Arguments, ev.Body); err != nil {
				log.Printf("[attention] remote approval relay failed: %v", err)
			}
			return
		}
		msg := "🔔 AgentGo 主动通知：" + ev.Title
		if body := truncateRunes(strings.TrimSpace(ev.Body), 400); body != "" {
			msg += "\n\n" + body
		}
		if err := mgr.SendTextToSession(target, msg); err != nil {
			log.Printf("[attention] IM relay failed: %v", err)
		}
	}()
}

// extractAndSyncOpenLoops mines deferred commitments from completed turns and syncs GOAL.md.
func (rt *Runtime) extractAndSyncOpenLoops(sessionID, runID, userText, assistantText string) {
	if rt == nil {
		return
	}
	settings := rt.ProactiveSettings()
	if !settings.Enabled || settings.IsPaused(time.Now()) || !settings.OpenLoopsEnabled {
		return
	}
	loops := proactive.ExtractOpenLoops(userText, assistantText)
	if len(loops) == 0 {
		return
	}
	for _, l := range loops {
		rt.ObserveOpenLoop(sessionID, runID, l)
	}
	if r := rt.AgentRunner(); r != nil && r.Heartbeat() != nil {
		hb := r.Heartbeat()
		existing := hb.ReadGoal()
		updated := proactive.FormatGoalMarkdown(existing, loops)
		if updated != "" && updated != existing {
			_ = hb.WriteGoal(updated)
		}
	}

	p := rt.proactiveFor()
	if p == nil || p.store == nil {
		return
	}
	maxStage := rt.effectiveProactiveStage()
	if maxStage == proactive.StageRecord {
		return
	}
	now := time.Now()
	cands := make([]proactive.Candidate, 0, len(loops))
	metas := make(map[string]candidateMeta, len(loops))
	for _, l := range loops {
		title := "跟进待办：" + l.Summary
		if l.DueHint != "" && !strings.Contains(l.Summary, l.DueHint) {
			title = fmt.Sprintf("[%s] %s", l.DueHint, l.Summary)
		}
		c := proactive.Candidate{
			Key:         l.Key,
			At:          now.Unix(),
			Task:        title,
			SessionID:   sessionID,
			Evidence:    []string{"ask:" + runID},
			Can:         0.9,
			Want:        0.72,
			BenefitSecs: 180,
			Cost:        proactive.Cost{Interrupt: 1, ReviewSecs: 10, Risk: proactive.RiskLow},
			Reversible:  true,
		}
		cands = append(cands, c)
		metas[c.ID()] = candidateMeta{
			Source:   "open_loop",
			Category: "open_loop",
			Payload: map[string]string{
				"session_id": sessionID,
				"due_hint":   l.DueHint,
				"draft_text": "从对话中识别到未闭环待办：\n" + l.Summary + "\n\n已自动同步到 GOAL.md，采纳可转入计划看板或点击回到原对话继续执行。",
			},
		}
	}
	p.recordWithMeta(cands, now, metas)
}

func (rt *Runtime) createKanbanFollowup(ctx context.Context, title string) (string, error) {
	if rt == nil || rt.kanban == nil {
		return "", nil
	}
	boards, err := rt.kanban.ListBoards(ctx)
	if err != nil || len(boards) == 0 {
		return "", err
	}
	id := "task_" + uuid.New().String()[:8]
	err = rt.kanban.CreateTask(ctx, kanban.Task{
		ID:      id,
		BoardID: boards[0].ID,
		Title:   title,
		Status:  "todo",
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// closeOpenLoopForKanban settles matching unhandled open_loop Inbox items when a kanban task is completed.
func (rt *Runtime) closeOpenLoopForKanban(ctx context.Context, taskID string) int {
	if rt == nil || rt.kanban == nil || strings.TrimSpace(rt.dataDir) == "" {
		return 0
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return 0
	}
	var taskTitle string
	if boards, err := rt.kanban.ListBoards(ctx); err == nil {
		for _, b := range boards {
			tasks, err := rt.kanban.ListTasks(ctx, b.ID)
			if err != nil {
				continue
			}
			for _, t := range tasks {
				if t.ID == taskID {
					taskTitle = strings.TrimSpace(t.Title)
					break
				}
			}
			if taskTitle != "" {
				break
			}
		}
	}

	store := rt.proactiveStore()
	if store == nil {
		return 0
	}
	items, err := store.ListInbox(200, false)
	if err != nil || len(items) == 0 {
		return 0
	}

	closed := 0
	for _, d := range items {
		if d.Category != "open_loop" && d.Source != "open_loop" {
			continue
		}
		matched := d.Payload != nil && strings.TrimSpace(d.Payload["kanban_task_id"]) == taskID
		if !matched && taskTitle != "" {
			if strings.Contains(d.Task, taskTitle) || strings.Contains(taskTitle, d.Task) || proactive.TaskSimilarity(d.Task, taskTitle) >= 0.75 {
				matched = true
			}
		}
		if !matched {
			continue
		}
		if _, ok, err := store.SetVerdict(d.ID, "accepted", "看板任务已完成，自动闭环"); err == nil && ok {
			closed++
		}
	}
	if closed > 0 {
		rt.notifyProactiveUpdated()
	}
	return closed
}

func nonEmptyStr(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
