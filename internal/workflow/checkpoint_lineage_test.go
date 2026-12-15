package workflow

import (
	"context"
	"strings"
	"testing"
)

// twoPauses is a run that stops twice: once at a1, once at a2.
func twoPauses() Definition {
	return Definition{
		ID: "two-pauses", Name: "two-pauses",
		Nodes: []Node{
			{ID: "n1", Type: "input"},
			{ID: "a1", Type: "ask_user", Prompt: "first?"},
			{ID: "a2", Type: "ask_user", Prompt: "second?"},
			{ID: "n4", Type: "output"},
		},
		Edges: []Edge{
			{From: "n1", To: "a1"},
			{From: "a1", To: "a2"},
			{From: "a2", To: "n4"},
		},
	}
}

func lineageRunContext(store *memCheckPointStore) RunContext {
	return RunContext{
		Vars: NewVarBag(), CheckPointStore: store,
		RunID: "r1", CheckPointID: CheckpointID("two-pauses", "r1"), Input: "in",
	}
}

func TestCheckpointLineageRecordsEveryPause(t *testing.T) {
	ctx := context.Background()
	store := &memCheckPointStore{m: make(map[string][]byte)}
	def := twoPauses()
	rc := lineageRunContext(store)

	_, err := Execute(ctx, def, rc)
	ie, ok := AsInterrupt(err)
	if !ok {
		t.Fatalf("want an interrupt, got %v", err)
	}
	entries, err := LoadLineage(ctx, store, rc.CheckPointID)
	if err != nil || len(entries) != 1 {
		t.Fatalf("lineage after the first pause = %v (%v)", entries, err)
	}
	if entries[0].Generation != 1 || entries[0].InterruptID != ie.InterruptID || entries[0].Kind != string(InterruptAskUser) {
		t.Fatalf("first entry = %+v, want generation 1 of kind ask_user with the run's interrupt id", entries[0])
	}
	if entries[0].CheckPointID != rc.CheckPointID+":gen-1" {
		t.Fatalf("generation key = %q", entries[0].CheckPointID)
	}
	gen1, ok, _ := store.Get(ctx, entries[0].CheckPointID)
	if !ok || len(gen1) == 0 {
		t.Fatal("the generation must hold its own copy of the checkpoint")
	}

	// The normal resume path is unchanged: it reads and writes the run's own slot.
	out, err := ResumeExecute(ctx, def, rc, ie.InterruptID, waitResumeData{Payload: "one"})
	if _, ok := AsInterrupt(err); !ok {
		t.Fatalf("want the second pause, got out=%q err=%v", out, err)
	}
	entries, err = LoadLineage(ctx, store, rc.CheckPointID)
	if err != nil || len(entries) != 2 {
		t.Fatalf("lineage after the second pause = %v (%v)", entries, err)
	}
	if entries[1].Parent != 0 {
		t.Fatalf("a normal resume is not a branch, got parent %d", entries[1].Parent)
	}

	// The first generation is still the state of the first pause.
	again, _, _ := store.Get(ctx, entries[0].CheckPointID)
	if string(again) != string(gen1) {
		t.Fatal("an earlier generation must not change when the run moves on")
	}
}

func TestResumeFromGenerationTravelsBack(t *testing.T) {
	ctx := context.Background()
	store := &memCheckPointStore{m: make(map[string][]byte)}
	def := twoPauses()
	rc := lineageRunContext(store)

	_, err := Execute(ctx, def, rc)
	first, ok := AsInterrupt(err)
	if !ok {
		t.Fatalf("want an interrupt, got %v", err)
	}
	if _, err := ResumeExecute(ctx, def, rc, first.InterruptID, waitResumeData{Payload: "one"}); err == nil {
		t.Fatal("want the second pause")
	} else if _, ok := AsInterrupt(err); !ok {
		t.Fatalf("want the second pause, got %v", err)
	}

	// Go back to the first pause and answer it differently: the run must stop at
	// the second question again, not skip it.
	_, err = ResumeFromGeneration(ctx, def, rc, 1, waitResumeData{Payload: "other"})
	second, ok := AsInterrupt(err)
	if !ok {
		t.Fatalf("time travel must reach the second pause again, got %v", err)
	}

	entries, err := LoadLineage(ctx, store, rc.CheckPointID)
	if err != nil || len(entries) != 3 {
		t.Fatalf("lineage after time travel = %v (%v)", entries, err)
	}
	last := entries[2]
	if last.Generation != 3 || last.Parent != 1 {
		t.Fatalf("the new pause must record where it came from, got %+v", last)
	}
	if last.InterruptID == "" {
		t.Fatalf("the new pause needs an interrupt id, got %+v", last)
	}

	// The run's own slot moved on, so the normal resume still works.
	out, err := ResumeExecute(ctx, def, rc, second.InterruptID, waitResumeData{Payload: "two"})
	if err != nil || out != "two" {
		t.Fatalf("out=%q err=%v", out, err)
	}
}

func TestResumeFromUnknownGenerationFails(t *testing.T) {
	ctx := context.Background()
	store := &memCheckPointStore{m: make(map[string][]byte)}
	def := twoPauses()
	rc := lineageRunContext(store)
	if _, err := Execute(ctx, def, rc); err == nil {
		t.Fatal("want an interrupt")
	}
	_, err := ResumeFromGeneration(ctx, def, rc, 7, waitResumeData{Payload: "x"})
	if err == nil {
		t.Fatal("an unknown generation must fail")
	}
	if want := "generation 7 is not in the lineage"; !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to mention %q", err, want)
	}
}
