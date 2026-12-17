package bridge

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"agentgo/internal/notifyprefs"
	"agentgo/internal/scheduler"
	"agentgo/internal/taskhub"

	_ "modernc.org/sqlite"
)

// outcomeRuntime runs scheduled turns through a fake task runner that records the prompts it was
// given and finishes with whatever `result` says.
func outcomeRuntime(t *testing.T, result func(input string) error) (*Runtime, chan taskhub.Task) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	st, err := scheduler.NewStore(db)
	if err != nil {
		t.Fatal(err)
	}
	hub, err := taskhub.New(db)
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan taskhub.Task, 8)
	hub.SetRunner(func(_ context.Context, tk taskhub.Task, _ func(taskhub.Event)) error {
		ran <- tk
		return result(tk.Input)
	})
	return (&Runtime{sched: st, taskHub: hub, dataDir: t.TempDir()}).bindProactive(), ran
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestQuietHoursHoldOnlyRunsBoundForAPhoneChat(t *testing.T) {
	rt, _ := outcomeRuntime(t, func(string) error { return nil })
	if _, err := rt.notifyPrefsStore().Set(notifyprefs.Prefs{QuietStart: "22:00", QuietEnd: "07:00"}); err != nil {
		t.Fatal(err)
	}
	night := time.Date(2026, 11, 4, 23, 30, 0, 0, time.Local)
	phone := scheduler.Job{ID: "a", SessionID: "im:feishu1:oc_chat"}
	if until, held := rt.holdScheduled(phone, night); !held || !until.Equal(time.Date(2026, 11, 5, 7, 0, 0, 0, time.Local)) {
		t.Fatalf("a run bound for a chat is held until morning: %v %s", held, until)
	}
	for name, j := range map[string]scheduler.Job{
		"desktop conversation":     {ID: "b", SessionID: "desktop-1"},
		"new conversation per run": {ID: "c"},
	} {
		if _, held := rt.holdScheduled(j, night); held {
			t.Errorf("%s: nothing buzzes on the desktop, it must not be held", name)
		}
	}
	day := time.Date(2026, 11, 4, 14, 0, 0, 0, time.Local)
	if _, held := rt.holdScheduled(phone, day); held {
		t.Error("daytime runs are never held")
	}
	// Without preferences nothing is held at all.
	if _, err := rt.notifyPrefsStore().Set(notifyprefs.Prefs{}); err != nil {
		t.Fatal(err)
	}
	if _, held := rt.holdScheduled(phone, night); held {
		t.Error("no quiet hours were set")
	}
}

func TestScheduledRunCarriesTheNoteAndRemembersHowItWent(t *testing.T) {
	failNext := false
	rt, ran := outcomeRuntime(t, func(string) error {
		if failNext {
			return errors.New("模型接口超时")
		}
		return nil
	})
	if _, err := rt.notifyPrefsStore().Set(notifyprefs.Prefs{Note: "只要周报和出错提醒，天气不用发"}); err != nil {
		t.Fatal(err)
	}
	job, err := rt.sched.CreateWith(scheduler.CreateOptions{Spec: "每30分钟", Prompt: "汇总今天的邮件", SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}

	rt.fireScheduled(context.Background(), job)
	first := <-ran
	if !strings.HasPrefix(first.Input, "汇总今天的邮件") || !strings.Contains(first.Input, "用户的推送偏好：只要周报和出错提醒，天气不用发") {
		t.Fatalf("the run must carry the person's note after the task itself: %q", first.Input)
	}
	got, _ := rt.sched.Get(job.ID)
	if got.LastTaskID != first.ID {
		t.Fatalf("the job must remember its latest task: %+v want %s", got, first.ID)
	}
	waitFor(t, "the run to finish", func() bool { s, _ := rt.jobOutcome(got); return s == "completed" })

	failNext = true
	rt.fireScheduled(context.Background(), job)
	second := <-ran
	got, _ = rt.sched.Get(job.ID)
	if got.LastTaskID != second.ID {
		t.Fatalf("last task = %s, want %s", got.LastTaskID, second.ID)
	}
	waitFor(t, "the failure to be recorded", func() bool { s, _ := rt.jobOutcome(got); return s == "failed" })
	if status, why := rt.jobOutcome(got); status != "failed" || !strings.Contains(why, "超时") {
		t.Fatalf("a failed run says why: %q %q", status, why)
	}
}

func TestWithoutANoteThePromptIsLeftAlone(t *testing.T) {
	if got := withPushPreference("p", "  "); got != "p" {
		t.Fatalf("got %q", got)
	}
	if got := withPushPreference("p", "晚上别发"); !strings.HasPrefix(got, "p\n\n") || !strings.Contains(got, "晚上别发") {
		t.Fatalf("got %q", got)
	}
}

func TestOutcomeOfAJobThatNeverRanOrWasInterrupted(t *testing.T) {
	rt, _ := outcomeRuntime(t, func(string) error { return nil })
	if s, _ := rt.jobOutcome(scheduler.Job{ID: "x"}); s != "" {
		t.Fatalf("a job that never ran has no outcome, got %q", s)
	}
	if s, _ := rt.jobOutcome(scheduler.Job{ID: "x", LastTaskID: "no-such-task"}); s != "" {
		t.Fatalf("an unknown task has no outcome, got %q", s)
	}
}
