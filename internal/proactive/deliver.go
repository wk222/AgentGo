package proactive

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Stage is how loud a delivery is. The ladder exists so that a new capability
// starts invisible and earns volume: nothing here jumps straight to interrupting
// someone, and every step up needs the previous step's numbers to hold.
type Stage string

const (
	// StageRecord only writes the candidate to the ledger. Nothing is shown. It
	// is the default, and it is where every session starts.
	StageRecord Stage = "record"
	// StageDigest appends a line to a summary the person reads when they choose.
	StageDigest Stage = "digest"
	// StageInbox puts it in a list that is visible on next open, with no alert.
	StageInbox Stage = "inbox"
	// StageNotify interrupts: a toast or an inserted message.
	StageNotify Stage = "notify"
	// StagePrepare leaves finished work in a sandbox for review.
	StagePrepare Stage = "prepare"
)

// StageRank orders delivery stages along the escalation ladder.
func StageRank(s Stage) int {
	switch s {
	case StageDigest:
		return 1
	case StageInbox:
		return 2
	case StageNotify:
		return 3
	case StagePrepare:
		return 4
	default:
		return 0
	}
}

// ParseStage normalizes a stage string; unknown values fall back to StageRecord.
func ParseStage(raw string) Stage {
	switch Stage(strings.ToLower(strings.TrimSpace(raw))) {
	case StageDigest:
		return StageDigest
	case StageInbox:
		return StageInbox
	case StageNotify:
		return StageNotify
	case StagePrepare:
		return StagePrepare
	default:
		return StageRecord
	}
}

// ResolveStage maps a judge Decision into a concrete Stage bounded by maxStage.
// Keeping shadow as the default ensures opt-in escalation.
func ResolveStage(d Decision, maxStage Stage, reversible bool, can float64) Stage {
	if d.Action == ActionAbstain || maxStage == "" || maxStage == StageRecord {
		return StageRecord
	}
	if maxStage == StagePrepare && reversible && can >= 0.8 && (d.Action == ActionDeliver || d.Action == ActionPrepare) {
		return StagePrepare
	}
	var want Stage
	switch d.Action {
	case ActionPrepare:
		if reversible {
			want = StagePrepare
		} else {
			want = StageInbox
		}
	case ActionDeliver:
		if StageRank(maxStage) >= StageRank(StageNotify) && d.Want >= 0.75 {
			want = StageNotify
		} else {
			want = StageInbox
		}
	case ActionAsk:
		want = StageInbox
	default:
		want = StageDigest
	}
	if StageRank(want) > StageRank(maxStage) {
		return maxStage
	}
	return want
}

// Delivery is one recorded proposal and what became of it.
type Delivery struct {
	ID        string `json:"id"`
	At        int64  `json:"at"`
	UpdatedAt int64  `json:"updated_at,omitempty"`
	SessionID string `json:"session_id"`
	Stage     Stage  `json:"stage"`
	// Action is what the judge decided. In shadow mode Stage is always "record"
	// because nothing is shown, so this is the only place the decision the
	// system *would* have made is kept — and a replay needs it to tell a good
	// silence (abstained, never asked for) from a miss (abstained, asked for).
	Action   string            `json:"action,omitempty"`
	Source   string            `json:"source,omitempty"`
	Category string            `json:"category,omitempty"`
	Key      string            `json:"key,omitempty"`
	Task     string            `json:"task"`
	Evidence []string          `json:"evidence,omitempty"`
	Payload  map[string]string `json:"payload,omitempty"`
	// Can and Want are the raw predictions, the ones calibration is checked
	// against. CanUsed and WantUsed are what the judge actually saw after the
	// calibration was applied (equal to the raw ones until one is ready).
	// Keeping both matters: calibrating an already-calibrated number would mix
	// the correction into the very buckets that produce it.
	Can      float64 `json:"can"`
	Want     float64 `json:"want"`
	CanUsed  float64 `json:"can_used,omitempty"`
	WantUsed float64 `json:"want_used,omitempty"`
	Utility  float64 `json:"utility"`
	// Verdict is what the person did: accepted | rejected | ignored | none.
	Verdict     string `json:"verdict"`
	VerdictNote string `json:"verdict_note,omitempty"`
	// Counterfactual says whether they would have done it without the proposal:
	// yes | no | unknown. Only replay can set it.
	Counterfactual string `json:"counterfactual"`
	// Outcome is the class computed from the two fields above.
	Outcome string `json:"outcome,omitempty"`
	// Reason is why this stage was chosen (the judge's word).
	Reason string `json:"reason,omitempty"`
}

// Class is the measurement cell a delivery falls into. The usual four-way
// matrix merges "they acted" with "we helped": a suggestion that made the
// person do a task they would never have started is not the same as one that
// saved them time, and only the counterfactual separates them.
const (
	ClassAccelerated    = "accelerated"     // acted; would have anyway: saved time
	ClassInduced        = "induced"         // acted; only because we asked
	ClassWasted         = "wasted"          // ignored or refused
	ClassCorrectSilence = "correct_silence" // said nothing; nothing was needed
	ClassMissed         = "missed"          // said nothing; they did it later, slowly
)

// ClassifyDelivery maps verdict + counterfactual to a class. Pure, exhaustive,
// in one place: the classes are the measurement, so two code paths computing
// them differently would make the numbers incomparable.
func ClassifyDelivery(verdict, counterfactual string) string {
	switch verdict {
	case "accepted":
		switch counterfactual {
		case "yes":
			return ClassAccelerated
		case "no":
			return ClassInduced
		}
		return ""
	case "rejected", "ignored":
		return ClassWasted
	case "none":
		switch counterfactual {
		case "yes":
			return ClassMissed
		case "no":
			return ClassCorrectSilence
		}
	}
	return ""
}

// Store is the delivery ledger on disk: one JSON object per line.
//
// It is a separate file from the admission ledger because it grows with every
// consideration, is read by replay rather than by the gate, and may be pruned
// on its own schedule.
type Store struct {
	mu   sync.Mutex
	path string
	now  func() time.Time
}

// NewStore opens (or prepares) dataDir/proactive/deliveries.jsonl. An empty
// dataDir yields a store that records nothing.
func NewStore(dataDir string) *Store {
	s := &Store{now: time.Now}
	if dataDir == "" {
		return s
	}
	s.path = filepath.Join(dataDir, "proactive", "deliveries.jsonl")
	return s
}

// Path is the delivery file; "" when disabled.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Record appends a delivery. The class is filled in when both fields are known.
func (s *Store) Record(d Delivery) error {
	if s == nil || s.path == "" {
		return nil
	}
	d = s.filled(d)
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return appendLine(s.path, b, 0)
}

// RecordOnce records d unless a delivery with the same non-empty ID is already
// on file, and reports whether it wrote.
//
// A scan runs again every few minutes over the same observations. Without this,
// each pass would append the same candidate again and a replay would count one
// proposal as many; with it the scan is idempotent and safe to run from the
// desktop process and the CLI at once.
func (s *Store) RecordOnce(d Delivery) (bool, error) {
	if s == nil || s.path == "" {
		return false, nil
	}
	d = s.filled(d)
	b, err := json.Marshal(d)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if d.ID != "" {
		have, err := s.readLocked()
		if err != nil {
			return false, err
		}
		for _, h := range have {
			if h.ID == d.ID {
				return false, nil
			}
		}
	}
	return true, appendLine(s.path, b, 0)
}

// filled supplies the defaults every stored delivery has.
func (s *Store) filled(d Delivery) Delivery {
	if d.At == 0 {
		d.At = s.now().Unix()
	}
	if d.Verdict == "" {
		d.Verdict = "none"
	}
	if d.Counterfactual == "" {
		d.Counterfactual = "unknown"
	}
	if d.Outcome == "" {
		d.Outcome = ClassifyDelivery(d.Verdict, d.Counterfactual)
	}
	return d
}

// All reads every delivery, oldest first. A partial trailing line (a process
// killed mid-write) is skipped rather than treated as corruption.
func (s *Store) All() ([]Delivery, error) {
	if s == nil || s.path == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readLocked()
}

// Get fetches the latest version of a delivery by ID.
func (s *Store) Get(id string) (Delivery, bool, error) {
	if s == nil || s.path == "" || strings.TrimSpace(id) == "" {
		return Delivery{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.readLocked()
	if err != nil {
		return Delivery{}, false, err
	}
	for _, d := range all {
		if d.ID == id {
			return d, true, nil
		}
	}
	return Delivery{}, false, nil
}

// Update appends an updated copy of an existing delivery; readLocked keeps the latest line per ID.
func (s *Store) Update(d Delivery) error {
	if s == nil || s.path == "" {
		return nil
	}
	if strings.TrimSpace(d.ID) == "" {
		return fmt.Errorf("proactive: delivery id required")
	}
	d.UpdatedAt = s.now().Unix()
	d = s.filled(d)
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return appendLine(s.path, b, 0)
}

// SetVerdict records the user's explicit verdict on a delivery and updates Outcome.
func (s *Store) SetVerdict(id, verdict, note string) (Delivery, bool, error) {
	if s == nil || s.path == "" {
		return Delivery{}, false, nil
	}
	v := strings.ToLower(strings.TrimSpace(verdict))
	switch v {
	case "accepted", "rejected", "ignored", "none":
	default:
		return Delivery{}, false, fmt.Errorf("proactive: invalid verdict %q", verdict)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.readLocked()
	if err != nil {
		return Delivery{}, false, err
	}
	for _, d := range all {
		if d.ID != id {
			continue
		}
		d.Verdict = v
		d.VerdictNote = strings.TrimSpace(note)
		d.UpdatedAt = s.now().Unix()
		d.Outcome = ClassifyDelivery(d.Verdict, d.Counterfactual)
		b, err := json.Marshal(d)
		if err != nil {
			return Delivery{}, false, err
		}
		if err := appendLine(s.path, b, 0); err != nil {
			return Delivery{}, false, err
		}
		return d, true, nil
	}
	return Delivery{}, false, nil
}

// ListInbox returns non-shadow deliveries sorted newest-first.
func (s *Store) ListInbox(limit int, includeHandled bool) ([]Delivery, error) {
	if s == nil || s.path == "" {
		return nil, nil
	}
	s.mu.Lock()
	all, err := s.readLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := make([]Delivery, 0, len(all))
	for _, d := range all {
		if d.Stage == "" || d.Stage == StageRecord {
			continue
		}
		if !includeHandled && d.Verdict != "" && d.Verdict != "none" {
			continue
		}
		out = append(out, d)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].At != out[j].At {
			return out[i].At > out[j].At
		}
		return out[i].ID < out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// readLocked decodes the file. A line sharing an ID with an earlier one replaces
// it in place (the log is append-only, so the later line is the newer truth, and
// two writers racing to record the same candidate collapse to one). Lines with
// no ID are all kept: they predate identities and cannot be matched.
func (s *Store) readLocked() ([]Delivery, error) {
	lines, err := readLines(s.path)
	if err != nil {
		return nil, err
	}
	var out []Delivery
	at := map[string]int{}
	for _, line := range lines {
		var d Delivery
		if json.Unmarshal(line, &d) != nil {
			continue
		}
		if d.ID != "" {
			if i, ok := at[d.ID]; ok {
				out[i] = d
				continue
			}
			at[d.ID] = len(out)
		}
		out = append(out, d)
	}
	return out, nil
}

// Metrics is the delivery ledger reduced to what decides whether to go louder.
type Metrics struct {
	Delivered int `json:"delivered"`
	Accepted  int `json:"accepted"`
	Rejected  int `json:"rejected"`
	Ignored   int `json:"ignored"`
	// Classes is the confusion matrix that separates help from inducing work.
	Classes map[string]int `json:"classes"`
	// Unclassified counts deliveries whose counterfactual is not known yet: an
	// honest number rather than a zero.
	Unclassified int `json:"unclassified"`
	// AcceptanceRate is accepted / delivered, the number a system optimising for
	// engagement would push up. It is reported, never optimised alone: the
	// induced count is what keeps it honest.
	AcceptanceRate float64 `json:"acceptance_rate"`
	// Accuracy is (accelerated + correct_silence) / classified. It is the only
	// headline number that treats good silence as a success.
	Accuracy float64 `json:"accuracy"`
}

// ComputeMetrics reduces deliveries.
func ComputeMetrics(ds []Delivery) Metrics {
	m := Metrics{Classes: map[string]int{}}
	for _, d := range ds {
		if d.Stage == StageRecord {
			continue // recorded but never shown: not a delivery
		}
		m.Delivered++
		switch d.Verdict {
		case "accepted":
			m.Accepted++
		case "rejected":
			m.Rejected++
		case "ignored":
			m.Ignored++
		}
		// Classify here rather than trusting the stored field: a delivery
		// written before its counterfactual was known has an empty outcome, and
		// a metric that depends on when the record was written would silently
		// count the same data two ways.
		class := d.Outcome
		if class == "" {
			class = ClassifyDelivery(d.Verdict, d.Counterfactual)
		}
		if class == "" {
			m.Unclassified++
			continue
		}
		m.Classes[class]++
	}
	classified := 0
	for _, n := range m.Classes {
		classified += n
	}
	if m.Delivered > 0 {
		m.AcceptanceRate = float64(m.Accepted) / float64(m.Delivered)
	}
	if classified > 0 {
		m.Accuracy = float64(m.Classes[ClassAccelerated]+m.Classes[ClassCorrectSilence]) / float64(classified)
	}
	return m
}

// Replay is a hindsight comparison: a candidate the system produced during a
// shadow period, and whether the person later asked for that same thing.
//
// This is the only cheap source of a counterfactual label. Online A/B testing
// a proactive assistant means deliberately annoying half the users; replay
// costs nothing, never touches the person, and uses the one ground truth that
// cannot be faked: what they actually asked for afterwards.
type Replay struct {
	// Candidate is what the system would have offered.
	Candidate Delivery
	// LaterAsk is the person's own words that matched it, if any.
	LaterAsk *Observation
	// MatchScore is how strongly the ask restates the candidate (0..1), from
	// RestatementScore. A near-duplicate of the task text scores high; a shared
	// topic, or fewer than three shared phrases, scores zero.
	MatchScore float64
}

// ReplayWindow is how far after a shadow candidate a later ask still counts as
// "they did it anyway". Too short and an obviously-related follow-up is missed;
// too long and unrelated work later in the week is attributed to it.
const ReplayWindow = 7 * 24 * time.Hour

// ReplayCandidates pairs shadow candidates with the person's later explicit
// requests. It is deliberately conservative: an empty result is a legitimate
// answer, and a weak match is not counted as a counterfactual (that is how a
// replay lies to itself).
//
// A match is RestatementScore >= minScore. It is not TaskSimilarity: a window
// holds dozens of asks and the best of them is taken, so a per-pair coincidence
// rate that looks small becomes a near-certain false match across the window.
func ReplayCandidates(candidates []Delivery, obs []Observation, minScore float64) []Replay {
	asks := make([]Observation, 0, len(obs))
	for _, o := range obs {
		if o.Kind == KindUserAsked && strings.TrimSpace(o.Text) != "" {
			asks = append(asks, o)
		}
	}
	sort.Slice(asks, func(i, j int) bool { return asks[i].At < asks[j].At })
	heads := make([]phraseSet, len(asks)) // each ask is read once, not once per candidate
	for i := range asks {
		heads[i] = newPhraseSet(asks[i].Text)
	}

	out := make([]Replay, 0, len(candidates))
	for _, c := range candidates {
		r := Replay{Candidate: c}
		cand := newPhraseSet(c.Task)
		best := 0.0
		for i := range asks {
			a := &asks[i]
			if a.At <= c.At || time.Duration(a.At-c.At)*time.Second > ReplayWindow {
				continue
			}
			if c.SessionID != "" && a.SessionID != "" && a.SessionID != c.SessionID {
				continue // a different conversation is a different task
			}
			s := restateScore(cand, heads[i])
			if s > best {
				best = s
				r.LaterAsk = a
			}
		}
		r.MatchScore = best
		if best < minScore {
			r.LaterAsk = nil // a weak match is not evidence of anything
		}
		out = append(out, r)
	}
	return out
}

// TaskSimilarity is a coarse, model-free overlap score between two task
// descriptions. It is loose on purpose and is used to compare the system's own
// proposals with each other (see repeats), where a miss costs one extra line.
//
// It must not be used to decide whether the person asked for something. Its
// unit is a single Han character, which matches unrelated sentences by
// coincidence: measured on a real history it matched a quarter of unrelated
// candidates at 0.5, and nearly all of them against a long paste. That question
// belongs to RestatementScore.
//
// It is bag-of-words on purpose. A model would score better and cost a call per
// pair, and — more importantly — would be able to "find" a match that is not
// there.
func TaskSimilarity(task, ask string) float64 {
	tw := contentWords(task)
	aw := contentWords(ask)
	if len(tw) == 0 || len(aw) == 0 {
		return 0
	}
	hit := 0
	for w := range tw {
		if aw[w] {
			hit++
		}
	}
	// Jaccard-ish, but measured against the smaller set: asking for a short
	// thing that is fully contained in the proposal is a strong match, while a
	// long ask that happens to share one word is not.
	denom := len(tw)
	if len(aw) < denom {
		denom = len(aw)
	}
	return float64(hit) / float64(denom)
}

// stopWords are the words that carry no task identity. Kept small: a large list
// would make unrelated short asks look similar by removing everything.
var stopWords = map[string]bool{
	"the": true, "a": true, "an": true, "and": true, "or": true, "to": true,
	"of": true, "for": true, "in": true, "on": true, "is": true, "it": true,
	"this": true, "that": true, "please": true, "can": true, "you": true,
	"我": true, "的": true, "了": true, "请": true, "帮": true, "把": true,
}

// contentWords splits text into comparable tokens.
//
// Chinese has no spaces, so strings.Fields turns a whole sentence into one
// token and every pair of Chinese tasks scores zero overlap — which would make
// the replay silently useless for the language most of these sessions are in.
// Han characters are therefore split into single characters (a crude but
// honest stand-in for words: it over-matches on common characters, which the
// stop list trims, and never under-matches), while Latin runs stay whole so
// "execute_bash" does not dissolve into letters.
func contentWords(s string) map[string]bool {
	out := map[string]bool{}
	var latin []rune
	flushLatin := func() {
		if len(latin) == 0 {
			return
		}
		w := strings.ToLower(string(latin))
		if !stopWords[w] {
			out[w] = true
		}
		latin = latin[:0]
	}
	for _, r := range s {
		if isHan(r) {
			flushLatin()
			if !stopWords[string(r)] {
				out[string(r)] = true
			}
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			latin = append(latin, r)
			continue
		}
		flushLatin()
	}
	flushLatin()
	return out
}

// isHan reports whether r is a CJK ideograph. Only the common ranges: a rare
// script falling back to Latin-run handling costs nothing.
func isHan(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF)
}
