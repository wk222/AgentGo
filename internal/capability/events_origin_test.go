package capability

import (
	"context"
	"testing"

	"agentgo/internal/matrixcore"
)

// The chain tag is what makes the depth limit enforceable: an event has to say
// which run published it, or every event arrives at depth 0 and a chain of
// follow-ups can never be told apart from a person's own workflow.
func TestWorkflowDoneCarriesTheChainOfTheRunThatPublishedIt(t *testing.T) {
	bus := NewBus()
	var got []Event
	bus.Subscribe(func(ev Event) { got = append(got, ev) })

	chain := matrixcore.WithOrigin(context.Background(), matrixcore.Origin{RootID: "r1", Depth: 1})
	bus.PublishWorkflowDone(chain, "s", "wf", "out")
	if len(got) != 1 {
		t.Fatalf("%d events", len(got))
	}
	if got[0].Payload[matrixcore.KeyRoot] != "r1" || got[0].Payload[matrixcore.KeyDepth] != "1" {
		t.Fatalf("chain tags missing: %v", got[0].Payload)
	}
	if got[0].Payload["output"] != "out" {
		t.Fatalf("output lost: %v", got[0].Payload)
	}

	// A plain human-driven run has no chain to belong to and starts one.
	bus.PublishWorkflowDone(context.Background(), "s", "wf", "out")
	if got[1].Payload[matrixcore.KeyRoot] != "" || got[1].Payload[matrixcore.KeyDepth] != "" {
		t.Fatalf("a context without origin was stamped: %v", got[1].Payload)
	}
}
