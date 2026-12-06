package admin

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	_ "modernc.org/sqlite"
)

func TestAdminRunner_EventObserverOnCompleteAndFail(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer db.Close()
	store, err := NewStore(db)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	mock := &mockAgentRunner{output: "step done"}
	runner := NewAdminRunner(store, mock)

	var events []TaskEvent
	runner.SetEventObserver(func(ev TaskEvent) {
		events = append(events, ev)
	})

	ctx := context.Background()
	task, err := store.CreateTaskWithSteps(ctx, "单步整理报告", []string{"生成摘要"})
	if err != nil {
		t.Fatalf("CreateTaskWithSteps: %v", err)
	}
	runner.processPendingTasks(ctx)

	if len(events) != 1 || events[0].TaskID != task.ID || events[0].Status != StatusCompleted || events[0].Output != "step done" {
		t.Fatalf("expected completed TaskEvent, got %+v", events)
	}

	// Failure emits StatusFailed.
	mock.err = errors.New("boom error")
	task2, err := store.CreateTaskWithSteps(ctx, "失败任务测试", []string{"执行失败步骤"})
	if err != nil {
		t.Fatalf("CreateTaskWithSteps 2: %v", err)
	}
	runner.processPendingTasks(ctx)
	if len(events) != 2 || events[1].TaskID != task2.ID || events[1].Status != StatusFailed || events[1].Error != "boom error" {
		t.Fatalf("expected failed TaskEvent, got %+v", events)
	}
}
