package eventinbox

import (
	"os"
	"strings"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAppendReadAckRoundtrip(t *testing.T) {
	s := open(t)
	seq1, err := s.Append("webhook", "部署完成", map[string]any{"env": "prod"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append("group_at", "叫助理看看", nil, false); err != nil {
		t.Fatal(err)
	}
	evs, cursor, latest, err := s.Unread(ReadMax)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 || cursor != 0 || latest != seq1+1 {
		t.Fatalf("want 2 unread, cursor 0, latest %d; got %d/%d/%d", seq1+1, len(evs), cursor, latest)
	}
	if evs[0].Kind != "webhook" || evs[0].Fields["env"] != "prod" {
		t.Fatalf("fields must roundtrip: %+v", evs[0])
	}
	if _, err := s.Ack(evs[len(evs)-1].Seq); err != nil {
		t.Fatal(err)
	}
	evs, _, _, _ = s.Unread(ReadMax)
	if len(evs) != 0 {
		t.Fatalf("acked events must not reappear, got %d", len(evs))
	}
}

func TestCursorNeverMovesBackward(t *testing.T) {
	s := open(t)
	_, _ = s.Append("webhook", "a", nil, false)
	_, _ = s.Append("webhook", "b", nil, false)
	_, _ = s.Ack(2)
	cur, _ := s.Ack(1) // a stale ack
	if cur != 2 {
		t.Fatalf("cursor must never regress, got %d", cur)
	}
}

func TestSurvivesReopenMidProcessing(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	seq, _ := s.Append("webhook", "崩溃前到的事件", nil, false)
	// Crash before any ack: reopen — the event must still be unread.
	s2, _ := Open(dir)
	evs, _, _, err := s2.Unread(ReadMax)
	if err != nil || len(evs) != 1 || evs[0].Seq != seq {
		t.Fatalf("unacked events must survive a restart: %v %+v", err, evs)
	}
}

func TestQuietEventsDoNotWriteWakeMarker(t *testing.T) {
	s := open(t)
	_, _ = s.Append("data_changed", "夜里更新", nil, true)
	if raw, err := os.ReadFile(s.LogPath()); err == nil && len(raw) > 0 {
		t.Fatalf("quiet events must not wake, log has %q", raw)
	}
	_, _ = s.Append("webhook", "白天的事", nil, false)
	raw, _ := os.ReadFile(s.LogPath())
	if !strings.Contains(string(raw), "EVT webhook") {
		t.Fatalf("loud events must wake, log has %q", raw)
	}
}

func TestTextTruncatedToBudget(t *testing.T) {
	s := open(t)
	long := strings.Repeat("长", TextRunes+100)
	_, _ = s.Append("webhook", long, nil, false)
	evs, _, _, _ := s.Unread(ReadMax)
	if len([]rune(evs[0].Text)) != TextRunes {
		t.Fatalf("text must be truncated to %d runes, got %d", TextRunes, len([]rune(evs[0].Text)))
	}
}

func TestTTLPrunesButSeqDoesNotRecycle(t *testing.T) {
	s := open(t)
	s.ttl = time.Hour
	s.now = func() time.Time { return time.Unix(1000, 0) }
	old, _ := s.Append("webhook", "旧事件", nil, true)
	s.now = time.Now
	// Force a prune cycle.
	s.appends = pruneEvery - 1
	fresh, _ := s.Append("webhook", "新事件", nil, true)
	if fresh <= old {
		t.Fatal("seq must be monotonic across pruning")
	}
	evs, _, _, _ := s.Unread(ReadMax)
	for _, ev := range evs {
		if ev.Text == "旧事件" {
			t.Fatal("expired events must be pruned")
		}
	}
}
