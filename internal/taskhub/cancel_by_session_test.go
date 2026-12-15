package taskhub

import (
	"context"
	"testing"
)

// Deleting a conversation stops the tasks it started, and only those.
func TestCancelBySessionStopsOnlyThatConversationsTasks(t *testing.T) {
	release := make(chan struct{})
	h := newTestHub(t, func(ctx context.Context, tk Task, emit func(Event)) error {
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	doomed, err := h.Start("manual", "s-doomed", "第一件事")
	if err != nil {
		t.Fatal(err)
	}
	kept, err := h.Start("manual", "s-kept", "第二件事")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both tasks to be running", func() bool { return len(h.Active()) == 2 })

	if n := h.CancelBySession("s-doomed"); n != 1 {
		t.Fatalf("cancelled %d tasks, want 1", n)
	}
	waitFor(t, "the doomed task to stop", func() bool {
		return statusOf(t, h, doomed.ID) == StatusCancelled
	})
	if got := statusOf(t, h, kept.ID); got != StatusRunning {
		t.Fatalf("the other conversation's task was stopped too: %s", got)
	}

	close(release)
	waitFor(t, "the kept task to finish", func() bool { return len(h.Active()) == 0 })
	if h.CancelBySession("") != 0 {
		t.Fatal("CancelBySession must ignore an empty session")
	}
}
