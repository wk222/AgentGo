package agent

import (
	"context"
	"strings"
	"testing"
)

const steerText = "改成只改 a.txt"

func say(text string) map[string]any { return map[string]any{"role": "assistant", "content": text} }

// toolResults counts the tool results a request carries, which tells a script how far the run has got.
func toolResults(body string) int {
	return strings.Count(body, `"role":"tool"`) + strings.Count(body, `"role": "tool"`)
}

// What the person writes to a run in progress is read when the turn ends: the model gets one more request
// that carries it.
func TestASteerSentDuringATurnIsReadWhenTheTurnEnds(t *testing.T) {
	rig := newTurnEndRig(t, steerText, func(body string) map[string]any {
		switch {
		case strings.Contains(body, "用户执行中途纠偏指引"):
			return say("好的，只改 a.txt。")
		case hasToolResult(body):
			return say("已完成。")
		default:
			return toolCallMsg("note_progress", "{}")
		}
	})
	ctx, cancel := entryParent(t)
	defer cancel()

	res, err := rig.generate(ctx, "做这件事")
	if err != nil {
		t.Fatal(err)
	}
	bodies := rig.up.Bodies()
	if len(bodies) != 3 {
		t.Fatalf("the model saw %d requests, want 3 (the call, the answer, the steer)", len(bodies))
	}
	if !strings.Contains(bodies[2], steerText) {
		t.Errorf("the steer is not in the last request")
	}
	if !strings.Contains(res.Content, "只改 a.txt") {
		t.Errorf("the answer to the steer is not in the result: %q", res.Content)
	}
}

// A turn that stops for an approval and goes on ends in the resumed leg. A steer queued before the stop is
// still the person's instruction when that leg ends.
func TestASteerSentBeforeAnApprovalIsReadWhenTheResumedTurnEnds(t *testing.T) {
	rig := newTurnEndRig(t, steerText, func(body string) map[string]any {
		switch {
		case strings.Contains(body, "用户执行中途纠偏指引"):
			return say("好的，只改 a.txt。")
		case toolResults(body) == 0:
			return toolCallMsg("note_progress", "{}")
		case toolResults(body) == 1:
			return toolCallMsg("apply_pending_change", "{}")
		default:
			return say("已完成。")
		}
	})
	ctx, cancel := entryParent(t)
	defer cancel()

	paused, err := rig.generate(ctx, "做这件事")
	if err != nil || paused.PendingApproval == nil {
		t.Fatalf("the turn did not stop for the approval: %+v %v", paused, err)
	}
	res, err := rig.approve(ctx, paused.PendingApproval)
	if err != nil {
		t.Fatal(err)
	}
	if rig.applied.Load() != 1 {
		t.Fatalf("the approved change ran %d times", rig.applied.Load())
	}
	bodies := rig.up.Bodies()
	last := bodies[len(bodies)-1]
	if !strings.Contains(last, steerText) {
		t.Errorf("the steer queued before the approval never reached the model; it saw %d requests", len(bodies))
	}
	if !strings.Contains(res.Content, "只改 a.txt") {
		t.Errorf("the answer to the steer is not in the result: %q", res.Content)
	}
}

// What a turn left unread is about that turn. A turn that was stopped with a steer waiting must not hand it to
// the next one.
func TestASteerLeftByAStoppedTurnIsNotReadByTheNextTurn(t *testing.T) {
	var stop context.CancelFunc
	rig := newTurnEndRig(t, steerText, func(body string) map[string]any {
		if strings.Contains(body, "用户执行中途纠偏指引") {
			return say("读到了一条不该读到的纠偏。")
		}
		if hasToolResult(body) {
			return say("已完成。")
		}
		return toolCallMsg("note_progress", "{}")
	})
	first, cancelFirst := entryParent(t)
	first, stop = context.WithCancel(first)
	defer cancelFirst()
	rig.afterNote = func() { stop() } // the person presses stop right after writing the steer

	if _, err := rig.generate(first, "第一件事"); err == nil {
		t.Fatal("the stopped turn reported success")
	}
	rig.afterNote = nil
	before := len(rig.up.Bodies())

	second, cancel := entryParent(t)
	defer cancel()
	rig.steer = ""
	res, err := rig.generate(second, "第二件事")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range rig.up.Bodies()[before:] {
		if strings.Contains(body, steerText) {
			t.Fatalf("the next turn was handed the steer of the stopped one")
		}
	}
	if strings.Contains(res.Content, "不该读到") {
		t.Fatalf("the next turn answered a steer it was never given: %q", res.Content)
	}
}

// The resumed leg of a turn gets what the first leg gets when it ends: a reply that is only a tool call written
// as text did not run anything, so the model is told so and asked to call the tool properly.
func TestAResumedTurnThatEndsOnATextToolCallIsAskedAgain(t *testing.T) {
	const written = "现在继续。\n\n[Tool call: apply_pending_change]\n{}"
	rig := newTurnEndRig(t, "", func(body string) map[string]any {
		switch {
		case strings.Contains(body, "系统续接"):
			return say("明白，改用真正的工具调用。")
		case hasToolResult(body):
			return say(written)
		default:
			return toolCallMsg("apply_pending_change", "{}")
		}
	})
	ctx, cancel := entryParent(t)
	defer cancel()

	paused, err := rig.generate(ctx, "做这件事")
	if err != nil || paused.PendingApproval == nil {
		t.Fatalf("the turn did not stop for the approval: %+v %v", paused, err)
	}
	res, err := rig.approve(ctx, paused.PendingApproval)
	if err != nil {
		t.Fatal(err)
	}
	bodies := rig.up.Bodies()
	if len(bodies) != 3 {
		t.Fatalf("the model saw %d requests, want 3 (the call, the written call, the reminder)", len(bodies))
	}
	if !strings.Contains(bodies[2], "文字不会被执行") || !strings.Contains(bodies[2], "apply_pending_change") {
		t.Errorf("the reminder does not say what went wrong")
	}
	if !strings.Contains(res.Content, "改用真正的工具调用") {
		t.Errorf("the model's answer to the reminder is not in the result: %q", res.Content)
	}
}

// The same for the promise: a resumed turn that ends on "now I will write the file" without doing it.
func TestAResumedTurnThatEndsOnAPromiseIsAskedAgain(t *testing.T) {
	rig := newTurnEndRig(t, "", func(body string) map[string]any {
		switch {
		case strings.Contains(body, "系统续接"):
			return say("已经写入。")
		case hasToolResult(body):
			return say("审批通过，改动已应用。\n\n现在将结果写入 summary.txt。")
		default:
			return toolCallMsg("apply_pending_change", "{}")
		}
	})
	ctx, cancel := entryParent(t)
	defer cancel()

	paused, err := rig.generate(ctx, "做这件事")
	if err != nil || paused.PendingApproval == nil {
		t.Fatalf("the turn did not stop for the approval: %+v %v", paused, err)
	}
	res, err := rig.approve(ctx, paused.PendingApproval)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(rig.up.Bodies()); n != 3 {
		t.Fatalf("the model saw %d requests, want 3 (the call, the promise, the reminder)", n)
	}
	if !strings.Contains(res.Content, "已经写入") {
		t.Errorf("the model's answer to the reminder is not in the result: %q", res.Content)
	}
}
