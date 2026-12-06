package proactive

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxUserPropositions = 50

// UserProposition is one inferred belief about the user's goals, habits, preferences,
// domain knowledge, or active progress, carrying confidence and decay horizon.
type UserProposition struct {
	ID          string   `json:"id"`
	Category    string   `json:"category"` // goal | habit | preference | knowledge | progress
	Statement   string   `json:"statement"`
	Confidence  float64  `json:"confidence"`
	DecayDays   float64  `json:"decay_days"`
	Evidence    []string `json:"evidence,omitempty"`
	CreatedAt   int64    `json:"created_at"`
	UpdatedAt   int64    `json:"updated_at"`
	FeedbackPos int      `json:"feedback_pos,omitempty"`
	FeedbackNeg int      `json:"feedback_neg,omitempty"`
	Pinned      bool     `json:"pinned,omitempty"`
}

// UserModel holds inferred propositions about the user state.
type UserModel struct {
	UpdatedAt    int64             `json:"updated_at"`
	Propositions []UserProposition `json:"propositions"`
}

// UserModelStore persists UserModel atomically and handles decay + feedback updates.
type UserModelStore struct {
	mu   sync.Mutex
	path string
}

// NewUserModelStore opens or prepares dataDir/proactive/user_model.json.
func NewUserModelStore(dataDir string) *UserModelStore {
	s := &UserModelStore{}
	if strings.TrimSpace(dataDir) != "" {
		s.path = filepath.Join(dataDir, "proactive", "user_model.json")
	}
	return s
}

func defaultDecayDays(cat string) float64 {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "goal", "progress":
		return 7
	case "knowledge":
		return 21
	default: // habit, preference
		return 45
	}
}

func normalizePropCategory(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "goal", "habit", "preference", "knowledge", "progress":
		return strings.ToLower(strings.TrimSpace(cat))
	default:
		return "progress"
	}
}

func makePropID(cat, stmt string) string {
	norm := strings.ToLower(strings.Join(strings.Fields(stmt), " "))
	sum := sha256.Sum256([]byte(cat + "|" + norm))
	return "up-" + hex.EncodeToString(sum[:])[:10]
}

func (s *UserModelStore) readLocked() UserModel {
	if s.path == "" {
		return UserModel{}
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		return UserModel{}
	}
	var m UserModel
	if json.Unmarshal(b, &m) != nil {
		return UserModel{}
	}
	return m
}

func (s *UserModelStore) writeLocked(m UserModel) error {
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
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

// EffectiveConfidence computes time-decayed confidence without mutating stored base confidence.
func EffectiveConfidence(p UserProposition, now time.Time) float64 {
	if p.Pinned || p.UpdatedAt == 0 {
		return clampUnit(p.Confidence)
	}
	decay := p.DecayDays
	if decay <= 0 {
		decay = defaultDecayDays(p.Category)
	}
	ageDays := now.Sub(time.Unix(p.UpdatedAt, 0)).Hours() / 24.0
	if ageDays <= 0 {
		return clampUnit(p.Confidence)
	}
	return clampUnit(p.Confidence * math.Exp(-ageDays/decay))
}

// Load returns the UserModel with effective time decay applied and weak expired propositions pruned.
func (s *UserModelStore) Load(now time.Time) UserModel {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.readLocked()
	kept := make([]UserProposition, 0, len(m.Propositions))
	for _, p := range m.Propositions {
		eff := EffectiveConfidence(p, now)
		if !p.Pinned && eff < 0.15 {
			continue
		}
		p.Confidence = eff
		kept = append(kept, p)
	}
	sortPropositions(kept)
	m.Propositions = kept
	return m
}

// Upsert merges incoming propositions into the stored UserModel, reinforcing matching ones.
func (s *UserModelStore) Upsert(props []UserProposition, now time.Time) (UserModel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ts := now.Unix()
	m := s.readLocked()

	for _, in := range props {
		stmt := truncate(oneLine(in.Statement), 160)
		if stmt == "" {
			continue
		}
		cat := normalizePropCategory(in.Category)
		id := strings.TrimSpace(in.ID)
		if id == "" {
			id = makePropID(cat, stmt)
		}
		conf := in.Confidence
		if conf <= 0 {
			conf = 0.6
		}
		conf = clampUnit(conf)
		decay := in.DecayDays
		if decay <= 0 {
			decay = defaultDecayDays(cat)
		}

		idx := -1
		for i, existing := range m.Propositions {
			if existing.ID == id || (existing.Category == cat && TaskSimilarity(existing.Statement, stmt) >= 0.65) {
				idx = i
				break
			}
		}
		if idx >= 0 {
			cur := m.Propositions[idx]
			// Smoothly reinforce confidence on repeated evidence.
			cur.Confidence = clampUnit(math.Max(cur.Confidence, conf) + 0.05)
			if cur.Confidence > 0.99 {
				cur.Confidence = 0.99
			}
			cur.UpdatedAt = ts
			cur.Evidence = mergeStrings(cur.Evidence, in.Evidence, 12)
			m.Propositions[idx] = cur
		} else {
			m.Propositions = append(m.Propositions, UserProposition{
				ID:         id,
				Category:   cat,
				Statement:  stmt,
				Confidence: conf,
				DecayDays:  decay,
				Evidence:   mergeStrings(nil, in.Evidence, 12),
				CreatedAt:  ts,
				UpdatedAt:  ts,
				Pinned:     in.Pinned,
			})
		}
	}

	// Prune stale low-confidence entries when trimming cap.
	kept := m.Propositions[:0]
	for _, p := range m.Propositions {
		if !p.Pinned && EffectiveConfidence(p, now) < 0.15 {
			continue
		}
		kept = append(kept, p)
	}
	sortPropositions(kept)
	if len(kept) > maxUserPropositions {
		kept = kept[:maxUserPropositions]
	}
	m.Propositions = kept
	m.UpdatedAt = ts
	return m, s.writeLocked(m)
}

// ApplyFeedback updates confidence on propositions tied to a proactive delivery verdict.
func (s *UserModelStore) ApplyFeedback(propIDs []string, positive bool, now time.Time) (UserModel, error) {
	if len(propIDs) == 0 {
		return s.Load(now), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ts := now.Unix()
	m := s.readLocked()
	wanted := map[string]bool{}
	for _, id := range propIDs {
		if t := strings.TrimSpace(id); t != "" {
			wanted[t] = true
		}
	}
	changed := false
	for i := range m.Propositions {
		p := &m.Propositions[i]
		if !wanted[p.ID] {
			continue
		}
		changed = true
		if positive {
			p.FeedbackPos++
			p.Confidence = math.Min(0.99, p.Confidence+0.12)
		} else {
			p.FeedbackNeg++
			p.Confidence = math.Max(0.05, p.Confidence-0.18)
		}
		p.UpdatedAt = ts
	}
	if changed {
		m.UpdatedAt = ts
		if err := s.writeLocked(m); err != nil {
			return m, err
		}
	}
	return m, nil
}

// Confirm pins a proposition and boosts its confidence.
func (s *UserModelStore) Confirm(id string, now time.Time) (UserModel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.readLocked()
	ts := now.Unix()
	for i := range m.Propositions {
		if m.Propositions[i].ID == id {
			m.Propositions[i].Pinned = true
			if m.Propositions[i].Confidence < 0.9 {
				m.Propositions[i].Confidence = 0.9
			}
			m.Propositions[i].UpdatedAt = ts
		}
	}
	m.UpdatedAt = ts
	return m, s.writeLocked(m)
}

// Delete removes a proposition by ID.
func (s *UserModelStore) Delete(id string) (UserModel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.readLocked()
	kept := m.Propositions[:0]
	for _, p := range m.Propositions {
		if p.ID != id {
			kept = append(kept, p)
		}
	}
	m.Propositions = kept
	return m, s.writeLocked(m)
}

// InferFromWorld deterministically maintains lightweight user focus & progress propositions
// from WorldState without spending any LLM tokens.
func (s *UserModelStore) InferFromWorld(world WorldState, diff StateDiff, now time.Time) (UserModel, error) {
	var updates []UserProposition
	if world.WorkspaceBranch != "" && world.WorkspaceDirtyCount > 0 {
		updates = append(updates, UserProposition{
			Category:   "progress",
			Statement:  fmt.Sprintf("正在分支 %s 上推进改动（当前 %d 个待提交文件）", world.WorkspaceBranch, world.WorkspaceDirtyCount),
			Confidence: 0.78,
			Evidence:   []string{"world:workspace"},
		})
	}
	if diff.DwellMilestone && world.ActiveApp != "" {
		appLow := strings.ToLower(world.ActiveApp)
		cat := "progress"
		stmt := fmt.Sprintf("近期专注使用 %s 处理任务", world.ActiveApp)
		if strings.Contains(appLow, "code") || strings.Contains(appLow, "goland") || strings.Contains(appLow, "cursor") {
			cat = "habit"
			stmt = "主力在代码编辑器中开发与调试"
		}
		updates = append(updates, UserProposition{
			Category:   cat,
			Statement:  stmt,
			Confidence: 0.62,
			Evidence:   []string{"world:dwell"},
		})
	}
	if len(updates) == 0 {
		return s.Load(now), nil
	}
	return s.Upsert(updates, now)
}

// Summary formats top propositions for Task Discovery LLM context.
func (s *UserModelStore) Summary(limit int, now time.Time) string {
	m := s.Load(now)
	if len(m.Propositions) == 0 {
		return "暂无已推断的用户状态命题。"
	}
	if limit <= 0 || limit > len(m.Propositions) {
		limit = len(m.Propositions)
	}
	var b strings.Builder
	for _, p := range m.Propositions[:limit] {
		fmt.Fprintf(&b, "- [%s | %s | 置信 %.0f%%] %s\n", p.ID, p.Category, p.Confidence*100, p.Statement)
	}
	return b.String()
}

func clampUnit(v float64) float64 {
	if math.IsNaN(v) || v < 0.05 {
		return 0.05
	}
	if v > 0.99 {
		return 0.99
	}
	return v
}

func sortPropositions(ps []UserProposition) {
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].Pinned != ps[j].Pinned {
			return ps[i].Pinned
		}
		if ps[i].Confidence != ps[j].Confidence {
			return ps[i].Confidence > ps[j].Confidence
		}
		return ps[i].UpdatedAt > ps[j].UpdatedAt
	})
}

func mergeStrings(base, extra []string, maxLen int) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(base)+len(extra))
	for _, s := range append(append([]string(nil), base...), extra...) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if maxLen > 0 && len(out) > maxLen {
		out = out[len(out)-maxLen:]
	}
	return out
}
