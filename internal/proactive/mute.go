package proactive

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// MuteRule records a pattern or candidate key the user asked not to be prompted about again.
type MuteRule struct {
	Key   string `json:"key"`
	Label string `json:"label,omitempty"`
	At    int64  `json:"at"`
}

// MuteStore persists muted keys atomically in dataDir/proactive/muted.json.
type MuteStore struct {
	mu   sync.Mutex
	path string
	now  func() time.Time
}

// NewMuteStore opens (or prepares) dataDir/proactive/muted.json. Empty dataDir yields a no-op store.
func NewMuteStore(dataDir string) *MuteStore {
	s := &MuteStore{now: time.Now}
	if strings.TrimSpace(dataDir) != "" {
		s.path = filepath.Join(dataDir, "proactive", "muted.json")
	}
	return s
}

func (s *MuteStore) readLocked() []MuteRule {
	if s == nil || s.path == "" {
		return nil
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil
	}
	var rules []MuteRule
	if json.Unmarshal(data, &rules) != nil {
		return nil
	}
	return rules
}

func (s *MuteStore) writeLocked(rules []MuteRule) error {
	if s == nil || s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	sort.Slice(rules, func(i, j int) bool {
		if rules[i].At != rules[j].At {
			return rules[i].At > rules[j].At
		}
		return rules[i].Key < rules[j].Key
	})
	b, err := json.MarshalIndent(rules, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// IsMuted reports whether key is currently muted.
func (s *MuteStore) IsMuted(key string) bool {
	key = strings.TrimSpace(key)
	if s == nil || s.path == "" || key == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.readLocked() {
		if r.Key == key {
			return true
		}
	}
	return false
}

// Mute adds or updates a mute rule for key.
func (s *MuteStore) Mute(key, label string) error {
	key = strings.TrimSpace(key)
	if s == nil || s.path == "" || key == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rules := s.readLocked()
	now := s.now().Unix()
	for i := range rules {
		if rules[i].Key == key {
			if strings.TrimSpace(label) != "" {
				rules[i].Label = strings.TrimSpace(label)
			}
			rules[i].At = now
			return s.writeLocked(rules)
		}
	}
	rules = append(rules, MuteRule{Key: key, Label: strings.TrimSpace(label), At: now})
	return s.writeLocked(rules)
}

// Unmute removes the mute rule for key.
func (s *MuteStore) Unmute(key string) error {
	key = strings.TrimSpace(key)
	if s == nil || s.path == "" || key == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rules := s.readLocked()
	kept := rules[:0]
	changed := false
	for _, r := range rules {
		if r.Key == key {
			changed = true
			continue
		}
		kept = append(kept, r)
	}
	if !changed {
		return nil
	}
	return s.writeLocked(kept)
}

// List returns all active mute rules, newest first.
func (s *MuteStore) List() []MuteRule {
	if s == nil || s.path == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLocked()
}
