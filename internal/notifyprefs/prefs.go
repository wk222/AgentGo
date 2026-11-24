// Package notifyprefs holds what a person has said about being messaged on their own: the hours
// they do not want to be disturbed in, and in plain words which pushes they do or do not want.
// Scheduled runs that would reach a phone chat read it first.
package notifyprefs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MaxNoteRunes bounds the note: it is added to every scheduled run's prompt, so it must stay short.
const MaxNoteRunes = 400

// Prefs is the person's wishes about proactive messages.
type Prefs struct {
	// QuietStart and QuietEnd are local clock times ("22:00", "07:00"); both or neither. The window
	// may cross midnight.
	QuietStart string `json:"quiet_start,omitempty"`
	QuietEnd   string `json:"quiet_end,omitempty"`
	// Note says in plain words what to send and what not to ("只要周报和出错提醒，天气不用发").
	Note string `json:"note,omitempty"`
}

// Empty reports whether nothing has been asked for.
func (p Prefs) Empty() bool {
	return p.QuietStart == "" && p.QuietEnd == "" && strings.TrimSpace(p.Note) == ""
}

// clock reads "H:MM" or "HH:MM" (also with the full-width colon) as minutes after midnight.
func clock(s string) (int, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "：", ":")
	h, m, ok := strings.Cut(s, ":")
	if !ok || len(m) != 2 || len(h) < 1 || len(h) > 2 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

func fmtClock(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

// Normalize validates the preferences and returns them in their stored form ("7:00" becomes "07:00").
func (p Prefs) Normalize() (Prefs, error) {
	out := Prefs{Note: strings.TrimSpace(p.Note)}
	if n := len([]rune(out.Note)); n > MaxNoteRunes {
		return Prefs{}, fmt.Errorf("the note is %d characters; keep it under %d", n, MaxNoteRunes)
	}
	start, end := strings.TrimSpace(p.QuietStart), strings.TrimSpace(p.QuietEnd)
	if (start == "") != (end == "") {
		return Prefs{}, errors.New("quiet hours need both a start and an end (HH:MM)")
	}
	if start == "" {
		return out, nil
	}
	s, ok1 := clock(start)
	e, ok2 := clock(end)
	if !ok1 || !ok2 {
		return Prefs{}, fmt.Errorf("quiet hours %q-%q must be clock times like 22:00 and 07:00", start, end)
	}
	if s == e {
		return Prefs{}, errors.New("quiet hours start and end are the same time, which would mean no hours or all of them; pick two different times")
	}
	out.QuietStart, out.QuietEnd = fmtClock(s), fmtClock(e)
	return out, nil
}

// QuietUntil reports whether `now` falls inside the quiet hours and, if so, when they end.
func (p Prefs) QuietUntil(now time.Time) (time.Time, bool) {
	s, ok1 := clock(p.QuietStart)
	e, ok2 := clock(p.QuietEnd)
	if !ok1 || !ok2 || s == e {
		return time.Time{}, false
	}
	cur := now.Hour()*60 + now.Minute()
	dayOffset := 0
	switch {
	case s < e:
		if cur < s || cur >= e {
			return time.Time{}, false
		}
	default: // the window crosses midnight
		if cur >= e && cur < s {
			return time.Time{}, false
		}
		if cur >= s {
			dayOffset = 1
		}
	}
	return time.Date(now.Year(), now.Month(), now.Day()+dayOffset, e/60, e%60, 0, 0, now.Location()), true
}

// Describe says the preferences in one plain sentence per item; empty when there are none.
func (p Prefs) Describe() string {
	var parts []string
	if p.QuietStart != "" && p.QuietEnd != "" {
		parts = append(parts, fmt.Sprintf("%s 到 %s 不要打扰", p.QuietStart, p.QuietEnd))
	}
	if note := strings.TrimSpace(p.Note); note != "" {
		parts = append(parts, note)
	}
	return strings.Join(parts, "；")
}

// Store keeps the preferences in a small JSON file the person can also edit by hand. It is read on
// every use, so an edit takes effect without a restart.
type Store struct {
	path string
	mu   sync.Mutex
}

// Open returns a store backed by path; the file need not exist yet.
func Open(path string) *Store { return &Store{path: path} }

// Get returns the stored preferences. A missing or unreadable file means "no preferences": a damaged
// file must not stop scheduled work, and Set will replace it.
func (s *Store) Get() Prefs {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return Prefs{}
	}
	var p Prefs
	if json.Unmarshal(raw, &p) != nil {
		return Prefs{}
	}
	if n, err := p.Normalize(); err == nil {
		return n
	}
	return Prefs{}
}

// Set replaces the stored preferences with p (validated). An empty p removes the file.
func (s *Store) Set(p Prefs) (Prefs, error) {
	n, err := p.Normalize()
	if err != nil {
		return Prefs{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if n.Empty() {
		if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return Prefs{}, err
		}
		return n, nil
	}
	raw, err := json.MarshalIndent(n, "", "  ")
	if err != nil {
		return Prefs{}, err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return Prefs{}, err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return Prefs{}, err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return Prefs{}, err
	}
	return n, nil
}
