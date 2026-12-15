package webshell

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// parsedFrame is one SSE frame as a client reads it.
type parsedFrame struct {
	id   int64
	name string
	data map[string]any
}

func readFrames(t *testing.T, sub *subscriber) []parsedFrame {
	t.Helper()
	var out []parsedFrame
	for {
		select {
		case frame, open := <-sub.ch:
			if !open {
				return out
			}
			out = append(out, parseFrame(t, string(frame)))
		default:
			return out
		}
	}
}

func parseFrame(t *testing.T, frame string) parsedFrame {
	t.Helper()
	var p parsedFrame
	var data string
	for _, line := range strings.Split(strings.TrimSpace(frame), "\n") {
		switch {
		case strings.HasPrefix(line, "id: "):
			n, err := strconv.ParseInt(strings.TrimPrefix(line, "id: "), 10, 64)
			if err != nil {
				t.Fatalf("frame id: %v", err)
			}
			p.id = n
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		}
	}
	if data == "" {
		t.Fatalf("frame without data: %q", frame)
	}
	var wrapper struct {
		Name string         `json:"name"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(data), &wrapper); err != nil {
		t.Fatal(err)
	}
	p.name, p.data = wrapper.Name, wrapper.Data
	return p
}

// A tab that reconnects with the id it last saw gets exactly the events it missed.
func TestHubReplaysEventsAfterTheLastSeenID(t *testing.T) {
	h := newHub()
	for i := 1; i <= 3; i++ {
		h.publish("engine:event", map[string]any{"n": i})
	}

	sub := h.subscribe(1)
	defer h.unsubscribe(sub)
	got := readFrames(t, sub)
	if len(got) != 2 {
		t.Fatalf("replayed %d frames, want 2: %+v", len(got), got)
	}
	if got[0].id != 2 || got[1].id != 3 {
		t.Fatalf("replay ids = %d, %d", got[0].id, got[1].id)
	}
	if got[0].name != "engine:event" || got[0].data["n"] != float64(2) {
		t.Fatalf("replayed frame = %+v", got[0])
	}
}

// A fresh tab starts from now: it is not sent the history of a session it never
// watched.
func TestHubFreshSubscriberStartsLive(t *testing.T) {
	h := newHub()
	h.publish("engine:event", map[string]any{"n": 1})

	sub := h.subscribe(0)
	defer h.unsubscribe(sub)
	if got := readFrames(t, sub); len(got) != 0 {
		t.Fatalf("fresh subscriber got history: %+v", got)
	}

	h.publish("engine:event", map[string]any{"n": 2})
	got := readFrames(t, sub)
	if len(got) != 1 || got[0].id != 2 {
		t.Fatalf("live frame = %+v", got)
	}
}

// When the tab's gap is older than the history, it is told to read the run log
// instead of silently receiving an incomplete tail.
func TestHubAsksForResyncWhenTheGapPredatesHistory(t *testing.T) {
	h := newHub()
	total := hubHistory + 2
	for i := 1; i <= total; i++ {
		h.publish("engine:event", map[string]any{"n": i})
	}

	sub := h.subscribe(1) // the first two events are no longer retained
	defer h.unsubscribe(sub)
	got := readFrames(t, sub)
	if len(got) != hubHistory+1 {
		t.Fatalf("frames = %d, want %d", len(got), hubHistory+1)
	}
	if got[0].name != resyncEvent {
		t.Fatalf("first frame = %+v, want %s", got[0], resyncEvent)
	}
	if got[0].data["after_seq"] != float64(1) || got[0].data["reason"] != "history_gap" {
		t.Fatalf("resync frame = %+v", got[0].data)
	}
	// The retained tail still arrives, in order, so the client loses nothing that
	// the hub still has.
	if got[1].id != 3 || got[len(got)-1].id != int64(total) {
		t.Fatalf("retained range = %d..%d", got[1].id, got[len(got)-1].id)
	}
}

// A tab too slow to take the live stream is still dropped - the runtime may never
// block on a browser - and its numbering keeps going for the reconnect.
func TestHubDropsASlowSubscriberAndKeepsNumbering(t *testing.T) {
	h := newHub()
	h.subscribe(0) // never read: it falls behind and is dropped
	for i := 0; i < subscriberBuffer+1; i++ {
		h.publish("engine:event", map[string]any{"n": i})
	}
	if h.count() != 0 {
		t.Fatalf("slow subscriber kept: %d clients", h.count())
	}

	back := h.subscribe(int64(subscriberBuffer + 1))
	defer h.unsubscribe(back)
	got := readFrames(t, back)
	if len(got) != 0 {
		t.Fatalf("nothing was published after the cursor: %+v", got)
	}
	h.publish("engine:event", map[string]any{"n": "live"})
	got = readFrames(t, back)
	if len(got) != 1 || got[0].id != subscriberBuffer+2 {
		t.Fatalf("live after reconnect = %+v", got)
	}
}
