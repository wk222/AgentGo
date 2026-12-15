package webshell

import (
	"encoding/json"
	"fmt"
	"sync"
)

// hub fans UI events out to every connected browser tab over SSE.
//
// Every frame carries a monotonic id. A tab that cannot keep up is still dropped
// (nothing may block the runtime), but its EventSource reconnects with
// Last-Event-ID and the hub replays what it missed from the recent history. Only
// when the gap is older than that history does the tab have to resync from the
// run log, which "stream:resync" announces.
type hub struct {
	mu      sync.Mutex
	clients map[*subscriber]struct{}
	seq     int64
	recent  []hubEvent
}

type subscriber struct {
	ch chan []byte
}

type hubEvent struct {
	seq   int64
	frame []byte
}

// subscriberBuffer is how many events a tab may lag behind live. A tab that falls
// further behind is dropped and catches up on reconnect.
const subscriberBuffer = 8192

// hubHistory bounds how far back a reconnecting tab can be compensated.
const hubHistory = 4096

// resyncEvent tells a client that its gap is larger than the history, so the run
// log (GetRunEvents) is the only way to catch up. Clients that do not know it
// ignore it, as they ignore any unknown event.
const resyncEvent = "stream:resync"

func newHub() *hub { return &hub{clients: map[*subscriber]struct{}{}} }

// subscribe returns a subscriber that first receives every event after afterSeq
// still in history, then the live ones. afterSeq 0 means "start from now", which
// is what a fresh tab asks for.
func (h *hub) subscribe(afterSeq int64) *subscriber {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := &subscriber{ch: make(chan []byte, subscriberBuffer)}
	if afterSeq > 0 {
		if len(h.recent) > 0 && afterSeq < h.recent[0].seq-1 {
			// The first event the tab missed is gone; say so before the ones we
			// still have, so the client knows to read the run log.
			s.ch <- resyncFrame(afterSeq, h.recent[0].seq)
		}
		for _, ev := range h.recent {
			if ev.seq > afterSeq {
				s.ch <- ev.frame
			}
		}
	}
	h.clients[s] = struct{}{}
	return s
}

func (h *hub) unsubscribe(s *subscriber) {
	h.mu.Lock()
	if _, ok := h.clients[s]; ok {
		delete(h.clients, s)
		close(s.ch)
	}
	h.mu.Unlock()
}

// publish encodes one event synchronously, so callers may reuse their payload
// afterwards, then queues it for every subscriber without blocking.
func (h *hub) publish(name string, data any) {
	payload, err := json.Marshal(struct {
		Name string `json:"name"`
		Data any    `json:"data"`
	}{name, data})
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.seq++
	ev := hubEvent{seq: h.seq, frame: sseFrame(h.seq, payload)}
	h.recent = append(h.recent, ev)
	if len(h.recent) > hubHistory {
		h.recent = append([]hubEvent(nil), h.recent[len(h.recent)-hubHistory:]...)
	}
	for s := range h.clients {
		select {
		case s.ch <- ev.frame:
		default:
			delete(h.clients, s)
			close(s.ch)
		}
	}
}

func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// sseFrame is one numbered SSE frame: the id is what a reconnecting EventSource
// sends back as Last-Event-ID.
func sseFrame(seq int64, payload []byte) []byte {
	return []byte(fmt.Sprintf("id: %d\ndata: %s\n\n", seq, payload))
}

// resyncFrame carries no id: it is not part of the numbered stream, and letting
// it move the browser's cursor would replay the wrong range next time.
func resyncFrame(afterSeq, oldest int64) []byte {
	payload, _ := json.Marshal(map[string]any{
		"name": resyncEvent,
		"data": map[string]any{"after_seq": afterSeq, "oldest_seq": oldest, "reason": "history_gap"},
	})
	return []byte("data: " + string(payload) + "\n\n")
}
