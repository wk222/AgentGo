// Package eventinbox is the kernel's durable inbox for external events:
// webhook fires, IM messages, monitor signals — anything the outside world
// pushes at the team. The semantics were proven in production:
//
//   - events are durable BEFORE anyone is woken: a crash mid-processing never
//     loses one, because nothing is considered handled until the consumer acks
//   - the cursor only moves forward by explicit ack, so bursts coalesce
//     naturally (one wake, many events read at once) and re-reading is cheap
//   - the wake path is a content-free marker log: watching it costs no tokens,
//     and the event text itself is only read when the consumer is awake
//
// Layout inside the data dir:
//
//	events.jsonl   event bodies, pruned to the TTL
//	events.log     wake markers `EVT <kind> seq=N`, no event content
//	events.seq     highest seq ever used (never reused after pruning)
//	events.cursor  the consumer's acked position
package eventinbox

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultTTL   = 7 * 24 * time.Hour
	TextRunes    = 1500
	ReadMax      = 20
	pruneEvery   = 50
	wakeLogMax   = 256 << 10
	WakePattern  = `^EVT `
	WakeFileName = "events.log"
)

// Event is one durable record. Kind is producer-defined (webhook, group_at,
// data_changed…); Fields carries whatever the producer knows.
type Event struct {
	Seq    int64          `json:"seq"`
	At     string         `json:"at"`
	Kind   string         `json:"kind"`
	Fields map[string]any `json:"fields,omitempty"`
	Text   string         `json:"text,omitempty"`
}

type Store struct {
	mu      sync.Mutex
	dir     string
	loaded  bool
	seq     int64
	appends int
	ttl     time.Duration
	now     func() time.Time
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: dir, ttl: DefaultTTL, now: time.Now}, nil
}

func (s *Store) LogPath() string { return filepath.Join(s.dir, WakeFileName) }

func (s *Store) path(name string) string { return filepath.Join(s.dir, name) }

func (s *Store) readInt(name string) int64 {
	b, err := os.ReadFile(s.path(name))
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n
}

func (s *Store) loadLocked() error {
	if s.loaded {
		return nil
	}
	s.seq = max(s.readInt("events.seq"), s.readInt("events.cursor"))
	for _, ev := range s.readAllLocked() {
		s.seq = max(s.seq, ev.Seq)
	}
	s.loaded = true
	return nil
}

// Append durably records the event and writes the wake marker. quiet events
// are stored but do not wake (a nightly signal can wait for the next patrol).
func (s *Store) Append(kind, text string, fields map[string]any, quiet bool) (int64, error) {
	if kind = strings.TrimSpace(kind); kind == "" {
		return 0, fmt.Errorf("事件需要 kind")
	}
	if runes := []rune(text); len(runes) > TextRunes {
		text = string(runes[:TextRunes])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return 0, err
	}
	s.seq++
	ev := Event{Seq: s.seq, At: s.now().Format(time.RFC3339), Kind: kind, Fields: fields, Text: text}
	raw, _ := json.Marshal(ev)
	f, err := os.OpenFile(s.path("events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	_, werr := f.WriteString(string(raw) + "\n")
	cerr := f.Close()
	if werr != nil {
		return 0, werr
	}
	if cerr != nil {
		return 0, cerr
	}
	if err := os.WriteFile(s.path("events.seq"), []byte(strconv.FormatInt(s.seq, 10)), 0o644); err != nil {
		return 0, err
	}
	if !quiet {
		if err := s.appendWakeLocked(kind, s.seq); err != nil {
			return 0, err
		}
	}
	s.appends++
	if s.appends%pruneEvery == 0 {
		s.pruneLocked()
	}
	return s.seq, nil
}

func (s *Store) appendWakeLocked(kind string, seq int64) error {
	if fi, err := os.Stat(s.LogPath()); err == nil && fi.Size() > wakeLogMax {
		// The log is only a wake signal — rotate ruthlessly, content lives in jsonl.
		_ = os.Remove(s.LogPath())
	}
	f, err := os.OpenFile(s.LogPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "EVT %s seq=%d\n", kind, seq)
	return err
}

// Unread returns up to max events after the cursor, plus the cursor and the
// latest seq (so the caller can tell whether more remain).
func (s *Store) Unread(maxN int) ([]Event, int64, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, 0, 0, err
	}
	cursor := s.readInt("events.cursor")
	latest := s.seq
	var out []Event
	for _, ev := range s.readAllLocked() {
		if ev.Seq <= cursor {
			continue
		}
		out = append(out, ev)
		if len(out) >= maxN {
			break
		}
	}
	return out, cursor, latest, nil
}

// Ack moves the cursor forward — never backward, so a stale ack can never
// resurrect processed events.
func (s *Store) Ack(upto int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.readInt("events.cursor")
	if upto > cur {
		cur = upto
		if err := os.WriteFile(s.path("events.cursor"), []byte(strconv.FormatInt(cur, 10)), 0o644); err != nil {
			return cur, err
		}
	}
	return cur, nil
}

func (s *Store) readAllLocked() []Event {
	f, err := os.Open(s.path("events.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev Event
		if json.Unmarshal([]byte(line), &ev) == nil {
			out = append(out, ev)
		}
	}
	return out
}

// pruneLocked drops events older than the TTL. Seq numbers never recycle:
// events.seq is monotonic regardless.
func (s *Store) pruneLocked() {
	cut := s.now().Add(-s.ttl)
	var kept []Event
	dropped := false
	for _, ev := range s.readAllLocked() {
		at, err := time.Parse(time.RFC3339, ev.At)
		if err == nil && at.Before(cut) {
			dropped = true
			continue
		}
		kept = append(kept, ev)
	}
	if !dropped {
		return
	}
	var b strings.Builder
	for _, ev := range kept {
		raw, _ := json.Marshal(ev)
		b.WriteString(string(raw) + "\n")
	}
	_ = os.WriteFile(s.path("events.jsonl"), []byte(b.String()), 0o644)
}
