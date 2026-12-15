package workflow

import (
	"context"
	"testing"
)

func TestAskUserCheckpointResume(t *testing.T) {
	store := &memCheckPointStore{m: make(map[string][]byte)}
	def := Definition{
		ID: "ask-cp", Name: "ask-cp",
		Nodes: []Node{
			{ID: "n1", Type: "input"},
			{ID: "n2", Type: "ask_user", Prompt: "Your name?"},
			{ID: "n3", Type: "output"},
		},
		Edges: []Edge{{From: "n1", To: "n2"}, {From: "n2", To: "n3"}},
	}
	rc := &RunContext{
		Vars: NewVarBag(), CheckPointStore: store,
		RunID: "r1", CheckPointID: CheckpointID("ask-cp", "r1"), Input: "in",
	}
	_, err := Execute(context.Background(), def, *rc)
	ie, ok := AsInterrupt(err)
	if !ok {
		t.Fatalf("want interrupt err=%v", err)
	}
	out, err := ResumeExecute(context.Background(), def, *rc, ie.InterruptID, waitResumeData{Payload: "Alice"})
	if err != nil || out != "Alice" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

// A pause is not a failure: the host turns node_error into a failed step, a
// proactive signal and an attention event, while a paused node runs again on
// resume.
func TestAskUserPauseIsNotANodeError(t *testing.T) {
	store := &memCheckPointStore{m: make(map[string][]byte)}
	def := Definition{
		ID: "ask-pause", Name: "ask-pause",
		Nodes: []Node{
			{ID: "n1", Type: "input"},
			{ID: "n2", Type: "ask_user", Prompt: "Your name?"},
			{ID: "n3", Type: "output"},
		},
		Edges: []Edge{{From: "n1", To: "n2"}, {From: "n2", To: "n3"}},
	}
	log := &eventLog{}
	rc := RunContext{
		Vars: NewVarBag(), CheckPointStore: store,
		RunID: "r1", CheckPointID: CheckpointID("ask-pause", "r1"), Input: "in",
		OnEvent: log.add,
	}
	_, err := Execute(context.Background(), def, rc)
	if _, ok := AsInterrupt(err); !ok {
		t.Fatalf("want an interrupt, got %v", err)
	}
	if log.count("node_pause") != 1 || log.count("node_error") != 0 {
		t.Fatalf("a pause must report node_pause, not node_error: pause=%d error=%d",
			log.count("node_pause"), log.count("node_error"))
	}
}
