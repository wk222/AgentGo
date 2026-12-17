package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentgo/internal/proactive"
)

func TestProactiveSettingsPersistenceAndInboxFlow(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	rt := (&Runtime{dataDir: dir, workspace: ws}).bindProactive()
	svc := &AppService{rt: rt}

	if rt.proactiveEnabled() {
		t.Fatal("proactive must be off by default")
	}

	saveRes := svc.SaveProactiveSettings(`{
		"enabled": true,
		"llm_enabled": false,
		"max_stage": "prepare",
		"open_loops_enabled": true,
		"workspace_signals": true,
		"prepare_enabled": true,
		"away_minutes": 5,
		"im_relay_enabled": true,
		"tray_resident": true,
		"quiet_start": "23:00",
		"quiet_end": "07:00",
		"note": "仅高优先级通知"
	}`)
	if ok, _ := saveRes["success"].(bool); !ok {
		t.Fatalf("SaveProactiveSettings failed: %+v", saveRes)
	}
	if !rt.proactiveEnabled() || rt.effectiveProactiveStage() != proactive.StagePrepare || !rt.TrayResidentEnabled() {
		t.Fatalf("settings not applied: enabled=%v stage=%s tray=%v", rt.proactiveEnabled(), rt.effectiveProactiveStage(), rt.TrayResidentEnabled())
	}

	// Repeat steer across two sessions should land directly in Inbox (stage=inbox or prepare).
	rt.ObserveSteer("s1", "改代码前先跑测试")
	rt.ObserveSteer("s2", "改代码前先跑测试")
	cands := rt.proactiveShadowPass()
	if len(cands) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(cands))
	}
	if cands[0].Stage == proactive.StageRecord {
		t.Fatalf("expected escalated stage (inbox/prepare), got record: %+v", cands[0])
	}
	// Give async prepare goroutine a moment if StagePrepare triggered.
	time.Sleep(50 * time.Millisecond)

	inboxRes := svc.ListProactiveInbox(20, false)
	items, _ := inboxRes["items"].([]proactive.Delivery)
	if len(items) != 1 {
		t.Fatalf("expected 1 unread inbox item, got %d (%+v)", len(items), inboxRes)
	}

	// Accept -> should write rule patch into workspace/RULES.md
	actRes := svc.ActOnProactiveItem(items[0].ID, "apply_prepare", "ok")
	if ok, _ := actRes["success"].(bool); !ok {
		t.Fatalf("ActOnProactiveItem failed: %+v", actRes)
	}
	rulesData, err := os.ReadFile(filepath.Join(ws, "RULES.md"))
	if err != nil {
		t.Fatalf("expected RULES.md to be written: %v", err)
	}
	if !strings.Contains(string(rulesData), "改代码前先跑测试") {
		t.Fatalf("RULES.md missing rule line:\n%s", string(rulesData))
	}
}

func TestProactiveMutePreventsFuturePattern(t *testing.T) {
	dir := t.TempDir()
	rt := (&Runtime{dataDir: dir}).bindProactive()
	svc := &AppService{rt: rt}
	_ = svc.SaveProactiveSettings(`{"enabled": true, "max_stage": "inbox"}`)

	rt.ObserveApprovalRejected("s1", "a1", "execute_bash", "危险")
	rt.ObserveApprovalRejected("s2", "a2", "execute_bash", "危险")
	cands := rt.proactiveShadowPass()
	if len(cands) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(cands))
	}

	actRes := svc.ActOnProactiveItem(cands[0].ID, "mute", "不需要工具提示")
	if ok, _ := actRes["success"].(bool); !ok {
		t.Fatalf("mute failed: %+v", actRes)
	}
	// Additional rejection in a new session makes pattern text count change, yet Key is muted -> suppressed.
	rt.ObserveApprovalRejected("s3", "a3", "execute_bash", "危险")
	again := rt.proactiveShadowPass()
	if len(again) != 0 {
		t.Fatalf("muted pattern must not re-appear, got %+v", again)
	}

	// Verify note persisted to notifyprefs.
	if got := rt.notifyPrefsStore().Get().Note; !strings.Contains(got, "不需要工具提示") {
		t.Fatalf("expected mute note in notifyPrefs, got %q", got)
	}

	unmuteRes := svc.UnmuteProactivePattern(cands[0].Key)
	if ok, _ := unmuteRes["success"].(bool); !ok {
		t.Fatalf("unmute failed: %+v", unmuteRes)
	}
}

func TestProactivePrepareForkMergeAndDiscard(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "RULES.md"), []byte("# Rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt := (&Runtime{dataDir: dir, workspace: ws}).bindProactive()
	svc := &AppService{rt: rt}
	_ = svc.SaveProactiveSettings(`{"enabled": true, "max_stage": "prepare", "prepare_enabled": true}`)

	store := rt.proactiveFor().store
	rec := proactive.Delivery{
		ID:       "prep-1",
		At:       time.Now().Unix(),
		Stage:    proactive.StagePrepare,
		Source:   "pattern",
		Category: "prepare_fork",
		Task:     "在沙盒准备 RULES.md 更新",
		Payload:  map[string]string{"rule_line": "- 提交前检查测试覆盖率"},
		Can:      0.95,
		Want:     0.85,
	}
	if _, err := store.RecordOnce(rec); err != nil {
		t.Fatal(err)
	}
	rt.prepareDelivery(rec)

	got, ok, err := store.Get("prep-1")
	if err != nil || !ok {
		t.Fatalf("Get prep-1 failed: %v", err)
	}
	if got.Payload["fork_session_id"] == "" {
		t.Fatalf("expected fork_session_id in payload: %+v", got.Payload)
	}
	// Live workspace must not have the change yet.
	liveBefore, _ := os.ReadFile(filepath.Join(ws, "RULES.md"))
	if strings.Contains(string(liveBefore), "提交前检查测试覆盖率") {
		t.Fatal("prepare step must not mutate live workspace before approval")
	}

	res := svc.ActOnProactiveItem("prep-1", "apply_prepare", "")
	if ok, _ := res["success"].(bool); !ok {
		t.Fatalf("apply_prepare failed: %+v", res)
	}
	liveAfter, _ := os.ReadFile(filepath.Join(ws, "RULES.md"))
	if !strings.Contains(string(liveAfter), "提交前检查测试覆盖率") {
		t.Fatalf("live workspace should receive prepared rule after apply_prepare:\n%s", string(liveAfter))
	}
}

func TestOpenLoopExtractionAndAttentionRouting(t *testing.T) {
	dir := t.TempDir()
	rt := (&Runtime{dataDir: dir}).bindProactive()
	svc := &AppService{rt: rt}
	_ = svc.SaveProactiveSettings(`{"enabled": true, "max_stage": "inbox", "open_loops_enabled": true}`)

	rt.extractAndSyncOpenLoops("sess-1", "run-1", "明天提醒我整理发布日志并核对版本号。", "好的")
	inboxRes := svc.ListProactiveInbox(20, false)
	items, _ := inboxRes["items"].([]proactive.Delivery)
	if len(items) == 0 || items[0].Source != "open_loop" {
		t.Fatalf("expected open_loop card in inbox, got %+v", items)
	}

	rt.RouteAttention(AttentionEvent{
		Source:    "cron",
		Category:  "task_result",
		Title:     "每日代码巡检完成",
		Body:      "无异常发现",
		SessionID: "sess-cron-1",
		TaskID:    "task-cron-1",
		Priority:  "normal",
	})
	inboxAfter := svc.ListProactiveInbox(20, false)
	itemsAfter, _ := inboxAfter["items"].([]proactive.Delivery)
	if len(itemsAfter) < 2 {
		t.Fatalf("expected cron task result in unified inbox, got %+v", itemsAfter)
	}
}
