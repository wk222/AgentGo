package proactive

import "testing"

func TestDistillWorkflowSteps(t *testing.T) {
	calls := []ObservedToolCall{
		{Name: "todo_write", ArgsJSON: `{"items":[]}`},
		{Name: "read_file", ArgsJSON: `{"path":"README.md"}`},
		{Name: "read_file", ArgsJSON: `{"path":"README.md"}`},
		{Name: "git_diff", ArgsJSON: `{}`},
		{Name: "delete_file", ArgsJSON: `{"path":"secret.txt"}`},
	}

	steps := DistillWorkflowSteps("每周五整理周报并发送提醒", "汇总最近进度生成周报", calls)
	// Expected: read_file -> git_diff -> llm -> notify (4 steps; todo_write/delete_file/duplicate filtered)
	if len(steps) != 4 {
		t.Fatalf("expected 4 distilled steps, got %d: %+v", len(steps), steps)
	}
	if steps[0].Type != "tool" || steps[0].ToolName != "read_file" {
		t.Fatalf("unexpected step 0: %+v", steps[0])
	}
	if steps[1].Type != "tool" || steps[1].ToolName != "git_diff" {
		t.Fatalf("unexpected step 1: %+v", steps[1])
	}
	if steps[2].Type != "llm" {
		t.Fatalf("expected llm synthesis step at index 2, got %+v", steps[2])
	}
	if steps[3].Type != "notify" {
		t.Fatalf("expected notify step at index 3 for 周报/提醒, got %+v", steps[3])
	}

	// Non-notify prompt without tools yields single llm step.
	simple := DistillWorkflowSteps("检查配置", "核对 env 变量", nil)
	if len(simple) != 1 || simple[0].Type != "llm" {
		t.Fatalf("expected 1 llm step for simple task, got %+v", simple)
	}
}
